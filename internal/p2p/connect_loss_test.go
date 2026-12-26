package p2p

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/logging"
	"github.com/pion/transport/v4/vnet"
	"github.com/pion/webrtc/v4"
)

// connectThrough 以虛擬網路建立一條連線，回報由交換描述到通道開啟的時間；期限內沒有開啟則為 0。
// pass 決定每個封包是否送達，elapsed 由連線端開始檢查路徑時起算。
func connectThrough(t *testing.T, limit time.Duration, adjust func(host bool, settings *webrtc.SettingEngine), pass func(elapsed time.Duration, c vnet.Chunk) bool) (took time.Duration, offer, answer string) {
	t.Helper()
	host, _, exchange := vnetPair(t, adjust, pass)
	open := make(chan struct{})
	control, err := host.CreateDataChannel(ControlChannel, &webrtc.DataChannelInit{Ordered: boolPtr(true)})
	if err != nil {
		t.Fatal(err)
	}
	control.OnOpen(func() { close(open) })
	start, offer, answer := exchange()
	select {
	case <-open:
		return time.Since(start), offer, answer
	case <-time.After(limit):
		return 0, offer, answer
	}
}

// vnetPair 建立以虛擬網路相連的兩端；exchange 交換描述並返回連線端開始檢查路徑的時間。
func vnetPair(t *testing.T, adjust func(host bool, settings *webrtc.SettingEngine), pass func(elapsed time.Duration, c vnet.Chunk) bool) (host, viewer *webrtc.PeerConnection, exchange func() (start time.Time, offer, answer string)) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	router, err := vnet.NewRouter(&vnet.RouterConfig{CIDR: "10.0.0.0/24", MinDelay: 5 * time.Millisecond, LoggerFactory: logging.NewDefaultLoggerFactory()})
	check(err)
	peer := func(host bool, ip string) *webrtc.PeerConnection {
		network, err := vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{ip}})
		check(err)
		check(router.AddNet(network))
		settings := baseSettings()
		settings.SetNet(network)
		if adjust != nil {
			adjust(host, &settings)
		}
		pc, err := newAPI(settings).NewPeerConnection(webrtc.Configuration{})
		check(err)
		t.Cleanup(func() { _ = pc.Close() })
		return pc
	}
	host, viewer = peer(true, "10.0.0.1"), peer(false, "10.0.0.2")
	var mu sync.Mutex
	var start time.Time
	router.AddChunkFilter(func(c vnet.Chunk) bool {
		mu.Lock()
		defer mu.Unlock()
		return pass == nil || start.IsZero() || pass(time.Since(start), c)
	})
	check(router.Start())
	t.Cleanup(func() { _ = router.Stop() })
	describe := func(from, to *webrtc.PeerConnection, create func() (webrtc.SessionDescription, error)) string {
		t.Helper()
		description, err := create()
		check(err)
		gathered := webrtc.GatheringCompletePromise(from)
		check(from.SetLocalDescription(description))
		<-gathered
		check(to.SetRemoteDescription(*from.LocalDescription()))
		return from.LocalDescription().SDP
	}
	return host, viewer, func() (time.Time, string, string) {
		t.Helper()
		offer := describe(host, viewer, func() (webrtc.SessionDescription, error) { return host.CreateOffer(nil) })
		mu.Lock()
		start = time.Now()
		mu.Unlock()
		answer := describe(viewer, host, func() (webrtc.SessionDescription, error) { return viewer.CreateAnswer(nil) })
		return start, offer, answer
	}
}

// 連線剛開始時網路停頓，恢復後須能接通；函式庫預設 1.6 秒後就不再嘗試。
func TestConnectsAfterInitialOutage(t *testing.T) {
	const outage = 3 * time.Second
	took, _, _ := connectThrough(t, 10*time.Second, nil, func(elapsed time.Duration, _ vnet.Chunk) bool { return elapsed > outage })
	if took == 0 {
		t.Fatal("網路恢復後沒有接通")
	}
	t.Logf("停頓 %v，%v 接通", outage, took)
}

// 加密交握的第一個封包遺失時，不可等待以秒計的重送間隔。
func TestHandshakeLossRecoversQuickly(t *testing.T) {
	const handshake = 22 // DTLS 紀錄類型
	dropped := map[string]bool{}
	took, _, _ := connectThrough(t, 10*time.Second, nil, func(_ time.Duration, c vnet.Chunk) bool {
		if data := c.UserData(); len(data) > 0 && data[0] == handshake && !dropped[c.SourceAddr().String()] {
			dropped[c.SourceAddr().String()] = true
			return false
		}
		return true
	})
	if len(dropped) != 2 {
		t.Fatal("沒有遺失兩端的交握封包", dropped)
	}
	// 兩端各掉一個，都由發起端重送，依序多等 0.2、0.4 秒；函式庫預設須等 1、2 秒。
	if took == 0 || took > 2*time.Second {
		t.Fatalf("交握封包遺失後 %v 才接通", took)
	}
	t.Logf("%v 接通", took)
}

// 兩端都提供 SCTP 初始參數時省略交握；對端是舊版時仍能連線。
func TestSCTPHandshakeSkippedOnlyWhenBothSupport(t *testing.T) {
	const attribute = "a=sctp-init:"
	for _, test := range []struct {
		name         string
		host, viewer bool
	}{{"兩端都支援", true, true}, {"連線端是舊版", true, false}, {"被控端是舊版", false, true}} {
		t.Run(test.name, func(t *testing.T) {
			took, offer, answer := connectThrough(t, 10*time.Second, func(host bool, settings *webrtc.SettingEngine) {
				if host && !test.host || !host && !test.viewer {
					settings.EnableSctpSnap(false)
				}
			}, nil)
			if took == 0 {
				t.Fatal("沒有接通")
			}
			if strings.Contains(offer, attribute) != test.host || strings.Contains(answer, attribute) != (test.host && test.viewer) {
				t.Fatal("連線描述的初始參數不符")
			}
		})
	}
}
