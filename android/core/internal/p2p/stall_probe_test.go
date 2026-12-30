package p2p

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/logging"
	"github.com/pion/transport/v4/vnet"
	"github.com/pion/webrtc/v4"
)

// 網路短暫中斷時的點擊，在恢復後應很快送達，不等傳輸層最長數秒的逾時。
// 前幾次較長的中斷使傳輸層的平滑往返時間變長，只計算之後的短暫中斷。
func TestTapArrivesSoonAfterOutage(t *testing.T) {
	for _, delay := range []time.Duration{10 * time.Millisecond, 30 * time.Millisecond, 75 * time.Millisecond} {
		t.Run((2 * delay).String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				var from, until, arrived time.Time
				phone := phoneAcrossNetwork(t, delay, func() bool {
					mu.Lock()
					defer mu.Unlock()
					now := time.Now()
					return now.After(from) && now.Before(until)
				}, func() {
					mu.Lock()
					defer mu.Unlock()
					if arrived.IsZero() {
						arrived = time.Now()
					}
				})
				tap := func() {
					t.Helper()
					if err := phone.SendControl(Control{Type: "text", Text: "a"}); err != nil {
						t.Fatal(err)
					}
				}
				for range 3 {
					tap()
					time.Sleep(500 * time.Millisecond)
				}
				const long, short = 5, 8
				var total time.Duration
				for i := range long + short {
					outage := 3 * time.Second
					if i >= long {
						outage = time.Duration(400+(i-long)*70) * time.Millisecond
					}
					mu.Lock()
					arrived, from = time.Time{}, time.Now()
					until = from.Add(outage)
					end := until
					mu.Unlock()
					time.Sleep(20 * time.Millisecond)
					tap()
					time.Sleep(15 * time.Second)
					mu.Lock()
					if arrived.IsZero() {
						t.Fatal("點擊未送達")
					}
					if i >= long {
						total += arrived.Sub(end)
					}
					mu.Unlock()
				}
				if average := total / short; average > 500*time.Millisecond {
					t.Fatalf("網路恢復後平均等待 %v 才送達", average)
				}
			})
		})
	}
}

// phoneAcrossNetwork 經虛擬網路連接手機與被控端；delay 是單程延遲，arrived 在點擊送達時呼叫。
func phoneAcrossNetwork(t *testing.T, delay time.Duration, drop func() bool, arrived func()) *Peer {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	router, err := vnet.NewRouter(&vnet.RouterConfig{CIDR: "10.0.0.0/24", MinDelay: delay, LoggerFactory: logging.NewDefaultLoggerFactory()})
	check(err)
	connect := func(ip string) *webrtc.PeerConnection {
		network, err := vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{ip}})
		check(err)
		check(router.AddNet(network))
		var settings webrtc.SettingEngine
		settings.SetSCTPRTOMax(retransmitTimeoutLimit)
		settings.SetNet(network)
		pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(settings)).NewPeerConnection(webrtc.Configuration{})
		check(err)
		t.Cleanup(func() { _ = pc.Close() })
		return pc
	}
	viewer, host := connect("10.0.0.1"), connect("10.0.0.2")
	router.AddChunkFilter(func(vnet.Chunk) bool { return !drop() })
	check(router.Start())
	t.Cleanup(func() { _ = router.Stop() })
	host.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() == ControlChannel {
			dc.OnMessage(func(webrtc.DataChannelMessage) { arrived() })
		}
	})
	p := &Peer{pc: viewer, done: make(chan struct{})}
	p.control, err = viewer.CreateDataChannel(ControlChannel, &webrtc.DataChannelInit{Ordered: boolPtr(true)})
	check(err)
	p.audio, err = viewer.CreateDataChannel(AudioChannel, &webrtc.DataChannelInit{Ordered: boolPtr(false), MaxRetransmits: uint16Ptr(0)})
	check(err)
	exchange := func(from, to *webrtc.PeerConnection, create func() (webrtc.SessionDescription, error)) {
		t.Helper()
		description, err := create()
		check(err)
		gathered := webrtc.GatheringCompletePromise(from)
		check(from.SetLocalDescription(description))
		<-gathered
		check(to.SetRemoteDescription(*from.LocalDescription()))
	}
	exchange(viewer, host, func() (webrtc.SessionDescription, error) { return viewer.CreateOffer(nil) })
	exchange(host, viewer, func() (webrtc.SessionDescription, error) { return host.CreateAnswer(nil) })
	for deadline := time.Now().Add(20 * time.Second); p.control.ReadyState() != webrtc.DataChannelStateOpen || p.audio.ReadyState() != webrtc.DataChannelStateOpen; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("通道未開啟")
		}
	}
	return p
}
