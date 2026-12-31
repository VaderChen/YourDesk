//go:build darwin && cgo

package desktop

/*
#include <stdint.h>
int yd_screen_shot(unsigned int display, uintptr_t pixel);
*/
import "C"
import (
	"errors"
	"image"

	"yourdesk/internal/nativeframe"
)

// captureDisplay 不使用 kbinani/screenshot 的 macOS 實作：它每次截圖都遺留一個繪圖環境，
// 並配置整張 RGBA 再逐像素搬移。影格由系統緩衝區提供，用完須以 framepool.Put 歸還。
func captureDisplay(display int) (image.Image, error) {
	return captureScreen(at(queryScreens(), display))
}

func captureScreen(s screen) (image.Image, error) {
	frame, err := nativeframe.New(s.bounds.Dx(), s.bounds.Dy())
	if err != nil {
		return nil, err
	}
	if C.yd_screen_shot(C.uint(s.id), C.uintptr_t(frame.Handle())) == 0 {
		frame.Release()
		return nil, errors.New("無法擷取螢幕")
	}
	return frame, nil
}
