package p2p

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"yourdesk/internal/peertransport"
	"yourdesk/internal/signaling"
)

func openSockets() int {
	stacks := make([]byte, 4<<20)
	return strings.Count(string(stacks[:runtime.Stack(stacks, true)]), "p2p.wrapDiagnosticUDP.func1(")
}

// 被控端長期執行，每次連線與重新註冊都建立新的 PeerConnection；關閉後不得留下 socket。
func TestClosedPeerLeavesNoSockets(t *testing.T) {
	before := openSockets()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	peak := 0
	for range 3 {
		pc, _, err := newTransportPC(ctx, ctx, &signaling.Client{}, peertransport.Native, true, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := pc.SetConfiguration(webrtc.Configuration{}); err != nil {
			t.Fatal(err)
		}
		if _, err := pc.CreateDataChannel("probe", nil); err != nil {
			t.Fatal(err)
		}
		offer, err := pc.CreateOffer(nil)
		if err != nil {
			t.Fatal(err)
		}
		gathered := webrtc.GatheringCompletePromise(pc)
		if err := pc.SetLocalDescription(offer); err != nil {
			t.Fatal(err)
		}
		<-gathered
		peak = max(peak, openSockets())
		if err := pc.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if peak <= before {
		t.Fatal("未量測到任何 socket，請確認測試仍對應實作")
	}
	for deadline := time.Now().Add(5 * time.Second); openSockets() > before; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("關閉後仍有 %d 個 socket", openSockets()-before)
		}
	}
}
