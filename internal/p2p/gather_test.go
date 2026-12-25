package p2p

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// 位址查詢伺服器可能被防火牆擋下；其中一個有回應就不應再等到逾時。
func TestGatherStopsWaitingForSilentServers(t *testing.T) {
	const working, silent = "stun:1.2.3.4:3478", "stun:1.2.3.99:3478"
	for _, scenario := range []struct {
		name      string
		urls      []string
		reflexive bool
		low, high time.Duration
	}{
		{"全部回應", []string{working}, true, 0, time.Second},
		{"其中一個沒有回應", []string{silent, working}, true, gatherGrace, 1500 * time.Millisecond},
		{"全部沒有回應", []string{silent}, false, viewerGatherLimit, viewerGatherLimit + 1500*time.Millisecond},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			var queries atomic.Int32
			network, _ := natNetworks(t, time.Minute, &queries)
			settings := baseSettings()
			settings.SetNet(network)
			pc, err := newAPI(settings).NewPeerConnection(webrtc.Configuration{ICEServers: []webrtc.ICEServer{{URLs: scenario.urls}}})
			if err != nil {
				t.Fatal(err)
			}
			defer pc.Close()
			if _, err := pc.CreateDataChannel(ControlChannel, nil); err != nil {
				t.Fatal(err)
			}
			offer, err := pc.CreateOffer(nil)
			if err != nil {
				t.Fatal(err)
			}
			gathered, started := watchGather(pc), time.Now()
			if err := pc.SetLocalDescription(offer); err != nil {
				t.Fatal(err)
			}
			if err := gathered.wait(t.Context(), viewerGatherLimit); err != nil {
				t.Fatal(err)
			}
			if elapsed := time.Since(started); elapsed < scenario.low || elapsed > scenario.high {
				t.Errorf("等待 %s，應為 %s 至 %s", elapsed, scenario.low, scenario.high)
			}
			sdp := pc.LocalDescription().SDP
			if !strings.Contains(sdp, " typ host") || strings.Contains(sdp, " typ srflx") != scenario.reflexive {
				t.Errorf("送出的位址不完整：%s", sdp)
			}
		})
	}
}
