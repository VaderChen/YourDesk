package awake

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestLeaseFollowsActivity(t *testing.T) {
	var held, holds atomic.Int32
	l := &Lease{idle: 150 * time.Millisecond, hold: func(reason string, screen bool) func() {
		if reason != "測試" || screen {
			t.Errorf("要求為 %q %v", reason, screen)
		}
		holds.Add(1)
		held.Add(1)
		return func() { held.Add(-1) }
	}}
	for range 40 { // 持續活動的時間遠超過期限，只提出一次要求。
		l.Touch("測試")
		if held.Load() != 1 || holds.Load() != 1 {
			t.Fatalf("活動期間持有 %d、共要求 %d 次", held.Load(), holds.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
	released := func() bool {
		for deadline := time.Now().Add(3 * time.Second); held.Load() != 0; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				return false
			}
		}
		return true
	}
	stopped := time.Now()
	if !released() {
		t.Fatal("停止活動後沒有解除")
	}
	if waited := time.Since(stopped); waited < 100*time.Millisecond {
		t.Fatalf("停止活動 %v 就解除", waited)
	}
	l.Touch("測試")
	if held.Load() != 1 || holds.Load() != 2 {
		t.Fatal("恢復活動後沒有重新要求")
	}
	if !released() {
		t.Fatal("再次停止活動後沒有解除")
	}
}
