package main

import (
	"testing"
	"time"
)

func TestRegistrationHistory(t *testing.T) {
	now := time.Now()
	var h registrationHistory
	if h.ownStale(now) {
		t.Fatal("首次啟動的衝突必須立即提示")
	}
	h.ended(now, now.Add(time.Second))
	if h.ownStale(now.Add(time.Second)) {
		t.Fatal("未完成註冊的失敗不應延後提示")
	}
	end := now.Add(time.Hour)
	h.ended(now, end)
	if !h.ownStale(end.Add(70 * time.Second)) {
		t.Fatal("自己斷線前的註冊尚未回收就提示衝突")
	}
	if h.ownStale(end.Add(conflictGrace)) {
		t.Fatal("持續存在的其他 Host 未提示")
	}
}
