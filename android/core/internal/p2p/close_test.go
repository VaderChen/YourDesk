package p2p

import (
	"net"
	"sync"
	"testing"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/transport/v4"
	"github.com/pion/transport/v4/stdnet"
	"github.com/pion/webrtc/v4"
)

// heldClose 的 socket 在 release 關閉前不會關閉，用來停在關閉連線的途中。
type heldClose struct {
	stalledInterface
	entered chan struct{}
	release chan struct{}
	once    *sync.Once
}

type heldUDP struct {
	transport.UDPConn
	owner heldClose
}

func (n heldClose) ListenUDP(network string, address *net.UDPAddr) (transport.UDPConn, error) {
	conn, err := n.Net.ListenUDP(network, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: address.Port})
	if err != nil {
		return nil, err
	}
	return &heldUDP{conn, n}, nil
}

func (c *heldUDP) Close() error {
	c.owner.once.Do(func() { close(c.owner.entered) })
	<-c.owner.release
	return c.UDPConn.Close()
}

// 取消工作與呼叫者常同時關閉同一條連線。後到的若先返回，程序可能在結束通知送出前就結束。
func TestEveryCloseWaitsForNotice(t *testing.T) {
	network, err := stdnet.NewNet()
	if err != nil {
		t.Fatal(err)
	}
	held := heldClose{stalledInterface{network}, make(chan struct{}), make(chan struct{}), new(sync.Once)}
	settings := webrtc.SettingEngine{}
	settings.SetNet(held)
	settings.SetIncludeLoopbackCandidate(true)
	settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	settings.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	pc, err := newAPI(settings).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pc.CreateDataChannel(ControlChannel, nil); err != nil {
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

	peer := &Peer{pc: pc, done: make(chan struct{})}
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- peer.Close() }()
	select {
	case <-held.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("沒有開始關閉")
	}
	go func() { second <- peer.Close() }()
	select {
	case <-second:
		t.Error("第一個呼叫者尚未完成，第二個就返回")
	case <-time.After(100 * time.Millisecond):
	}
	close(held.release)
	for _, result := range []chan error{first, second} {
		select {
		case <-result:
		case <-time.After(5 * time.Second):
			t.Fatal("關閉沒有返回")
		}
	}
}
