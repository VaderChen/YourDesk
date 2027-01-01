package core

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Android core 是獨立 module，協定與安全相關檔案由桌面版手動同步。
// 這些檔案必須逐字相同，否則兩端可能對簽章、配對或串流設定有不同解讀。
func TestSharedSourcesMatchDesktop(t *testing.T) {
	desktop := filepath.Join("..", "..", "internal")
	if _, err := os.Stat(desktop); err != nil {
		t.Skip("單獨取用 Android core 時沒有桌面原始碼")
	}
	for _, name := range []string{
		"p2p/bounded_send.go",
		"p2p/command_deadline.go",
		"p2p/gather.go",
		"p2p/link_local.go",
		"p2p/liveness_ping.go",
		"p2p/nat_test.go",
		"p2p/network_delay.go",
		"p2p/newer_offer.go",
		"p2p/newer_offer_test.go",
		"p2p/public_address.go",
		"p2p/retransmit.go",
		"p2p/setup_limit.go",
		"p2p/silent_path.go",
		"p2p/silent_path_test.go",
		"p2p/stall_probe.go",
		"p2p/tail_probe.go",
		"p2p/video_capabilities.go",
		"security/pairing.go",
		"security/signal_http.go",
		"security/tls_client.go",
		"signaling/clock.go",
		"signaling/protocol.go",
		"signaling/transport_secret.go",
		"signaling/watch.go",
		"streamconfig/config.go",
		"textpack/textpack.go",
	} {
		want, err := os.ReadFile(filepath.Join(desktop, name))
		if err != nil {
			t.Error(err)
			continue
		}
		got, err := os.ReadFile(filepath.Join("internal", name))
		if err != nil {
			t.Error(err)
			continue
		}
		// 只有 module 路徑可以不同。
		got = bytes.ReplaceAll(got, []byte("yourdeskandroid/core/internal"), []byte("yourdesk/internal"))
		if !bytes.Equal(got, want) {
			t.Errorf("%s 與桌面版不同步", name)
		}
	}
}
