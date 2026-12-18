//go:build darwin && cgo

package appwindow

/*
#cgo LDFLAGS: -framework AppKit
void ydUseAccessoryWindow(void);
*/
import "C"

// UseAccessoryWindow 須在主執行緒呼叫。
// 保留可接收焦點的獨立視窗，Dock 與重新開啟事件統一由主程式處理。
func UseAccessoryWindow() { C.ydUseAccessoryWindow() }
