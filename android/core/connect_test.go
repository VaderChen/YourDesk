package core

import (
	"testing"
	"testing/synctest"
	"time"

	"yourdeskandroid/core/internal/security"
)

// 被控端公告內建能力後，可能稍晚才登記命令列；不可立即判定不支援。
func TestTerminalWaitsForAnnouncement(t *testing.T) {
	for _, test := range []struct {
		name      string
		announced time.Duration // 負值表示沒有公告。
		ended     time.Duration // 負值表示沒有斷線。
		took      time.Duration
		fails     bool
	}{
		{"已公告", 0, -1, 0, false},
		{"稍晚公告", 150 * time.Millisecond, -1, 150 * time.Millisecond, false},
		{"沒有公告", -1, -1, terminalAnnounce, true},
		{"等待時斷線", -1, time.Second, time.Second, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				started, done := time.Now(), make(chan struct{})
				if test.ended >= 0 {
					time.AfterFunc(test.ended, func() { close(done) })
				}
				err := awaitTerminal(func() bool { return test.announced >= 0 && time.Since(started) >= test.announced }, done)
				if took := time.Since(started); (err != nil) != test.fails || took < test.took || took > test.took+20*time.Millisecond {
					t.Fatalf("%v 後返回 %v", took, err)
				}
			})
		})
	}
}

// 使用者取消可能早於 Connect；已關閉的 Viewer 不可再開始連線。
func TestClosedViewerDoesNotConnect(t *testing.T) {
	v := NewViewer()
	v.Close()
	secret, err := security.NewSecret()
	if err != nil {
		t.Skip("此版本無法產生密碼", err)
	}
	started := time.Now()
	if err := v.Connect("wss://127.0.0.1:1/ws", "room", secret); err == nil || time.Since(started) > time.Second || v.Refusal() != "" {
		t.Fatal(err, time.Since(started))
	}
	if ctx, _, _ := v.beginConnect(); ctx.Err() == nil {
		t.Fatal("關閉後仍可連線")
	}
}
