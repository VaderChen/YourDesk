package p2p

import (
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/stun/v4"
	"github.com/pion/transport/v4"
	"github.com/pion/webrtc/v4"
)

// blockedFlows 模擬會封住單一 UDP 連線的基地台：被封住的方向每秒只放行一個封包，其他連線都正常。
type blockedFlows struct {
	mu      sync.Mutex
	blocked map[string]time.Time // 下一次放行的時間。
	last    [2]string            // 最近傳送資料的連線：由被控端送出、由檢視端送出。
	sealed  bool                 // 完全不放行。
}

func (f *blockedFlows) drop(from, to string, packet []byte) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(packet) > 0 && packet[0] > 3 {
		if strings.HasPrefix(from, "10.0.0.1:") {
			f.last[0] = from + to
		} else {
			f.last[1] = from + to
		}
	}
	next, blocked := f.blocked[from+to]
	if now := time.Now(); blocked && (f.sealed || now.Before(next)) {
		return true
	} else if blocked {
		f.blocked[from+to] = now.Add(time.Second)
	}
	return false
}

// block 封住目前傳送資料的連線，返回它的名稱。
func (f *blockedFlows) block(fromHost, both bool) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.blocked == nil {
		f.blocked = map[string]time.Time{}
	}
	if fromHost || both {
		f.blocked[f.last[0]] = time.Time{}
	}
	if !fromHost || both {
		f.blocked[f.last[1]] = time.Time{}
	}
	return f.last[0]
}

// 途中的設備封住使用中的 UDP 連線時，被控端須換一個連接埠繼續；兩端都只有一個位址，沒有其他路徑可用，
// 檢視端也沒有表明支援改道。連續被封住也一樣，工作階段與未送達的資料都要保留。
func TestSessionLeavesBlockedConnection(t *testing.T) {
	for _, tc := range []struct {
		name           string
		fromHost, both bool
	}{{"被控端送出", true, false}, {"檢視端送出", false, false}, {"兩個方向", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			var flows blockedFlows
			host, viewer, paths := portPathPeers(t, []string{"10.0.0.1"}, []string{"10.0.0.2"}, flows.drop)
			t.Parallel() // 虛擬網路共用全域計數器，須先依序建立。
			paths.mu.Lock()
			paths.switchable = false
			paths.mu.Unlock()
			var echoed atomic.Int64
			host.control.OnMessage(func(m webrtc.DataChannelMessage) {
				if len(m.Data) == 1 {
					echoed.Add(1)
				}
			})
			var sent int64
			send := func() {
				t.Helper()
				if err := host.control.Send([]byte{1}); err != nil {
					t.Fatal(err)
				}
				sent++
				time.Sleep(20 * time.Millisecond)
				select {
				case <-host.Done():
					t.Fatal("被控端結束了工作階段")
				case <-viewer.Done():
					t.Fatal("檢視端結束了工作階段")
				default:
				}
			}
			for range 50 {
				send()
			}
			for round := range 3 {
				before := flows.block(tc.fromHost, tc.both)
				started := time.Now()
				for range 25 {
					send()
				}
				for sent-echoed.Load() > 5 {
					if send(); time.Since(started) > 5*time.Second { // 檢視端約 7 秒後會自行改道，不可依賴它。
						t.Fatalf("第 %d 次被封住後沒有恢復，未送達 %d", round+1, sent-echoed.Load())
					}
				}
				t.Logf("第 %d 次：%v 後恢復", round+1, time.Since(started).Round(10*time.Millisecond))
				for after := before; after == before; { // 每秒放行的一個封包可能剛好帶回全部資料，更換前就看似恢復。
					if send(); time.Since(started) > 5*time.Second {
						t.Fatal("沒有更換連接埠")
					}
					flows.mu.Lock()
					after = flows.last[0]
					flows.mu.Unlock()
				}
				for range 50 {
					send()
				}
			}
			for started := time.Now(); echoed.Load() < sent; time.Sleep(10 * time.Millisecond) {
				if time.Since(started) > 5*time.Second {
					t.Fatalf("遺失 %d 筆資料", sent-echoed.Load())
				}
			}
		})
	}
}

// 線路暫時中斷時所有連接埠都收不到回覆，不可更換；每次比較使用同一個備用的 socket，不可愈開愈多。
func TestOutageKeepsPort(t *testing.T) {
	var cut atomic.Bool
	host, _, paths := portPathPeers(t, []string{"10.0.0.1"}, []string{"10.0.0.2"}, func(string, string, []byte) bool { return cut.Load() })
	time.Sleep(time.Second)
	selected, _, _ := paths.trial.candidates()
	if selected == nil {
		t.Fatal("無法辨識使用中的路徑")
	}
	ports := selected.socket.portSwitcher
	for range 2 {
		for i := range 120 {
			cut.Store(i < 50)
			if err := host.control.Send([]byte{1}); err != nil {
				t.Fatal(err)
			}
			time.Sleep(50 * time.Millisecond)
		}
		ports.mu.Lock()
		switched, opened := ports.out != ports.origin, len(ports.ports)
		ports.mu.Unlock()
		if switched || opened != 2 {
			t.Fatalf("更換了連接埠：%v，使用 %d 個 socket", switched, opened)
		}
	}
}

// 實際的 socket 上，更換前後由任何一個連接埠送達的封包都要收到，回覆由收到的連接埠送出，關閉後立即返回。
func TestPortSwitcherOnRealSockets(t *testing.T) {
	listen := func() (transport.UDPConn, error) {
		return net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	}
	first, err := listen()
	if err != nil {
		t.Fatal(err)
	}
	peer, err := listen()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	s := newPortSwitcher(first, listen)
	received := make(chan string, 1000)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		b := make([]byte, 1500)
		for {
			n, _, err := s.ReadFrom(b)
			if err != nil {
				return
			}
			received <- string(b[:n])
			if b[0] == 0 { // 檢查須由收到的連接埠回覆。
				_, _ = s.WriteTo(append([]byte{1, 1}, b[2:n]...), peer.LocalAddr())
			}
		}
	}()
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-received:
			if got != want {
				t.Fatalf("收到 %q，應為 %q", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("沒有收到 %q", want)
		}
	}
	b := make([]byte, 1500)
	from := func(want string) string {
		t.Helper()
		_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, address, err := peer.ReadFrom(b)
		if err != nil || string(b[:n]) != want {
			t.Fatalf("對端收到 %q %v，應為 %q", b[:n], err, want)
		}
		return address.String()
	}
	send := func(data string, port *localPort) {
		t.Helper()
		if _, err := peer.WriteTo([]byte(data), port.conn.LocalAddr()); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	target := probeKey(peer.LocalAddr().(*net.UDPAddr).AddrPort())
	used := []*localPort{s.origin}
	check := string(append([]byte{0, 1}, make([]byte, 18)...))
	for i := range portLimit + 2 {
		now = now.Add(portRest/3 + time.Second) // 原本的連接埠還不能再用，須開啟新的；到達上限後輪流使用。
		spares := s.spares(now)
		if len(spares) == 0 {
			t.Fatalf("第 %d 次沒有可用的連接埠", i+1)
		}
		next := spares[0]
		if again := s.spares(now); again[0] != next || len(again) != len(spares) {
			t.Fatal("沒有採用的連接埠應留待下次使用")
		}
		send(check, next) // 比較期間由新的連接埠收到檢查。
		expect(check)
		if from(string(append([]byte{1, 1}, check[2:]...))) != next.conn.LocalAddr().String() {
			t.Fatal("回覆沒有由收到檢查的連接埠送出")
		}
		s.use(next, target, now)
		if _, err := s.WriteTo([]byte("資料"), peer.LocalAddr()); err != nil {
			t.Fatal(err)
		}
		if from("資料") != next.conn.LocalAddr().String() {
			t.Fatal("更換後仍由原本的連接埠送出")
		}
		if !slices.Contains(used, next) {
			used = append(used, next)
		}
		for range 3 { // 對端可能還沒有改道，或有封包仍在途中。
			for _, port := range used {
				send("\x17data", port)
				expect("\x17data")
			}
		}
		if !next.heard.Load() {
			t.Fatal("不知道對端已改道")
		}
	}
	if len(s.ports) != portLimit {
		t.Fatalf("開啟了 %d 個 socket", len(s.ports))
	}
	if err := s.SetDeadline(time.Now()); err != nil { // 函式庫關閉前先中斷讀取。
		t.Fatal(err)
	}
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("設定期限後讀取沒有返回")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, port := range used {
		if _, err := port.conn.WriteTo([]byte{1}, peer.LocalAddr()); err == nil {
			t.Fatal("關閉後仍有 socket 沒有釋放")
		}
	}
}

// 影像在對端確認之前不會繼續送出。連線被封住後沒有新資料可以讓對端發現缺口，更換連接埠後須立即
// 補送，不可等到傳輸層逾時。
func TestBlockedBurstResumesAfterPortSwitch(t *testing.T) {
	flows := blockedFlows{sealed: true} // 放行的一個封包可能剛好帶回全部資料，不必更換就恢復。
	host, viewer, paths := portPathPeers(t, []string{"10.0.0.1"}, []string{"10.0.0.2"}, flows.drop)
	// Android 與舊版檢視端改道後不會主動回報缺口。
	viewer.pc.SCTP().Transport().ICETransport().OnSelectedCandidatePairChange(func(*webrtc.ICECandidatePair) {})
	var echoed atomic.Int64
	host.control.OnMessage(func(m webrtc.DataChannelMessage) {
		if len(m.Data) == 1 {
			echoed.Add(1)
		}
	})
	time.Sleep(time.Second)
	selected, _, _ := paths.trial.candidates()
	if selected == nil {
		t.Fatal("無法辨識使用中的路徑")
	}
	current := func() *localPort {
		selected.socket.portSwitcher.mu.Lock()
		defer selected.socket.portSwitcher.mu.Unlock()
		return selected.socket.out
	}
	for round := range portLimit - 1 {
		for want := echoed.Load() + 20; echoed.Load() < want; time.Sleep(20 * time.Millisecond) { // 確認目前暢通。
			if err := host.control.Send([]byte{1}); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(200 * time.Millisecond)
		flows.block(true, false)
		blocked, before, want := time.Now(), current(), echoed.Load()+20
		for range 20 {
			if err := host.control.Send([]byte{1}); err != nil {
				t.Fatal(err)
			}
			time.Sleep(2 * time.Millisecond)
		}
		var switched time.Time
		for echoed.Load() < want {
			if time.Sleep(time.Millisecond); switched.IsZero() && current() != before {
				switched = time.Now()
			}
			if time.Since(blocked) > 10*time.Second {
				t.Fatalf("還有 %d 筆沒有送達", want-echoed.Load())
			}
		}
		if switched.IsZero() {
			t.Fatal("沒有更換連接埠")
		}
		t.Logf("第 %d 次：%v 後更換，再經過 %v 全部送達", round+1, switched.Sub(blocked).Round(10*time.Millisecond), time.Since(switched).Round(time.Millisecond))
		if time.Since(switched) > 700*time.Millisecond {
			t.Fatal("更換連接埠後沒有立即補送")
		}
	}
}

// 檢視端改道之前送出的檢查若在改道之後才得到回覆，函式庫會把它當成仍有效的指定而改回原本的連接埠；
// 被封住的若是檢視端送出的方向，不再要求一次就要等到約 7 秒後才會離開。
func TestLateCheckDoesNotUndoPortSwitch(t *testing.T) {
	checks := make(chan time.Time, 100)
	var nominated atomic.Bool
	host, viewer, paths := portPathPeers(t, []string{"10.0.0.1"}, []string{"10.0.0.2"}, func(from, _ string, packet []byte) bool {
		if len(packet) < 20 || packet[0] > 1 {
			return false
		}
		request := packet[0] == 0 && packet[1] == 1
		if strings.HasPrefix(from, "10.0.0.2:") {
			if request {
				select {
				case checks <- time.Now():
				default:
				}
			}
			return false
		}
		if message := (&stun.Message{Raw: packet}); request && message.Decode() == nil && message.Contains(stun.AttrUseCandidate) {
			nominated.Store(true)
		}
		return !request && !nominated.Load() // 接通時先收到指定，才由回覆確認路徑可用。
	})
	time.Sleep(time.Second)
	selected, _, _ := paths.trial.candidates()
	if selected == nil {
		t.Fatal("無法辨識使用中的路徑")
	}
	port := selected.socket.spares(paths.now())[0]
	path := &trialPath{socket: selected.socket, port: port, key: selected.key, address: selected.address}
	for range 3 { // 比較期間檢視端已確認過這個連接埠。
		request, err := paths.trial.request(0)
		if err != nil {
			t.Fatal(err)
		}
		path.send(request.Raw)
		time.Sleep(100 * time.Millisecond)
	}
	go func() { // 改道後由回傳的資料得知檢視端使用哪一個連接埠。
		for host.control.Send([]byte{1}) == nil {
			time.Sleep(20 * time.Millisecond)
		}
	}()
	// 檢視端每 2 秒檢查一次，單程 10 毫秒：在下一次檢查送出時要求改道，要求會比回覆早到。
	for last := time.Now(); ; {
		at := <-checks
		if interval := at.Sub(last); interval > 1980*time.Millisecond && interval < 2020*time.Millisecond {
			time.Sleep(time.Until(at.Add(1990 * time.Millisecond)))
			break
		}
		last = at
	}
	paths.trial.nominate(host.Done(), trialGraceMin, selected, path)
	time.Sleep(200 * time.Millisecond)
	pair, err := viewer.pc.SCTP().Transport().ICETransport().GetSelectedCandidatePair()
	if want := uint16(port.conn.LocalAddr().(*net.UDPAddr).Port); err != nil || pair == nil || pair.Remote.Port != want {
		t.Fatalf("檢視端使用 %v，應為連接埠 %d", pair, want)
	}
}

// 資料一停滯就開始比較，不必等到路徑檢查逾時；往返時間長時也不多等。封住的時刻與檢查的間隔無關，因此逐一錯開。
func TestStalledDataHastensPortSwitch(t *testing.T) {
	for _, c := range []struct{ delay, limit time.Duration }{
		{10 * time.Millisecond, 860 * time.Millisecond},
		{100 * time.Millisecond, 1205 * time.Millisecond},
	} {
		var total time.Duration
		const rounds = 60
		for round := range rounds {
			synctest.Test(t, func(t *testing.T) {
				total += portSwitchAfterBlock(t, c.delay, time.Duration(round%10)*50*time.Millisecond)
			})
		}
		// 等檢查逾時才開始、依兩次往返才懷疑、前幾輪相隔太久，或期滿後等到下一輪才判斷時，都會超過。
		if mean := total / rounds; mean > c.limit {
			t.Errorf("單程 %v：平均 %v 才更換連接埠，上限 %v", c.delay, mean, c.limit)
		} else {
			t.Logf("單程 %v：平均 %v", c.delay, mean)
		}
	}
}

// portSwitchAfterBlock 在連線 3 秒加 offset 後封住使用中的連接埠，傳回多久後更換。
func portSwitchAfterBlock(t *testing.T, delay, offset time.Duration) time.Duration {
	flows := blockedFlows{sealed: true}
	host, _, paths := delayedPathPeers(t, delay, []string{"10.0.0.1"}, []string{"10.0.0.2"}, flows.drop)
	stop := make(chan struct{})
	var sender sync.WaitGroup
	sender.Go(func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond): // 單獨的封包最久 200 毫秒後才確認，連續傳送才能確定停滯的起點。
				_ = host.sendData(host.control, make([]byte, 1000))
			}
		}
	})
	defer sender.Wait()
	defer close(stop)
	time.Sleep(3*time.Second + offset)
	selected, _, _ := paths.trial.candidates()
	if selected == nil {
		t.Fatal("無法辨識使用中的路徑")
	}
	moved := func() bool {
		s := selected.socket.portSwitcher
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.out != s.origin
	}
	flows.block(true, false)
	started := time.Now()
	for !moved() {
		if time.Sleep(10 * time.Millisecond); time.Since(started) > 5*time.Second {
			t.Fatal("沒有更換連接埠")
		}
	}
	return time.Since(started)
}
