package p2p

import (
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"yourdesk/internal/signaling"
)

func TestLeftNetwork(t *testing.T) {
	known := addressSet("192.168.1.5", "2001:db8::5", "192.168.64.1")
	for _, tc := range []struct {
		name, used string
		current    map[netip.Addr]bool
		want       bool
	}{
		{"沒有變更", "192.168.1.5", known, false},
		{"短暫斷線", "192.168.1.5", addressSet("192.168.64.1"), false},
		{"換到另一個 Wi-Fi", "192.168.1.5", addressSet("172.20.10.2", "192.168.64.1"), true},
		{"原位址仍在，另外接上網路", "192.168.1.5", addressSet("192.168.1.5", "192.168.64.1", "10.0.0.8"), false},
		{"重新連上時 IPv6 先出現", "192.168.1.5", addressSet("2001:db8::9", "192.168.64.1"), false},
		{"使用中的 IPv6 位址已更換", "2001:db8::5", addressSet("2001:db8::9", "192.168.1.5"), true},
		{"改到只有 IPv4 的網路", "2001:db8::5", addressSet("172.20.10.2"), true},
		{"無法判斷使用的位址", "203.0.113.9", addressSet("172.20.10.2"), false},
	} {
		if got := (localNetwork{netip.MustParseAddr(tc.used), known}).left(tc.current); got != tc.want {
			t.Errorf("%s：%v", tc.name, got)
		}
	}
	if n := (localNetwork{netip.MustParseAddr("192.168.1.5"), known}); n.patience(addressSet("172.20.10.2")) != movedGrace || n.patience(addressSet("172.20.10.2", "192.168.64.1")) != 2*movedGrace {
		t.Error("還有其他已知位址時，沒有讓改道先完成")
	}
	if (localNetwork{}).left(known) {
		t.Error("尚未記錄時不應判定")
	}
}

// 經路由器查得的位址由沒有綁定的 socket 取得，須能得知實際使用的本機位址。
func TestLocalAddressOfPair(t *testing.T) {
	remote := &webrtc.ICECandidate{Address: "127.0.0.1", Port: 9}
	for _, tc := range []struct {
		local webrtc.ICECandidate
		want  string
	}{
		{webrtc.ICECandidate{Address: "192.168.1.5"}, "192.168.1.5"},
		{webrtc.ICECandidate{Address: "203.0.113.1", RelatedAddress: "192.168.1.5"}, "192.168.1.5"},
		{webrtc.ICECandidate{Address: "203.0.113.1", RelatedAddress: "0.0.0.0"}, "127.0.0.1"},
	} {
		if got := localAddressOf(&webrtc.ICECandidatePair{Local: &tc.local, Remote: remote}); got.String() != tc.want {
			t.Errorf("%v：%v", tc.local, got)
		}
	}
	if got := localAddressOf(&webrtc.ICECandidatePair{Local: &webrtc.ICECandidate{Address: "host.local"}, Remote: &webrtc.ICECandidate{Address: "peer.local"}}); got.IsValid() {
		t.Error(got)
	}
}

// 之後才取得的位址不算接通時擁有的，改道後也一樣。
func TestKnownAddressesAreFromConnecting(t *testing.T) {
	current := addressSet("192.168.1.5", "192.168.64.1")
	paths := &pathFailover{addresses: func() (map[netip.Addr]bool, error) { return current, nil }}
	paths.through(netip.MustParseAddr("192.168.1.5"))
	current = addressSet("192.168.64.1", "172.20.10.2")
	if !paths.localNetwork().left(current) {
		t.Fatal("沒有發現已換到另一個網路")
	}
	paths.through(netip.MustParseAddr("192.168.64.1"))
	if n := paths.localNetwork(); n.used.String() != "192.168.64.1" || n.known[netip.MustParseAddr("172.20.10.2")] {
		t.Fatalf("改道後的紀錄不正確：%v", n)
	}
}

// 以真正的網路介面連線時，記錄的位址須是本機擁有的位址，否則永遠無法判斷。
func TestConnectedPeersKnowTheirAddress(t *testing.T) {
	if own, err := readLocalAddresses(); err != nil || len(own) == 0 {
		t.Skip("這台電腦沒有可對外連線的位址", err)
	}
	relay := newOfferRelay(t)
	waiting := relay.host(t, t.Context())
	viewer, err := NewViewer(t.Context(), relay.dial(t, signaling.RoleViewer), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	var host *Peer
	select {
	case host = <-waiting:
	case <-time.After(20 * time.Second):
	}
	if host == nil {
		t.Fatal("被控端沒有收到回覆")
	}
	defer host.Close()
	for _, p := range []*Peer{host, viewer} {
		for started := time.Now(); ; time.Sleep(5 * time.Millisecond) {
			n := p.paths.localNetwork()
			if n.known[n.used] {
				break
			}
			if time.Since(started) > 20*time.Second {
				t.Fatalf("使用 %v，本機位址 %v", n.used, n.known)
			}
		}
	}
}

// 換到另一個網路時提早結束；位址只是暫時消失時保留工作階段，恢復後繼續。
func TestSessionLeavesLostNetwork(t *testing.T) {
	for _, moved := range []bool{true, false} {
		name := map[bool]string{true: "換到另一個網路", false: "短暫斷線"}[moved]
		t.Run(name, func(t *testing.T) {
			var addresses atomic.Pointer[map[netip.Addr]bool]
			set := func(values ...string) { current := addressSet(values...); addresses.Store(&current) }
			set("10.0.0.1", "10.0.0.11", "10.0.0.2", "10.0.0.12")
			read := readLocalAddresses
			readLocalAddresses = func() (map[netip.Addr]bool, error) { return *addresses.Load(), nil }
			var cut atomic.Pointer[string]
			host, viewer, _ := twoPathPeers(t, &cut)
			readLocalAddresses = read
			t.Parallel() // 虛擬網路共用全域計數器，須先依序建立。
			// 仍收得到對端時，本機位址的變化不影響連線。
			unaffected := func() {
				t.Helper()
				set("172.20.10.2")
				select {
				case <-viewer.Done():
					t.Fatal("路徑正常卻結束了連線")
				case <-time.After(movedGrace + 3*time.Second):
				}
			}
			unaffected()
			if !moved {
				set()
			}
			everything := "*"
			cut.Store(&everything)
			started := time.Now()
			if moved {
				select {
				case <-viewer.Done():
				case <-time.After(20 * time.Second):
					t.Fatal("換到另一個網路後沒有提早結束")
				}
				if elapsed := time.Since(started); viewer.DisconnectReason() != networkMovedMessage || elapsed < movedGrace+4*time.Second { // 判定中斷約需 5 秒
					t.Fatalf("%v 後結束：%s", elapsed, viewer.DisconnectReason())
				}
				t.Logf("%v 後結束", time.Since(started).Round(100*time.Millisecond))
				return
			}
			time.Sleep(15 * time.Second)
			cut.Store(nil)
			for !viewer.Connected() || !host.Connected() {
				select {
				case <-viewer.Done():
					t.Fatal("短暫斷線結束了工作階段：", viewer.DisconnectReason())
				case <-time.After(50 * time.Millisecond):
				}
				if time.Since(started) > 25*time.Second {
					t.Fatal("恢復後沒有接續")
				}
			}
			unaffected()
		})
	}
}
