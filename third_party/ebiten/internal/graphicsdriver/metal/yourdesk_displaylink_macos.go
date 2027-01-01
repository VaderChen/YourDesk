//go:build darwin && !ios

package metal

// #cgo LDFLAGS: -framework QuartzCore -framework Foundation
//
// #include <dispatch/dispatch.h>
// #include <errno.h>
// #include <stdlib.h>
// #include <unistd.h>
// #import <Foundation/Foundation.h>
// #import <QuartzCore/QuartzCore.h>
//
// // 螢幕更新的通知留在系統的執行緒處理，不呼叫 Go。由系統執行緒呼叫 Go 之後，Go 會替那條執行緒保留處理器約 10 毫秒，
// // 監控執行緒在這段期間每 20 微秒醒來一次；每秒 60 次更新時，占檢視端喚醒次數的大半。
// API_AVAILABLE(macos(14.0))
// @interface YourDeskDisplayLinkDelegate : NSObject <CAMetalDisplayLinkDelegate> {
// @public
//   int signal;
//   void *drawable;              // 寫入 signal 之後由 Go 讀取，歸還之前不會改變。
//   dispatch_semaphore_t done;   // Go 用完 drawable 後歸還；在此之前停在回呼內，drawable 才保持有效。
// }
// @end
//
// @implementation YourDeskDisplayLinkDelegate
// - (void)metalDisplayLink:(CAMetalDisplayLink *)link needsUpdate:(CAMetalDisplayLinkUpdate *)update {
//   // 偶爾會由主執行緒的 run loop 呼叫，等待會造成死結（上游 #3353）。
//   if ([NSRunLoop currentRunLoop] == [NSRunLoop mainRunLoop]) return;
//   id<CAMetalDrawable> next = update.drawable;
//   if (!next) return;
//   drawable = next;
//   ssize_t n;
//   do { n = write(signal, "", 1); } while (n < 0 && errno == EINTR);
//   if (n == 1) dispatch_semaphore_wait(done, DISPATCH_TIME_FOREVER);
// }
// @end
//
// static void *yd_display_link_delegate(int signal) {
//   if (@available(macOS 14.0, *)) {
//     YourDeskDisplayLinkDelegate *d = [YourDeskDisplayLinkDelegate new];
//     d->signal = signal;
//     d->done = dispatch_semaphore_create(0);
//     return d;
//   }
//   return NULL;
// }
//
// #cgo noescape yd_display_link_drawable
// #cgo nocallback yd_display_link_drawable
// static void *yd_display_link_drawable(void *delegate) {
//   if (@available(macOS 14.0, *)) return ((YourDeskDisplayLinkDelegate *)delegate)->drawable;
//   return NULL;
// }
//
// #cgo noescape yd_display_link_done
// #cgo nocallback yd_display_link_done
// static void yd_display_link_done(void *delegate) {
//   if (@available(macOS 14.0, *)) dispatch_semaphore_signal(((YourDeskDisplayLinkDelegate *)delegate)->done);
// }
import "C"

import (
	"errors"
	"os"
	"time"
	"unsafe"

	"github.com/ebitengine/purego/objc"

	"github.com/hajimehoshi/ebiten/v2/internal/graphicsdriver/metal/ca"
)

// displayLinkDrawables 取代上游以 Go 函式實作的 CAMetalDisplayLinkDelegate（YourDesk）。
// 每次螢幕更新提供一張 drawable；呼叫 done 之前不會提供下一張。與檢視視窗同樣存活到程序結束。
type displayLinkDrawables struct {
	delegate      unsafe.Pointer
	ready, signal *os.File
	received      [1]byte
}

func newDisplayLinkDrawables() (*displayLinkDrawables, error) {
	ready, signal, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	d := &displayLinkDrawables{delegate: C.yd_display_link_delegate(C.int(signal.Fd())), ready: ready, signal: signal}
	if d.delegate == nil {
		_ = ready.Close()
		_ = signal.Close()
		return nil, errors.New("metal: CAMetalDisplayLink is not available")
	}
	return d, nil
}

// next 等待下一張 drawable，最久 wait。逾時後才到達的那一張會留給下一次呼叫。
func (d *displayLinkDrawables) next(wait time.Duration) ca.MetalDrawable {
	_ = d.ready.SetReadDeadline(time.Now().Add(wait))
	if n, _ := d.ready.Read(d.received[:]); n == 0 {
		return ca.MetalDrawable{}
	}
	return ca.MetalDisplayLinkDrawable(objc.ID(uintptr(C.yd_display_link_drawable(d.delegate))))
}

// done 歸還 next 取得的 drawable。
func (d *displayLinkDrawables) done() {
	C.yd_display_link_done(d.delegate)
}
