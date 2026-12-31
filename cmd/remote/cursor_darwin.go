//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework Cocoa
void yd_show_native_cursor(void);
void yd_poll_native_pointer(void);
int yd_native_pointer(double *x, double *y);
int yd_precise_scroll(void);
int yd_take_local_input(void);
*/
import "C"

import (
	"time"

	"github.com/hajimehoshi/ebiten/v2"
)

func showNativeCursor() { C.yd_show_native_cursor() }

func pollNativePointer() { C.yd_poll_native_pointer() }

// 引擎不提供捲動來源；觸控板與傳統滾輪的單位不同，須分開處理。
func preciseScroll() bool { return C.yd_precise_scroll() != 0 }

// takeLocalInput 回報上次呼叫後，本視窗是否收到滑鼠或鍵盤事件。
func takeLocalInput() bool { return C.yd_take_local_input() != 0 }

func setEventWait(d time.Duration) { ebiten.SetEventWait(d) }

func setSleepInterrupt(ch <-chan struct{}) { ebiten.SetSleepInterrupt(ch) }

func nativePointer() (float64, float64, bool) {
	var x, y C.double
	valid := C.yd_native_pointer(&x, &y) != 0
	return float64(x), float64(y), valid
}
