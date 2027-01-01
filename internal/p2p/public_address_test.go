package p2p

import (
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/stun/v4"
	"github.com/pion/webrtc/v4"
)

const addressServer = "203.0.113.9:3478"

// publicPeers 的兩端都在路由器之後，另有位址查詢服務；被控端持續送出資料，檢視端原樣送回。
func publicPeers(t *testing.T, network pathNetwork) (host, viewer *Peer, echoed *atomic.Int64) {
	t.Helper()
	network.delay, network.cidr, network.server = 10*time.Millisecond, "203.0.113.0/24", addressServer
	if network.hostIPs == nil {
		network.hostIPs, network.viewerIPs = []string{"203.0.113.1"}, []string{"203.0.113.2"}
	}
	host, viewer, _ = network.connect(t)
	echoed = new(atomic.Int64)
	host.control.OnMessage(func(m webrtc.DataChannelMessage) {
		var c Control
		if len(m.Data) == 1 {
			echoed.Add(1)
		} else if decodeControl(m.Data, &c) == nil {
			host.handleCommand(c)
		}
	})
	stop := make(chan struct{})
	var sender sync.WaitGroup
	sender.Go(func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(33 * time.Millisecond):
				_ = host.sendData(host.control, []byte{1})
			}
		}
	})
	t.Cleanup(func() { close(stop); sender.Wait() })
	return host, viewer, echoed
}

// 對外位址在連線途中改變時，對端允許新位址送入就立即接上；原本要等 7 秒。
func TestSessionFollowsNewPublicAddress(t *testing.T) {
	for _, c := range []struct {
		name          string
		side          int
		plain         bool
		mean, longest time.Duration
	}{
		{"被控端", 0, false, 600 * time.Millisecond, 700 * time.Millisecond}, // 資料停滯約 0.3 秒就開始比較。
		{"被控端，檢視端不會改道", 0, true, 600 * time.Millisecond, 700 * time.Millisecond},
		{"檢視端", 1, false, 1500 * time.Millisecond, 2400 * time.Millisecond}, // 檢視端每 2 秒檢查一次路徑。
		{"檢視端，不會改道", 1, true, 1500 * time.Millisecond, 2400 * time.Millisecond},
	} {
		var total, longest time.Duration
		const rounds = 20
		for round := range rounds {
			synctest.Test(t, func(t *testing.T) {
				nats := [2]*natNet{{}, {}}
				host, viewer, echoed := publicPeers(t, pathNetwork{nats: nats, plain: c.plain})
				time.Sleep(4*time.Second + time.Duration(round)*100*time.Millisecond)
				previous, _, _ := host.paths.trial.candidates()
				for range 2 { // 改變後再次改變，也須接上。
					nats[c.side].remap(t)
					time.Sleep(25 * time.Millisecond) // 改變前送出的先抵達。
					before, start := echoed.Load(), time.Now()
					for echoed.Load() < before+3 {
						if time.Sleep(5 * time.Millisecond); time.Since(start) > 5*time.Second {
							t.Fatalf("%s的位址改變後沒有接上", c.name)
						}
					}
					elapsed := time.Since(start)
					total, longest = total+elapsed/2, max(longest, elapsed)
					time.Sleep(3 * time.Second)
				}
				if _, backups, _ := host.paths.trial.candidates(); c.side == 1 && slices.ContainsFunc(backups, func(path *trialPath) bool { return path.key == previous.key }) {
					t.Fatal("檢視端的舊位址仍列為備用路徑")
				}
				if host.DisconnectReason()+viewer.DisconnectReason() != "" {
					t.Fatal("連線已結束")
				}
				host.paths.trial.mu.Lock()
				defer host.paths.trial.mu.Unlock()
				if host.paths.trial.running {
					t.Fatal("接上之後仍在比較路徑")
				}
			})
		}
		if total/rounds > c.mean || longest > c.longest {
			t.Errorf("%s：平均 %v、最長 %v", c.name, total/rounds, longest)
		} else {
			t.Logf("%s：平均 %v、最長 %v", c.name, total/rounds, longest)
		}
	}
}

// 兩端的路由器都只接受曾經送往的位址時，臨時更換的連接埠無法送達；使用中的連線被封成每秒一個封包後，
// 須改走連線時打通的另一條路徑。Android 檢視端同樣宣告支援，由函式庫處理被控端的要求。
func TestBlockedConnectionUsesAnotherMapping(t *testing.T) {
	for _, plain := range []bool{false, true} {
		for round := range 10 {
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				var last string
				var armed bool
				next := map[string]time.Time{}
				host, viewer, echoed := publicPeers(t, pathNetwork{nats: [2]*natNet{{strict: true, expire: 30 * time.Second}, {strict: true, expire: 30 * time.Second}}, plain: plain, drop: func(from, to string, b []byte) bool {
					mu.Lock()
					defer mu.Unlock()
					key := from + ">" + to
					if !armed {
						if len(b) > 0 && b[0] > 3 && strings.HasPrefix(from, "203.0.113.1:") {
							last = key
						}
						return false
					}
					if key != last {
						return false
					}
					now := time.Now()
					if now.Before(next[key]) {
						return true
					}
					next[key] = now.Add(time.Second)
					return false
				}})
				time.Sleep(50*time.Second + time.Duration(round)*2300*time.Millisecond) // 路由器上的備用通道須一直維持。
				mu.Lock()
				armed = true
				mu.Unlock()
				time.Sleep(25 * time.Millisecond) // 封住前送出的先抵達。
				start := time.Now()
				for flowing := 0; flowing < 5; { // 偶爾通過的封包不算恢復。
					before := echoed.Load()
					if time.Sleep(100 * time.Millisecond); echoed.Load() > before {
						flowing++
					} else {
						flowing = 0
					}
					if time.Since(start) > 6*time.Second {
						t.Fatal("沒有改走另一條路徑")
					}
				}
				if reason := host.DisconnectReason() + viewer.DisconnectReason(); reason != "" {
					t.Fatal(reason)
				}
			})
		}
	}
}

// 對端的路由器不接受新的位址時，檢視端確定自己的位址已改變就提早結束；只是暫時斷線則保留，恢復後接續。
func TestViewerLeavesAfterAddressChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		nats := [2]*natNet{{strict: true}, {strict: true}}
		_, viewer, _ := publicPeers(t, pathNetwork{nats: nats})
		time.Sleep(5 * time.Second)
		nats[1].remap(t)
		start := time.Now()
		<-viewer.Done()
		// 判定中斷約 5～7 秒，再查詢並等候 readdressedGrace。
		if elapsed := time.Since(start); viewer.DisconnectReason() != networkMovedMessage || elapsed < 5*time.Second+readdressedGrace || elapsed > 12*time.Second {
			t.Fatalf("%v 後結束：%s", elapsed, viewer.DisconnectReason())
		}
	})
	for _, everything := range []bool{true, false} { // 完全沒有網路，或只有對端失去回應。
		synctest.Test(t, func(t *testing.T) {
			var cut atomic.Bool
			_, viewer, echoed := publicPeers(t, pathNetwork{nats: [2]*natNet{{strict: true}, {strict: true}}, drop: func(from, to string, _ []byte) bool {
				return cut.Load() && (everything || from != addressServer && to != addressServer)
			}})
			time.Sleep(5 * time.Second)
			cut.Store(true)
			time.Sleep(25 * time.Second)
			cut.Store(false)
			before := echoed.Load()
			time.Sleep(6 * time.Second)
			if viewer.DisconnectReason() != "" || echoed.Load() == before {
				t.Fatalf("暫時斷線後沒有接續：%q", viewer.DisconnectReason())
			}
		})
	}
}

// 位址查詢服務同樣會回覆檢查，但不是可用的路徑。
func TestAddressServerIsNotAPath(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host, _, _ := publicPeers(t, pathNetwork{hostIPs: []string{"203.0.113.1", "203.0.113.11"}, viewerIPs: []string{"203.0.113.2", "203.0.113.12"}})
		time.Sleep(3 * time.Second)
		selected, backups, _ := host.paths.trial.candidates()
		if selected == nil || len(backups) == 0 {
			t.Fatalf("使用中 %v，備用 %d 條", selected, len(backups))
		}
		for _, path := range backups {
			if strings.HasPrefix(path.key.String(), "203.0.113.9:") {
				t.Fatal("把位址查詢服務當成備用路徑")
			}
		}
	})
}

// 偽造的檢查不留下任何紀錄；重播檢視端的檢查時，原本的路徑仍可用就不改道。
func TestForeignChecksDoNotMovePath(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host, _, echoed := publicPeers(t, pathNetwork{})
		time.Sleep(3 * time.Second)
		trial := host.paths.trial
		selected, _, _ := trial.candidates()
		c, stranger := selected.socket, &net.UDPAddr{IP: net.IPv4(203, 0, 113, 77), Port: 7}
		key := probeKey(stranger.AddrPort())
		trial.mu.Lock()
		local, remote := trial.local, trial.remote
		trial.mu.Unlock()
		check := func(username, password string) []byte {
			request, err := stun.Build(stun.TransactionID, stun.BindingRequest, stun.NewUsername(username), stun.NewShortTermIntegrity(password), stun.Fingerprint)
			if err != nil {
				t.Fatal(err)
			}
			return request.Raw
		}
		comparing := func() bool {
			trial.mu.Lock()
			defer trial.mu.Unlock()
			return trial.running
		}
		name := local.UsernameFragment + ":" + remote.UsernameFragment
		for _, forged := range [][]byte{check(name, remote.Password), check("x:"+remote.UsernameFragment, local.Password), check(name, local.Password)[:24], {0, 1}} {
			trial.appeared(c, c.origin, stranger, key, forged)
			c.mu.Lock()
			_, known := c.targets[key]
			c.mu.Unlock()
			if known || comparing() {
				t.Fatal("接受了偽造的檢查")
			}
		}
		connected := func(ago time.Duration) {
			host.paths.mu.Lock()
			defer host.paths.mu.Unlock()
			host.paths.established = time.Now().Add(-ago)
		}
		connected(pathSettle / 2)
		if trial.appeared(c, c.origin, stranger, key, check(name, local.Password)); comparing() {
			t.Fatal("剛接通時就比較")
		}
		connected(pathSettle)
		if trial.appeared(c, c.origin, stranger, key, check(name, local.Password)); !comparing() {
			t.Fatal("沒有比較檢視端的新位址")
		}
		before := echoed.Load()
		time.Sleep(5 * time.Second)
		if again, _, appeared := trial.candidates(); again == nil || again.key != selected.key || len(appeared) != 0 || echoed.Load()-before < 100 {
			t.Fatalf("改走了 %v，仍待比較 %d 個，期間往返 %d 次", again, len(appeared), echoed.Load()-before)
		}
	})
}

func TestPublicAddressChange(t *testing.T) {
	server := net.UDPAddrFromAddrPort(netip.MustParseAddrPort(addressServer))
	peer := &net.UDPAddr{IP: net.IPv4(198, 51, 100, 7), Port: 9}
	type step struct {
		c     *publicAddressUDP
		inner *recordingUDP
	}
	begin := func() step {
		inner := &recordingUDP{}
		c := &publicAddressUDP{inner, &publicAddress{}}
		gather, _ := stun.Build(stun.TransactionID, stun.BindingRequest)
		check, _ := stun.Build(stun.TransactionID, stun.BindingRequest, stun.NewUsername("a:b"))
		_, _ = c.WriteTo(check.Raw, peer) // 送往對端的檢查不可誤認為查詢服務。
		_, _ = c.WriteTo(gather.Raw, server)
		c.state.follow()
		inner.sent = 0
		return step{c, inner}
	}
	reply := func(s step, id [stun.TransactionIDSize]byte, from net.Addr, mapped string) (passed bool) {
		at := netip.MustParseAddrPort(mapped)
		response, err := stun.Build(stun.NewTransactionIDSetter(id), stun.BindingSuccess, &stun.XORMappedAddress{IP: at.Addr().AsSlice(), Port: int(at.Port())})
		if err != nil {
			t.Fatal(err)
		}
		return !s.c.state.reply(s.c, response.Raw, from)
	}
	answer := func(s step, mapped string) {
		t.Helper()
		if s.c.state.query == nil {
			t.Fatal("沒有查詢")
		}
		if reply(s, s.c.state.query.TransactionID, server, mapped) {
			t.Fatal("查詢服務的回覆交給了 ICE")
		}
	}
	observe := func(s step, mapped string) {
		t.Helper()
		if !reply(s, stun.NewTransactionID(), peer, mapped) {
			t.Fatal("對端的回覆沒有交給 ICE")
		}
	}
	const home, moved = "198.51.100.20:4000", "198.51.100.21:4000"

	s := begin()
	observe(s, home)
	answer(s, home)
	for range 50 {
		observe(s, home)
	}
	if s.inner.sent != 1 {
		t.Fatalf("確定後仍查詢，共 %d 次", s.inner.sent)
	}
	s.c.state.interrupted()
	if s.c.state.changed() {
		t.Fatal("尚未得到回覆就判定改變")
	}
	query := s.c.state.query.TransactionID
	for range 3 { // 沒有回覆時重送同一個查詢，較晚的回覆才能採用。
		s.c.state.changed()
	}
	if s.c.state.query.TransactionID != query || s.inner.sent != 6 {
		t.Fatalf("沒有重送同一個查詢，共 %d 次", s.inner.sent)
	}
	answer(s, home)
	if s.c.state.changed() {
		t.Fatal("位址相同卻判定改變")
	}
	answer(s, moved)
	if !s.c.state.changed() {
		t.Fatal("沒有發現位址已改變")
	}
	answer(s, home)
	if s.c.state.changed() {
		t.Fatal("恢復原本的位址後仍判定改變")
	}
	answer(s, moved)
	s.c.state.interrupted()
	if s.c.state.changed() {
		t.Fatal("採用了前一次中斷時查得的位址")
	}
	// 對端以新位址接上後重新確定，不沿用先前的。
	s.inner.sent = 0
	if observe(s, moved); s.inner.sent != 1 {
		t.Fatal("位址改變後沒有重新查詢")
	}
	answer(s, moved)
	s.c.state.interrupted()
	answer(s, moved)
	if s.c.state.changed() {
		t.Fatal("接上後仍以舊位址為準")
	}

	// 先前查詢的回覆不可當成對端看到的位址。
	s = begin()
	observe(s, home)
	late := s.c.state.query.TransactionID
	answer(s, home)
	s.c.state.interrupted()
	if reply(s, late, server, moved) || s.c.state.seen.String() != home || s.c.state.changed() {
		t.Fatal("採用了過時的回覆")
	}

	// 每個目的地使用不同的連接埠，無法判斷；嘗試次數有限。
	s = begin()
	for range 50 {
		observe(s, home)
		answer(s, "198.51.100.20:5000")
	}
	s.c.state.interrupted()
	if s.inner.sent != publicQueries || s.c.state.changed() {
		t.Fatalf("查詢 %d 次", s.inner.sent)
	}
	for i := range 50 {
		observe(s, netip.AddrPortFrom(netip.MustParseAddr("198.51.100.20"), uint16(6000+i)).String())
	}
	if s.inner.sent > publicQueriesOnce {
		t.Fatalf("查詢 %d 次", s.inner.sent)
	}

	// 區域網路內不向外部查詢。
	s = begin()
	if observe(s, "192.168.1.5:4000"); s.inner.sent != 0 {
		t.Fatal("區域網路內的連線仍向外部查詢")
	}
	var none *publicAddress
	none.follow()
	none.interrupted()
	if none.changed() {
		t.Fatal("沒有啟用時判定改變")
	}
}
