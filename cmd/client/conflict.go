package main

import "time"

const (
	registeredAfter = 5 * time.Second
	// 網路突然中斷時，Server 最長約 70 秒才回收本機先前的註冊。
	conflictGrace = 90 * time.Second
)

// registrationHistory 分辨「自己斷線前的舊註冊尚未回收」與真正的其他 Host，
// 避免每次切換網路都提示使用者結束不存在的程式。
type registrationHistory struct{ until time.Time }

// ended 記錄未發生衝突的工作階段；短暫失敗不代表曾完成註冊。
func (h *registrationHistory) ended(started, now time.Time) {
	if now.Sub(started) >= registeredAfter {
		h.until = now.Add(conflictGrace)
	}
}

func (h *registrationHistory) ownStale(now time.Time) bool { return now.Before(h.until) }
