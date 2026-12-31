package p2p

import (
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestGoneAfterSleep(t *testing.T) {
	defer func(clock func() time.Time) { wallClock = clock }(wallClock)
	const at = 62 * time.Second
	for _, tc := range []struct {
		name  string
		slept time.Duration
		lost  time.Duration // 恢復多久之後判定對方中斷；負值代表仍正常連線。
		want  time.Duration // 最晚在恢復多久之後結束；0 代表不應結束。
	}{
		{"slept", 90 * time.Second, 5 * time.Second, 10 * time.Second},
		{"clock-changed", 90 * time.Second, -1, 0}, // 只是調整時鐘，連線仍正常。
		{"short", 20 * time.Second, 5 * time.Second, 0},
		{"unrelated-outage", 90 * time.Second, 5 * time.Minute, 0}, // 之後的網路中斷仍給予完整的恢復時間。
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var slept atomic.Int64
				wallClock = func() time.Time { return time.Now().Round(0).Add(time.Duration(slept.Load())) }
				begin, done := time.Now(), make(chan struct{})
				time.AfterFunc(at, func() { slept.Store(int64(tc.slept)) })
				time.AfterFunc(10*time.Minute, func() { close(done) })
				gone := goneAfterSleep(done, func() bool { return tc.lost >= 0 && time.Since(begin) >= at+tc.lost })
				if elapsed := time.Since(begin) - at; gone != (tc.want > 0) || gone && elapsed > tc.want {
					t.Fatalf("恢復後 %v 返回 %v，應在 %v 內結束", elapsed, gone, tc.want)
				}
				time.Sleep(10 * time.Minute) // 等 AfterFunc 結束。
			})
		})
	}
}
