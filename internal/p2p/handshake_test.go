package p2p

import (
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/transport/v4"
	"github.com/pion/transport/v4/stdnet"
	"github.com/pion/transport/v4/vnet"
	"github.com/pion/webrtc/v4"
)

const dtlsHandshake = 22 // DTLS 紀錄類型

// watchedNet 讓測試查看並決定是否送出每個封包。
type watchedNet struct {
	transport.Net
	send func(b []byte) bool
}

type watchedUDP struct {
	transport.UDPConn
	send func(b []byte) bool
}

func (n watchedNet) ListenUDP(network string, address *net.UDPAddr) (transport.UDPConn, error) {
	conn, err := n.Net.ListenUDP(network, address)
	if err != nil {
		return nil, err
	}
	return &watchedUDP{conn, n.send}, nil
}

func (c *watchedUDP) WriteTo(b []byte, to net.Addr) (int, error) {
	if !c.send(b) {
		return len(b), nil
	}
	return c.UDPConn.WriteTo(b, to)
}

// 加密交握省略了確認位址的來回。來自路徑以外位址的交握封包仍不可得到任何回應，
// 也不可影響真正的對端。
func TestHandshakeIgnoresOtherAddresses(t *testing.T) {
	var hello atomic.Pointer[[]byte]
	var release atomic.Bool
	var answered, cookies atomic.Int32
	create := func(send func([]byte) bool) *webrtc.PeerConnection {
		network, err := stdnet.NewNet()
		if err != nil {
			t.Fatal(err)
		}
		settings := baseSettings()
		settings.SetNet(watchedNet{network, send})
		settings.SetIncludeLoopbackCandidate(true)
		settings.SetIPFilter(func(ip net.IP) bool { return ip.IsLoopback() })
		settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
		pc, err := newAPI(settings).NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pc.Close() })
		return pc
	}
	host := create(func(b []byte) bool {
		if b[0] == dtlsHandshake {
			answered.Add(1)
			if len(b) > 13 && b[13] == 3 { // HelloVerifyRequest
				cookies.Add(1)
			}
		}
		return true
	})
	viewer := create(func(b []byte) bool {
		if b[0] == dtlsHandshake && !release.Load() {
			first := append([]byte(nil), b...)
			hello.CompareAndSwap(nil, &first)
			return false
		}
		return true
	})
	opened := make(chan struct{})
	control, err := host.CreateDataChannel(ControlChannel, nil)
	if err != nil {
		t.Fatal(err)
	}
	control.OnOpen(func() { close(opened) })
	exchange := func(from, to *webrtc.PeerConnection, description webrtc.SessionDescription, err error) string {
		t.Helper()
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
		return from.LocalDescription().SDP
	}
	offer, err := host.CreateOffer(nil)
	sdp := exchange(host, viewer, offer, err)
	answer, err := viewer.CreateAnswer(nil)
	exchange(viewer, host, answer, err)

	deadline := time.Now().Add(10 * time.Second)
	for hello.Load() == nil || host.ICEConnectionState() != webrtc.ICEConnectionStateConnected {
		if time.Now().After(deadline) {
			t.Fatal("沒有開始加密交握")
		}
		time.Sleep(time.Millisecond)
	}
	// 被控端正在等待真正對端的第一個交握封包，此時由另一個連接埠送出相同內容。
	stranger, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer stranger.Close()
	for line := range strings.Lines(sdp) {
		if fields := strings.Fields(line); len(fields) > 5 && strings.HasPrefix(line, "a=candidate:") {
			target, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(fields[4], fields[5]))
			if err != nil {
				t.Fatal(err)
			}
			for range 5 {
				if _, err := stranger.WriteToUDP(*hello.Load(), target); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	_ = stranger.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if n, from, err := stranger.ReadFromUDP(make([]byte, 2048)); err == nil {
		t.Errorf("回應了其他位址：%v 送來 %d 位元組", from, n)
	}
	if count := answered.Load(); count != 0 {
		t.Errorf("其他位址的交握封包引發 %d 個回應", count)
	}
	release.Store(true)
	select {
	case <-opened:
	case <-time.After(10 * time.Second):
		t.Fatal("真正的對端無法接通")
	}
	if cookies.Load() != 0 {
		t.Error("仍多一次確認位址的來回")
	}
}

// 控制通道的公告不必等對端確認通道，命令列與檔案傳輸才能早一次來回開始。
func TestHostAnnouncesBeforeChannelIsConfirmed(t *testing.T) {
	var blocked atomic.Bool
	hostPC, viewerPC, exchange := vnetPair(t, nil, func(_ time.Duration, c vnet.Chunk) bool {
		return !blocked.Load() || !strings.HasPrefix(c.SourceAddr().String(), "10.0.0.2")
	})
	host := &Peer{pc: hostPC, done: make(chan struct{}), opened: make(chan struct{})}
	viewer := &Peer{pc: viewerPC, done: make(chan struct{}), opened: make(chan struct{})}
	defer host.markClosed()
	defer viewer.markClosed()
	// 加密一完成就擋住連線端送出的封包，被控端因此收不到對通道的確認。
	var once sync.Once
	hostPC.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateConnected {
			once.Do(func() { blocked.Store(true) })
		}
	})
	viewerPC.OnDataChannel(func(dc *webrtc.DataChannel) { viewer.bindControl(dc, nil) })
	control, err := hostPC.CreateDataChannel(ControlChannel, &webrtc.DataChannelInit{Ordered: boolPtr(true)})
	if err != nil {
		t.Fatal(err)
	}
	host.bindControl(control, nil)
	exchange()
	deadline := time.Now().Add(3 * time.Second)
	for !viewer.SupportsCommand("ping") {
		if time.Now().After(deadline) {
			t.Fatal("被控端等待確認後才公告")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-host.Opened():
		t.Log("確認已送達，本次無法判斷") // 電腦忙碌時封包可能搶先送達。
	default:
	}
}
