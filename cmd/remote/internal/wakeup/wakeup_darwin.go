//go:build darwin && cgo

// Package wakeup 供測試模擬系統剛從睡眠喚醒；測試檔不能直接使用 cgo，因此獨立成套件。
package wakeup

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>
static void yd_post_wake(void) {
 dispatch_async(dispatch_get_main_queue(), ^{
  [NSWorkspace.sharedWorkspace.notificationCenter postNotificationName:NSWorkspaceDidWakeNotification object:nil];
 });
}
*/
import "C"

// Post 在主執行緒送出喚醒通知；只有本程序收得到，不影響系統與其他程式。
func Post() { C.yd_post_wake() }
