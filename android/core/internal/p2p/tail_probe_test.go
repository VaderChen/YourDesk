package p2p

import (
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/transport/v3"
	"github.com/pion/transport/v3/stdnet"
	"github.com/pion/webrtc/v4"
)

// lossyNet 可指定遺失下一個較大的封包；確認與補送的訊息較小，不受影響。
type lossyNet struct {
	transport.Net
	dropNext atomic.Bool
}

func (n *lossyNet) ListenUDP(network string, addr *net.UDPAddr) (transport.UDPConn, error) {
	conn, err := n.Net.ListenUDP(network, addr)
	if err != nil {
		return nil, err
	}
	return &lossyUDP{conn, &n.dropNext}, nil
}

type lossyUDP struct {
	transport.UDPConn
	dropNext *atomic.Bool
}

func (c *lossyUDP) WriteTo(b []byte, addr net.Addr) (int, error) {
	if len(b) > 500 && c.dropNext.CompareAndSwap(true, false) {
		return len(b), nil
	}
	return c.UDPConn.WriteTo(b, addr)
}

// 單次點擊後通常沒有其他資料；遺失時不必等傳輸層至少 1 秒的逾時。
func TestLostTapRecoversQuickly(t *testing.T) {
	base, err := stdnet.NewNet()
	if err != nil {
		t.Fatal(err)
	}
	network := &lossyNet{Net: base}
	var settings webrtc.SettingEngine
	settings.SetNet(network)
	viewerPC, err := webrtc.NewAPI(webrtc.WithSettingEngine(settings)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	viewer := &Peer{pc: viewerPC, done: make(chan struct{}), audioInbox: make(chan []byte, 8)}
	defer viewer.Close()
	host, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	taps, opened := make(chan struct{}, 8), make(chan struct{}, 2)
	for _, label := range []string{ControlChannel, AudioChannel} {
		options := &webrtc.DataChannelInit{Ordered: boolPtr(true)}
		if label == AudioChannel {
			options = &webrtc.DataChannelInit{Ordered: boolPtr(false), MaxRetransmits: uint16Ptr(0)}
		}
		dc, err := host.CreateDataChannel(label, options)
		if err != nil {
			t.Fatal(err)
		}
		if label == ControlChannel {
			dc.OnMessage(func(webrtc.DataChannelMessage) { taps <- struct{}{} })
		}
	}
	viewerPC.OnDataChannel(func(dc *webrtc.DataChannel) {
		viewer.mu.Lock()
		if dc.Label() == AudioChannel {
			viewer.audio = dc
		} else {
			viewer.control = dc
		}
		viewer.mu.Unlock()
		dc.OnOpen(func() { opened <- struct{}{} })
	})
	exchange := func(from, to *webrtc.PeerConnection, create func() (webrtc.SessionDescription, error)) {
		t.Helper()
		description, err := create()
		if err != nil {
			t.Fatal(err)
		}
		gathered := webrtc.GatheringCompletePromise(from)
		if err := from.SetLocalDescription(description); err != nil {
			t.Fatal(err)
		}
		<-gathered
		if err := to.SetRemoteDescription(*from.LocalDescription()); err != nil {
			t.Fatal(err)
		}
	}
	exchange(host, viewerPC, func() (webrtc.SessionDescription, error) { return host.CreateOffer(nil) })
	exchange(viewerPC, host, func() (webrtc.SessionDescription, error) { return viewerPC.CreateAnswer(nil) })
	for range 2 {
		select {
		case <-opened:
		case <-time.After(10 * time.Second):
			t.Fatal("通道未開啟")
		}
	}
	tap := func() time.Duration {
		t.Helper()
		start := time.Now()
		if err := viewer.SendControl(Control{Type: "text", Text: string(make([]byte, 100))}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-taps:
		case <-time.After(5 * time.Second):
			t.Fatal("操作未送達")
		}
		return time.Since(start)
	}
	for i := range 3 {
		tap()
		time.Sleep(300 * time.Millisecond)
		network.dropNext.Store(true)
		if elapsed := tap(); elapsed > 400*time.Millisecond {
			t.Errorf("第 %d 次遺失後等待 %v", i+1, elapsed)
		}
		if network.dropNext.Load() {
			t.Fatal("測試未實際遺失封包")
		}
		time.Sleep(300 * time.Millisecond)
	}
}
