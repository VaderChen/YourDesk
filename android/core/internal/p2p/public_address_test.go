package p2p

import (
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/logging"
	"github.com/pion/transport/v4"
	"github.com/pion/transport/v4/vnet"
	"github.com/pion/webrtc/v4"
)

// 對外位址在連線途中改變、對端的路由器又不接受新的位址時，提早結束；只是暫時斷線則保留。
func TestViewerLeavesAfterAddressChange(t *testing.T) {
	for _, moved := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			router, err := vnet.NewRouter(&vnet.RouterConfig{CIDR: "203.0.113.0/24", MinDelay: 10 * time.Millisecond, LoggerFactory: logging.NewDefaultLoggerFactory()})
			check(err)
			var nats []*natNet
			peer := func(ip string, public *publicAddress) *Peer {
				n, err := vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{ip}})
				check(err)
				check(router.AddNet(n))
				nat := &natNet{Net: n, strict: true}
				nats = append(nats, nat)
				side := transport.Net(nat)
				if public != nil {
					side = &publicAddressNet{Net: side, state: public}
				}
				settings := webrtc.SettingEngine{}
				settings.SetNet(side)
				pc, err := newAPI(settings).NewPeerConnection(webrtc.Configuration{ICEServers: []webrtc.ICEServer{{URLs: []string{"stun:203.0.113.9:3478"}}}})
				check(err)
				p := &Peer{pc: pc, done: make(chan struct{}), public: public}
				p.bindConnectionStates(pc)
				t.Cleanup(func() { _ = p.Close() })
				return p
			}
			host, viewer := peer("203.0.113.1", nil), peer("203.0.113.2", &publicAddress{})
			serveAddresses(t, router, "203.0.113.9:3478")
			var cut atomic.Bool
			router.AddChunkFilter(func(vnet.Chunk) bool { return !cut.Load() })
			check(router.Start())
			t.Cleanup(func() { _ = router.Stop() })
			host.control, err = host.pc.CreateDataChannel(ControlChannel, nil)
			check(err)
			viewer.pc.OnDataChannel(func(dc *webrtc.DataChannel) {
				viewer.mu.Lock()
				defer viewer.mu.Unlock()
				viewer.control = dc
			})
			exchange := func(from, to *webrtc.PeerConnection, create func() (webrtc.SessionDescription, error)) {
				description, err := create()
				check(err)
				gathered := webrtc.GatheringCompletePromise(from)
				check(from.SetLocalDescription(description))
				<-gathered
				check(to.SetRemoteDescription(*from.LocalDescription()))
			}
			exchange(host.pc, viewer.pc, func() (webrtc.SessionDescription, error) { return host.pc.CreateOffer(nil) })
			exchange(viewer.pc, host.pc, func() (webrtc.SessionDescription, error) { return viewer.pc.CreateAnswer(nil) })
			time.Sleep(6 * time.Second)
			if viewer.pc.ICEConnectionState() != webrtc.ICEConnectionStateConnected {
				t.Fatal("沒有連上")
			}
			start := time.Now()
			if moved {
				nats[1].remap(t)
				<-viewer.Done()
				if elapsed := time.Since(start); viewer.DisconnectReason() != networkMovedMessage || elapsed < 5*time.Second+readdressedGrace || elapsed > 12*time.Second {
					t.Fatalf("%v 後結束：%s", elapsed, viewer.DisconnectReason())
				}
				return
			}
			cut.Store(true)
			time.Sleep(25 * time.Second)
			cut.Store(false)
			time.Sleep(6 * time.Second)
			if reason := viewer.DisconnectReason(); reason != "" || viewer.pc.ICEConnectionState() != webrtc.ICEConnectionStateConnected {
				t.Fatalf("暫時斷線後沒有接續：%q", reason)
			}
		})
	}
}
