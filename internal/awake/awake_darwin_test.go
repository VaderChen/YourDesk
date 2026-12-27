//go:build darwin && cgo

package awake

import (
	"strings"
	"testing"
	"time"

	"yourdesk/internal/awake/awaketest"
)

func TestHoldLastsUntilReleased(t *testing.T) {
	requests := func() string { return awaketest.Requests(t, "YourDesk hold test") }
	stop := Hold("hold test", false)
	if got := requests(); got != "PreventUserIdleSystemSleep" {
		t.Errorf("只防止系統休眠時的要求為 %q", got)
	}
	stop()
	stop = Hold("hold test", true)
	if got := requests(); !strings.Contains(got, "PreventUserIdleDisplaySleep") || !strings.Contains(got, "UserIsActive") {
		t.Errorf("同時維持螢幕開啟的要求為 %q", got)
	}
	stop()
	stop() // 重複結束不得釋放其他要求。
	for range 20 {
		if requests() == "" {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Errorf("結束後仍有要求 %q", requests())
}
