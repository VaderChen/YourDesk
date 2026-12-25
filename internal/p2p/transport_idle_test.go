package p2p

import (
	"runtime"
	"strings"
	"testing"

	"github.com/pion/webrtc/v4"
)

// 被控端長時間待命，連線函式庫不應為用不到的 RTP 啟動定時工作。
func TestPeerStartsNoMediaWorkers(t *testing.T) {
	workers := func() int {
		buffer := make([]byte, 4<<20)
		return strings.Count(string(buffer[:runtime.Stack(buffer, true)]), "pion/interceptor/")
	}
	before := workers()
	pc, err := newAPI(baseSettings()).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if _, err := pc.CreateDataChannel("screen", nil); err != nil {
		t.Fatal(err)
	}
	if after := workers(); after > before {
		t.Fatalf("建立連線時啟動了 RTP 背景工作：%d → %d", before, after)
	}
}
