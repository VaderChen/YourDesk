package desktop

import (
	"testing"
	"time"
)

func TestCaptureRetryRecoversQuicklyThenBacksOff(t *testing.T) {
	now := time.Now()
	var r captureRetry
	if !r.ready(now) {
		t.Fatal("第一次開啟不應等待")
	}
	wait := func(brief bool) time.Duration {
		r.failed(now, brief)
		delay := r.next.Sub(now)
		if r.ready(now.Add(delay-time.Millisecond)) || !r.ready(now.Add(delay)) {
			t.Fatalf("%v 的期限不正確", delay)
		}
		now = now.Add(delay)
		return delay
	}
	// 沒有恢復，或每次開啟後隨即中斷。
	for i, want := range []time.Duration{1, 2, 4, 8, 16, 30, 30} {
		if i%2 == 1 {
			r.started(now)
		}
		if got := wait(true); got != want*time.Second {
			t.Fatalf("第 %d 次重試等待 %v", i+1, got)
		}
	}
	// 正常運作一段時間後的中斷重新從 1 秒開始。
	r.started(now)
	now = now.Add(time.Minute)
	if got := wait(true); got != time.Second {
		t.Fatal("恢復後的中斷等待", got)
	}
	if got := wait(false); got != 30*time.Second {
		t.Fatal("沒有權限時等待", got)
	}
}
