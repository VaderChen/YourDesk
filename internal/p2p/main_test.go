package p2p

import (
	"os"
	"testing"

	"yourdesk/internal/authlog"
)

// 網路異常時會寫診斷紀錄。紀錄工作者須在虛擬時間範圍外啟動，否則範圍結束時會被視為停住；
// 也不可使用這台電腦實際的紀錄資料夾。
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "yourdesk-p2p-test")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("YOURDESK_AUTH_LOG_DIR", dir); err != nil {
		panic(err)
	}
	authlog.IsEnabled()
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// useLogDir 讓這項測試使用自己的紀錄資料夾，結束後恢復共用的工作者。
func useLogDir(t testing.TB) {
	t.Helper()
	t.Cleanup(func() { authlog.IsEnabled() })
	t.Setenv("YOURDESK_AUTH_LOG_DIR", t.TempDir())
}
