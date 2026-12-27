package p2p

import (
	"testing"
	"time"

	"github.com/pion/transport/v4/vnet"
	"github.com/pion/webrtc/v4"
)

// 路徑檢查成功、但其後的封包被擋下時，兩端都須在期限內結束並說明原因；正常的連線不受影響。
func TestSetupThatNeverCompletesEnds(t *testing.T) {
	const limit = 1500 * time.Millisecond
	for _, test := range []struct {
		name     string
		blocked  func(first byte, fromHost bool) bool
		finishes bool
	}{
		{"正常", func(byte, bool) bool { return false }, true},
		{"加密交握", func(first byte, _ bool) bool { return first >= 20 && first <= 63 }, false},
		{"資料通道", func(first byte, _ bool) bool { return first == 23 }, false},
		{"只有連線端送出的資料", func(first byte, fromHost bool) bool { return first == 23 && !fromHost }, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			hostPC, viewerPC, exchange := vnetPair(t, nil, func(_ time.Duration, c vnet.Chunk) bool {
				data := c.UserData()
				return len(data) == 0 || !test.blocked(data[0], c.SourceAddr().String()[:8] == "10.0.0.1")
			})
			peers := map[string]*Peer{}
			for name, pc := range map[string]*webrtc.PeerConnection{"被控端": hostPC, "連線端": viewerPC} {
				p := &Peer{pc: pc, done: make(chan struct{})}
				p.setupOnce.Do(func() {}) // 以較短的期限取代預設值。
				p.bindConnectionStates(pc)
				peers[name] = p
			}
			host, viewer := peers["被控端"], peers["連線端"]
			control, err := hostPC.CreateDataChannel(ControlChannel, &webrtc.DataChannelInit{Ordered: boolPtr(true)})
			if err != nil {
				t.Fatal(err)
			}
			host.control = control
			viewerPC.OnDataChannel(func(dc *webrtc.DataChannel) {
				viewer.mu.Lock()
				viewer.control = dc
				viewer.mu.Unlock()
			})
			exchange()
			for _, p := range peers {
				p.endUnlessAnswered(limit)
			}
			// 被控端收不到任何資料時須自行結束；連線端隨後得知。
			ended := func(p *Peer) bool {
				select {
				case <-p.done:
					return true
				case <-time.After(limit + time.Second):
					return false
				}
			}
			if test.finishes {
				if ended(host) || ended(viewer) {
					t.Fatalf("正常的連線被結束：%s／%s", host.DisconnectReason(), viewer.DisconnectReason())
				}
				return
			}
			if !ended(host) || host.DisconnectReason() != setupFailureMessage {
				t.Fatalf("被控端沒有結束：%s", peerState(host))
			}
			if !ended(viewer) {
				t.Fatalf("連線端沒有結束：%s", peerState(viewer))
			}
		})
	}
}

// 期限須在路徑接通時自動開始計算。
func TestSetupLimitStartsWithPath(t *testing.T) {
	hostPC, _, exchange := vnetPair(t, nil, nil)
	host := &Peer{pc: hostPC, done: make(chan struct{})}
	host.bindConnectionStates(hostPC)
	if _, err := hostPC.CreateDataChannel(ControlChannel, nil); err != nil {
		t.Fatal(err)
	}
	exchange()
	deadline := time.Now().Add(5 * time.Second)
	for hostPC.ICEConnectionState() != webrtc.ICEConnectionStateConnected {
		if time.Now().After(deadline) {
			t.Fatal("路徑沒有接通")
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	started := true
	host.setupOnce.Do(func() { started = false })
	if !started {
		t.Fatal("路徑接通後沒有開始計算期限")
	}
	_ = host.Close()
}
