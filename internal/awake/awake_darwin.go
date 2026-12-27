//go:build darwin && cgo

package awake

/*
#cgo LDFLAGS: -framework CoreFoundation -framework IOKit
#include <stdlib.h>
#include <IOKit/pwr_mgt/IOPMLib.h>

static IOReturn yd_awake_begin(const char *reason, int screen, IOPMAssertionID *awake, IOPMAssertionID *active) {
	CFStringRef name = CFStringCreateWithCString(NULL, reason, kCFStringEncodingUTF8);
	if (!name) return kIOReturnBadArgument;
	// 防止休眠的要求不會點亮已關閉的螢幕，須另外宣告遠端使用者正在使用。
	if (screen) IOPMAssertionDeclareUserActivity(name, kIOPMUserActiveRemote, active);
	IOReturn status = IOPMAssertionCreateWithName(screen ? kIOPMAssertPreventUserIdleDisplaySleep : kIOPMAssertPreventUserIdleSystemSleep,
		kIOPMAssertionLevelOn, name, awake);
	CFRelease(name);
	return status;
}
static void yd_awake_end(IOPMAssertionID awake, IOPMAssertionID active) {
	if (awake != kIOPMNullAssertionID) IOPMAssertionRelease(awake);
	if (active != kIOPMNullAssertionID) IOPMAssertionRelease(active);
}
*/
import "C"

import (
	"log/slog"
	"sync"
	"unsafe"
)

// Hold 防止系統因閒置而休眠，直到呼叫傳回的函式；screen 為真時螢幕也維持開啟，並點亮已關閉的螢幕。
// reason 會顯示在系統的電源要求清單。
//
// 擷取螢幕不會阻止閒置休眠；螢幕關閉後也沒有可擷取的螢幕，連線端無法再操作來喚醒。
func Hold(reason string, screen bool) func() {
	name := C.CString("YourDesk " + reason)
	defer C.free(unsafe.Pointer(name))
	var display C.int
	if screen {
		display = 1
	}
	var awake, active C.IOPMAssertionID
	if status := C.yd_awake_begin(name, display, &awake, &active); status != 0 {
		slog.Warn("macOS 未接受防休眠要求", "status", int(status))
	}
	return sync.OnceFunc(func() { C.yd_awake_end(awake, active) })
}
