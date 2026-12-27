//go:build darwin && cgo

package desktop

/*
#cgo LDFLAGS: -framework Foundation -framework ScreenCaptureKit -framework CoreMedia -framework CoreVideo -framework CoreGraphics
#include <stdlib.h>
void *yd_capture_open(unsigned int,int,int,char*,int);
int yd_capture_take(void*,void**,int,int,char*,int);
int yd_capture_snapshot(void*,void**,int,int);
void yd_capture_close(void*);
int yd_capture_displays(int*,int);
int yd_capture_allowed(void);
*/
import "C"
import (
	"fmt"
	"image"
	"log/slog"
	"strconv"
	"sync"
	"time"
	"unsafe"

	"yourdesk/internal/nativeframe"
)

type liveCapturer struct {
	ScreenshotCapturer
	stream unsafe.Pointer
	id     uint32
	w, h   int
	retry  captureRetry

	// 代理切換視野時會從命令的執行緒詢問螢幕數與範圍，與擷取同時進行。
	layoutMu sync.Mutex
	screens  []screen // 建立後不再修改，可在鎖外讀取。
	queried  time.Time
}

func NewLiveCapturer() LiveCapturer { return &liveCapturer{} }
func (c *liveCapturer) Close() {
	if c.stream != nil {
		C.yd_capture_close(c.stream)
		c.stream = nil
	}
}

type screen struct {
	id     uint32
	bounds image.Rectangle
}

// layoutAge 是螢幕配置重複使用的時間。每張影格需要數次，配置則很少變動；
// 逐次詢問系統會佔去畫面靜止時大部分的執行緒切換。
const layoutAge = 100 * time.Millisecond

// 測試可替換。
var queryScreens = func() []screen {
	const limit = 32
	var values [limit * 5]C.int
	screens := make([]screen, C.yd_capture_displays(&values[0], limit))
	for i := range screens {
		v := values[i*5:]
		screens[i] = screen{uint32(v[0]), image.Rect(0, 0, int(v[3]), int(v[4])).Add(image.Pt(int(v[1]), int(v[2])))}
	}
	return screens
}

func (c *liveCapturer) layout(maxAge time.Duration) []screen {
	c.layoutMu.Lock()
	defer c.layoutMu.Unlock()
	if now := time.Now(); c.queried.IsZero() || now.Sub(c.queried) >= maxAge {
		c.screens, c.queried = queryScreens(), now
	}
	return c.screens
}

// screen 傳回指定的螢幕；不存在時編號為 0、範圍為空。
func (c *liveCapturer) screen(display int) screen { return at(c.layout(layoutAge), display) }
func at(screens []screen, display int) screen {
	if display >= 0 && display < len(screens) {
		return screens[display]
	}
	return screen{}
}
func (c *liveCapturer) Count() int                         { return len(c.layout(layoutAge)) }
func (c *liveCapturer) Bounds(display int) image.Rectangle { return c.screen(display).bounds }

// DisplayID 使用系統的螢幕編號；同一個螢幕重新接上或喚醒後通常不變。
func (c *liveCapturer) DisplayID(display int) string {
	if id := c.screen(display).id; id != 0 {
		return strconv.FormatUint(uint64(id), 10)
	}
	return ""
}
func (c *liveCapturer) Capture(display int) (image.Image, error) {
	current := c.screen(display)
	id, b := current.id, current.bounds
	if b.Empty() {
		return nil, fmt.Errorf("擷取螢幕不存在")
	}
	if c.id != id || c.w != b.Dx() || c.h != b.Dy() {
		c.Close()
		c.id = id
		c.w = b.Dx()
		c.h = b.Dy()
		c.retry = captureRetry{}
	}
	if started := time.Now(); c.stream == nil && c.retry.ready(started) {
		var message [512]C.char
		c.stream = C.yd_capture_open(C.uint(id), C.int(c.w), C.int(c.h), &message[0], 512)
		if c.stream == nil {
			now := time.Now()
			c.retry.failed(now, now.Sub(started) < time.Second && C.yd_capture_allowed() != 0)
			slog.Warn("持續擷取不可用，暫用截圖", "原因", C.GoString(&message[0]))
		} else {
			c.retry.started(time.Now())
			slog.Info("持續擷取啟用", "width", c.w, "height", c.h)
		}
	}
	if c.stream == nil {
		return c.screenshot(display, id)
	}
	var message [512]C.char
	var pixel unsafe.Pointer
	status := int(C.yd_capture_take(c.stream, &pixel, C.int(c.w), C.int(c.h), &message[0], 512))
	if status == 1 {
		// 緩衝區的參考移交給影格，擷取回呼不會再覆寫；需要 CPU 像素的下游才轉換。
		frame, err := nativeframe.Adopt(uintptr(pixel))
		if err == nil {
			return frame, nil
		}
		status = -1
	}
	if status == 0 {
		return nil, ErrNoNewFrame
	}
	c.Close()
	c.retry.failed(time.Now(), true)
	slog.Warn("持續擷取中斷，暫用截圖", "原因", C.GoString(&message[0]))
	return c.screenshot(display, id)
}

// screenshot 改用一般截圖，只能以順序指定螢幕，因此先確認這個順序仍是同一個螢幕；
// 配置剛改變時略過這一次，由下一張影格重新選擇。
func (c *liveCapturer) screenshot(display int, id uint32) (image.Image, error) {
	if at(c.layout(0), display).id != id {
		return nil, ErrNoNewFrame
	}
	return c.ScreenshotCapturer.Capture(display)
}

// Snapshot 沿用持續擷取的來源與色彩設定；一般截圖不轉換螢幕色域，
// 兩者交替會讓靜止與更新中的畫面顏色不同，並觸發整張重新編碼。
//
// 接在同一個螢幕的 Capture 之後呼叫；期間配置改變、順序已是另一個螢幕時略過。
func (c *liveCapturer) Snapshot(display int) (image.Image, error) {
	current := c.screen(display)
	id, b := current.id, current.bounds
	if c.id != id {
		return nil, ErrNoNewFrame
	}
	if c.stream != nil && c.w == b.Dx() && c.h == b.Dy() {
		var pixel unsafe.Pointer
		if C.yd_capture_snapshot(c.stream, &pixel, C.int(c.w), C.int(c.h)) == 1 {
			if frame, err := nativeframe.Adopt(uintptr(pixel)); err == nil {
				return frame, nil
			}
		}
	}
	return c.screenshot(display, id)
}
