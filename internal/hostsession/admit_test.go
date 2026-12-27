package hostsession

import (
	"errors"
	"testing"

	"yourdesk/internal/p2p"
)

// 傳檔不需要控制滑鼠與鍵盤的權限；已有工作階段時一律拒絕。
func TestAdmit(t *testing.T) {
	permissions := inputPermissions
	defer func() { inputPermissions = permissions; activeSession.Store(false) }()
	denied := errors.New("沒有權限")
	inputPermissions = func() error { return denied }
	if reason, err := admit(true); reason != "" || err != nil {
		t.Fatal("傳檔被拒絕", reason, err)
	}
	if reason, err := admit(false); reason != p2p.RefusedPermission || !errors.Is(err, denied) {
		t.Fatal(reason, err)
	}
	inputPermissions = func() error { return nil }
	if reason, err := admit(false); reason != "" || err != nil {
		t.Fatal(reason, err)
	}
	activeSession.Store(true)
	for _, filesOnly := range []bool{true, false} {
		if reason, err := admit(filesOnly); reason != p2p.RefusedBusy || err == nil {
			t.Fatal(reason, err)
		}
	}
}
