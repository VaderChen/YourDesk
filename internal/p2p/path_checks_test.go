package p2p

import (
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/transport/v4"
	"github.com/pion/transport/v4/stdnet"
	"github.com/pion/webrtc/v4"
)

// deadInterfaces 有兩個位址，由 stalledAddress 送出的封包一律消失，如同對端連不到的 VPN；
// 另一個位址在 until 之前送出的封包也會遺失。
type deadInterfaces struct {
	stalledInterface
	until *atomic.Pointer[time.Time]
}

type deadUDP struct {
	transport.UDPConn
	until *atomic.Pointer[time.Time]
}

func (n deadInterfaces) ListenUDP(network string, address *net.UDPAddr) (transport.UDPConn, error) {
	dead := address.IP.String() == stalledAddress
	conn, err := n.Net.ListenUDP(network, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: address.Port})
	if err != nil {
		return nil, err
	}
	if dead {
		return &deadUDP{conn, nil}, nil
	}
	return &deadUDP{conn, n.until}, nil
}
func (c *deadUDP) WriteTo(b []byte, to net.Addr) (int, error) {
	if c.until == nil || time.Now().Before(*c.until.Load()) {
		return len(b), nil
	}
	return c.UDPConn.WriteTo(b, to)
}

// connectTime 回傳兩端都有多個位址、只有一條路徑可用時，套用 answer 到接通的時間。
// 套用後最初 lost 這段時間的封包全部遺失。
func connectTime(t *testing.T, lost time.Duration) time.Duration {
	t.Helper()
	until := new(atomic.Pointer[time.Time])
	never := time.Now().Add(time.Hour)
	until.Store(&never)
	create := func() *webrtc.PeerConnection {
		network, err := stdnet.NewNet()
		if err != nil {
			t.Fatal(err)
		}
		settings := baseSettings()
		settings.SetNet(deadInterfaces{stalledInterface{network}, until})
		settings.SetIncludeLoopbackCandidate(true)
		settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
		settings.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
		pc, err := newAPI(settings).NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pc.Close() })
		return pc
	}
	host, viewer := create(), create()
	if _, err := host.CreateDataChannel(ControlChannel, nil); err != nil {
		t.Fatal(err)
	}
	connected := make(chan time.Time, 1)
	host.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		if state == webrtc.ICEConnectionStateConnected {
			select {
			case connected <- time.Now():
			default:
			}
		}
	})
	exchange := func(from, to *webrtc.PeerConnection, description webrtc.SessionDescription, err error) {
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
	}
	offer, err := host.CreateOffer(nil)
	exchange(host, viewer, offer, err)
	answer, err := viewer.CreateAnswer(nil)
	exchange(viewer, host, answer, err)
	start := time.Now()
	recovered := start.Add(lost)
	until.Store(&recovered)
	done := make(chan struct{})
	defer close(done)
	go hastenPath(host, done)
	select {
	case at := <-connected:
		return at.Sub(start)
	case <-time.After(10 * time.Second):
		t.Fatal("沒有接通")
		return 0
	}
}

// 有多個網路介面時，接通的路徑不必等到函式庫下一次查看（200 ms）才選用；
// 最初的封包遺失時，也不必等 200 ms 才再試。
func TestReachablePathIsUsedPromptly(t *testing.T) {
	for _, test := range []struct {
		name        string
		lost, limit time.Duration
	}{
		{"沒有遺失", 0, 150 * time.Millisecond},
		{"最初 60 ms 遺失", 60 * time.Millisecond, 180 * time.Millisecond},
	} {
		t.Run(test.name, func(t *testing.T) {
			fast := 0
			for range 6 {
				elapsed := connectTime(t, test.lost)
				t.Log(elapsed.Round(time.Millisecond))
				if elapsed < test.limit {
					fast++
				}
			}
			if fast < 4 { // 忙碌的電腦偶爾較慢，但不可每次都等到下一次查看。
				t.Errorf("6 次只有 %d 次及時接通", fast)
			}
		})
	}
}

func TestHastenPathStopsWithConnection(t *testing.T) {
	pc, err := newAPI(baseSettings()).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	go func() { hastenPath(pc, make(chan struct{})); close(finished) }()
	_ = pc.Close()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Error("連線關閉後仍在執行")
	}
}

// 觸發查看所用的 TCP 位址不可產生路徑，也不可真的去連線；正式設定只使用 UDP。
func TestHastenPathAddsNoPath(t *testing.T) {
	host, viewer := new(webrtc.PeerConnection), new(webrtc.PeerConnection)
	for _, pc := range []**webrtc.PeerConnection{&host, &viewer} {
		created, err := newAPI(baseSettings()).NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		defer created.Close()
		*pc = created
	}
	if _, err := host.CreateDataChannel(ControlChannel, nil); err != nil {
		t.Fatal(err)
	}
	offer, err := host.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(host.SetLocalDescription(offer), viewer.SetRemoteDescription(offer)); err != nil {
		t.Fatal(err)
	}
	answer, err := viewer.CreateAnswer(nil)
	if err != nil {
		t.Fatal(err)
	}
	// 不傳送雙方的位址，因此始終不會接通，每個時間點都會觸發。
	if err := host.SetRemoteDescription(answer); err != nil {
		t.Fatal(err)
	}
	hastenPath(host, make(chan struct{}))
	count := func() (added int) {
		for _, stat := range host.GetStats() {
			switch stat := stat.(type) {
			case webrtc.ICECandidateStats:
				if stat.Type == webrtc.StatsTypeRemoteCandidate {
					added++
				}
			case webrtc.ICECandidatePairStats:
				t.Fatalf("產生了路徑：%+v", stat)
			}
		}
		return added
	}
	// 函式庫在背景加入位址，電腦忙碌時最後幾筆會晚一點出現。
	added := count()
	for deadline := time.Now().Add(5 * time.Second); added < len(earlyPathChecks) && time.Now().Before(deadline); added = count() {
		time.Sleep(time.Millisecond)
	}
	if added != len(earlyPathChecks) {
		t.Errorf("應觸發 %d 次，實際 %d 次", len(earlyPathChecks), added)
	}
}
