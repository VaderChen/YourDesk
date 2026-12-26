//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework Cocoa
void yd_show_native_cursor(void);
void yd_poll_native_pointer(void);
int yd_native_pointer(double *x, double *y);
int yd_precise_scroll(void);
*/
import "C"

func showNativeCursor() { C.yd_show_native_cursor() }

func pollNativePointer() { C.yd_poll_native_pointer() }

// 引擎不提供捲動來源；觸控板與傳統滾輪的單位不同，須分開處理。
func preciseScroll() bool { return C.yd_precise_scroll() != 0 }
func nativePointer() (float64, float64, bool) {
	var x, y C.double
	valid := C.yd_native_pointer(&x, &y) != 0
	return float64(x), float64(y), valid
}
