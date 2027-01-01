package p2p

import (
	"cmp"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
	"github.com/pion/webrtc/v4"

	"yourdesk/internal/authlog"
)

const (
	// 傳送資料期間每隔 trialCheckInterval 確認一次路徑，閒置時由函式庫每 2 秒檢查一次。傳輸層在中斷後
	// 第 1、3、7 秒重送，改道須趕在第 3 秒之前，否則要多停 4 秒。
	trialCheckInterval = 500 * time.Millisecond
	// 檢查超過最近往返時間的兩倍再加餘裕仍沒有回覆，就視為遺失。資料排隊時回覆會變慢，不可設得太短。
	trialGraceMargin = 200 * time.Millisecond
	trialGraceMin    = 500 * time.Millisecond
	trialGraceMax    = 2 * time.Second
	// 同一個介面的連接埠一起排隊，回覆時間相近，等待時間減半。
	trialPortGraceMin = 150 * time.Millisecond
	// 送出的資料停滯超過一次往返再加這麼久就開始比較，不必等到檢查逾時；是否改道的條件不變。單獨一則訊息最慢
	// 在往返之後 0.2 秒獲得確認，不會因此誤判。慢速線路也可能停滯，因此最多每隔 trialSuspectRest 一次。
	trialSuspect     = 300 * time.Millisecond
	trialSuspectRest = 2 * time.Second
	// 比較開始後，檢查都有回覆、資料卻一直沒有進展這麼久，就表示使用中的路徑只通過檢查。停滯期間每隔三次往返
	// 加 0.1 秒會送出極小的訊息（stallProbe），對端再隔一次往返與最多 0.2 秒確認，因此往返時間長時須等久一點。
	trialStuck       = time.Second
	trialStuckMargin = 500 * time.Millisecond
	// 停滯期間至少每 0.1 秒回報一次；超過這麼久沒有回報就是已有進展。
	trialStuckFresh = 250 * time.Millisecond
	// 比較時每隔 trialInterval 檢查每條路徑一次。備用路徑多收到 trialLead 次回覆才改道，
	// 因此 1 秒以內的停頓不會改道；各路徑同樣不穩時分不出高下，也不會改道。
	trialInterval = 200 * time.Millisecond
	// 連接埠只看最初 trialPortLead 輪就可能決定，這幾輪檢查得較密。比較在停滯至少 0.3 秒後才開始，
	// 因此仍符合上面 1 秒的條件。
	trialPortInterval = 100 * time.Millisecond
	trialRounds       = 20
	trialLead         = 6
	// 同一個介面的連接埠會一起受到訊號不良影響，差異只可能來自個別連線被封住；更換也沒有其他代價。
	trialPortLead = 3
	trialBackups  = 8 // 一次最多比較幾條備用路徑。
	// 指定新路徑的訊息也可能遺失，在檢視端跟上之前重複送出。
	nominateInterval = 150 * time.Millisecond
	nominateLimit    = 3 * time.Second
)

// pathTrial 處理仍有少數封包通過、或只有一個方向中斷的路徑。這時兩端偶爾還會收到對方的檢查，
// 只看有沒有收到會一直認為路徑正常；檢查有沒有得到回覆則同時反映兩個方向。
//
// 只由被控端執行：檢查沒有得到回覆時，在所有可用的路徑密集檢查並比較；同一條路徑換一個本機連接埠
// 也列入比較（portSwitcher），只有單一連線被封住時不必改走其他介面。備用路徑明顯較好就以 ICE 的
// 重新指定（draft-thatcher-ice-renomination）要求檢視端改道，再由檢視端在新路徑送來的檢查跟著改道。
// 函式庫能接受這種要求，但沒有提供送出的方法，因此在 socket 這一層自行送出。
//
// 路由器重新撥號或重新配置連接埠時，兩端的程式都沒有變動，對方看到的位址卻改變了，也由這裡接上：
//   - 檢視端的位址改變：檢視端接通後只檢查它使用中的路徑，因此由其他位址收到它的檢查，就表示它已改由那裡
//     送出（appeared），立即與原本的位址比較。
//   - 被控端的位址改變：檢視端收得到資料，卻仍回報到舊的位址。檢查有回覆而資料停滯時，重新指定同一條路徑，
//     檢視端就會改為送往新的位址；位址沒有改變時不起作用。
type pathTrial struct {
	paths   *pathFailover
	resume  func()       // 更換連接埠後呼叫。
	checked atomic.Int64 // 最近一次檢查使用中路徑的時間。

	mu            sync.Mutex
	done          <-chan struct{} // 工作階段結束時關閉；nil 表示尚未接通。
	local, remote webrtc.ICEParameters
	sockets       []*probeLimitUDP
	waiting       probeID // 等候回覆的檢查；空白表示沒有。
	sent          time.Time
	timer         *time.Timer
	delay         time.Duration // 最近的往返時間；較長的值逐漸遺忘。
	running       bool
	restart       chan struct{} // 比較期間出現新的位址時關閉，重新開始比較。
	suspected     time.Time     // 上次因資料停滯而開始比較的時間。
	stalled       time.Time     // 資料由何時起沒有進展，以及最近一次回報的時間。
	stalledAt     time.Time
	failed        map[expectedPath]bool  // 這次停滯期間已確定只通過檢查的路徑，不再改回去。
	probes        map[probeID]trialProbe // 比較期間送出、尚未回覆的檢查。
	nominations   uint32
}

type probeID [stun.TransactionIDSize]byte

type trialProbe struct {
	path  *trialPath
	round int
	sent  time.Time
}

// trialPath 是由本機 socket 送往 address 的路徑；port 不為 nil 時使用這個連接埠，否則為目前使用的。
// answered 是各輪的往返時間，0 表示沒有回覆。check 是檢視端由新的位址送來的檢查，其他路徑為 nil。
type trialPath struct {
	socket   *probeLimitUDP
	port     *localPort
	key      netip.AddrPort
	address  net.Addr
	check    []byte
	answered [trialRounds]time.Duration
}

func (p *trialPath) send(b []byte) {
	if p.port != nil {
		_, _ = p.port.conn.WriteTo(b, p.address)
	} else {
		_, _ = p.socket.portSwitcher.WriteTo(b, p.address)
	}
}

// lead 是改走這條路徑需要比使用中的多收到幾次回覆。
func (p *trialPath) lead() int {
	if p.port != nil {
		return trialPortLead
	}
	return trialLead
}

// results 返回前 rounds 輪得到幾次回覆，以及平均往返時間。
func (p *trialPath) results(rounds int) (count int, delay time.Duration) {
	for _, d := range p.answered[:rounds] {
		if d > 0 {
			count++
			delay += d
		}
	}
	return count, delay / time.Duration(max(1, count))
}

// compareTrial 依前 rounds 輪的結果決定是否改走 backups 之一；settled 表示使用中的路徑仍可用，不必繼續比較。
func compareTrial(selected *trialPath, backups []*trialPath, rounds int) (better *trialPath, settled bool) {
	count, _ := selected.results(rounds)
	if count*3 > rounds*2 { // 遺失不到三分之一。
		return nil, count >= trialLead-1
	}
	backups = slices.DeleteFunc(slices.Clone(backups), func(p *trialPath) bool {
		answered, _ := p.results(rounds)
		return answered < count+p.lead()
	})
	if len(backups) == 0 {
		return nil, false
	}
	return slices.MaxFunc(backups, func(a, b *trialPath) int {
		answeredA, delayA := a.results(rounds)
		answeredB, delayB := b.results(rounds)
		return cmp.Or(cmp.Compare(answeredA, answeredB), cmp.Compare(delayB, delayA))
	}), false
}

// add 登記可用來送出檢查的 socket。
func (t *pathTrial) add(c *probeLimitUDP) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sockets = append(t.sockets, c)
}

// start 在接通時呼叫。
func (t *pathTrial) start(done <-chan struct{}, local, remote webrtc.ICEParameters) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.done, t.local, t.remote = done, local, remote
}

func (t *pathTrial) grace() time.Duration {
	return min(max(2*t.delay+trialGraceMargin, trialGraceMin), trialGraceMax)
}

// watch 記錄送往使用中路徑的檢查，逾時沒有回覆就開始比較。
func (t *pathTrial) watch(id probeID, now time.Time) {
	t.checked.Store(now.UnixNano())
	established, _ := t.paths.state()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done == nil || t.running || t.waiting != (probeID{}) || !established {
		return
	}
	t.waiting, t.sent = id, now
	if t.timer == nil {
		t.timer = time.AfterFunc(t.grace(), t.overdue)
	} else {
		t.timer.Reset(t.grace())
	}
}

// confirm 在送出資料時呼叫；久未檢查就順便檢查一次，不必等到函式庫的下一次檢查。
func (t *pathTrial) confirm(c *probeLimitUDP, address net.Addr, now time.Time) {
	at, last := now.UnixNano(), t.checked.Load()
	if at-last < int64(trialCheckInterval) || !t.checked.CompareAndSwap(last, at) {
		return
	}
	if established, _ := t.paths.state(); !established {
		return
	}
	if request, err := t.request(0); err == nil {
		t.watch(request.TransactionID, now)
		_, _ = c.portSwitcher.WriteTo(request.Raw, address)
	}
}

func (t *pathTrial) receive(c *probeLimitUDP, port *localPort, source netip.AddrPort, id probeID, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if id == t.waiting {
		t.waiting = probeID{}
		t.timer.Stop()
		t.delay = max(now.Sub(t.sent), t.delay*7/8)
	}
	if probe, ok := t.probes[id]; ok && probe.path.socket == c && probe.path.key == source && (probe.path.port == nil || probe.path.port == port) {
		delete(t.probes, id)
		probe.path.answered[probe.round] = max(1, now.Sub(probe.sent))
	}
}

func (t *pathTrial) overdue() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.waiting != (probeID{}) && !t.running {
		t.beginLocked()
	}
}

// suspect 在送出的資料停滯時呼叫，stalled 是多久沒有進展。
func (t *pathTrial) suspect(stalled time.Duration, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if since := now.Add(-stalled); !since.Equal(t.stalled) {
		t.stalled, t.failed = since, nil
	}
	t.stalledAt = now
	if t.done == nil || t.running || stalled < trialSuspect+t.delay || now.Sub(t.suspected) < trialSuspectRest {
		return
	}
	t.suspected = now
	t.beginLocked()
}

// stuckLocked 回報從 began 起，資料是否一直沒有進展。
func (t *pathTrial) stuckLocked(began, now time.Time) bool {
	return !t.stalled.IsZero() && !t.stalled.After(began) && now.Sub(t.stalledAt) < trialStuckFresh
}

// bypassLocked 在使用中的路徑只通過檢查時選出其他路徑；檢查的結果不能代表它，因此視為全部沒有回覆。
func (t *pathTrial) bypassLocked(selected *trialPath, backups, ports []*trialPath, mature, portMature int) *trialPath {
	backups = slices.DeleteFunc(slices.Clone(backups), func(p *trialPath) bool { return p.port == nil && t.failed[expectedPath{p.socket.socket, p.key}] })
	better, _ := compareTrial(&trialPath{}, backups, mature)
	if better == nil {
		better, _ = compareTrial(&trialPath{}, ports, portMature)
	}
	if better != nil {
		if t.failed == nil {
			t.failed = make(map[expectedPath]bool)
		}
		if better.port == nil {
			t.failed[expectedPath{selected.socket.socket, selected.key}] = true
		}
		slog.Warn("使用中的路徑只通過檢查、資料沒有送達，改用其他路徑")
	}
	return better
}

// appeared 在收到來源不明的檢查時呼叫。確實由檢視端送出時記下這個位址並開始比較；正在比較就重新開始，
// 讓新的位址從第一輪就參與。
func (t *pathTrial) appeared(c *probeLimitUDP, port *localPort, source net.Addr, key netip.AddrPort, packet []byte) {
	t.mu.Lock()
	connected, local, remote := t.done != nil, t.local, t.remote
	t.mu.Unlock()
	if !connected || !t.paths.settled() || t.paths.isSelected(c.socket, key) {
		return
	}
	packet = slices.Clone(packet)
	request := &stun.Message{Raw: packet}
	var username stun.Username
	if request.Decode() != nil || username.GetFrom(request) != nil || username.String() != local.UsernameFragment+":"+remote.UsernameFragment || stun.NewShortTermIntegrity(local.Password).Check(request) != nil {
		return
	}
	c.mu.Lock()
	target := c.targets[key]
	target.address, target.check, target.port = source, packet, port
	c.targets[key] = target
	c.mu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.running {
		t.beginLocked()
	} else if t.restart != nil {
		close(t.restart)
		t.restart = nil
	}
}

func (t *pathTrial) beginLocked() {
	t.waiting, t.running, t.probes, t.restart = probeID{}, true, map[probeID]trialProbe{}, make(chan struct{})
	go t.run(t.done, t.restart, t.grace(), min(max(t.delay+trialGraceMargin/2, trialPortGraceMin), trialGraceMax/2))
}

func (t *pathTrial) run(done, restart <-chan struct{}, grace, portGrace time.Duration) {
	defer func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.restart == nil {
			t.beginLocked()
		} else {
			t.running, t.probes = false, nil
		}
	}()
	selected, backups, ports := t.candidates()
	if selected == nil {
		return
	}
	for _, port := range selected.socket.spares(t.paths.now()) {
		ports = append(ports, &trialPath{socket: selected.socket, port: port, key: selected.key, address: selected.address})
	}
	backups = append(backups, ports...)
	if len(backups) == 0 {
		return
	}
	var started [trialRounds]time.Time
	began := t.paths.now()
	// overdue 返回送出後已超過 limit 的輪數，沒有回覆的才算遺失。
	overdue := func(rounds int, limit time.Duration) (n int) {
		for now := t.paths.now(); n < min(rounds, trialRounds) && now.Sub(started[n]) >= limit; {
			n++
		}
		return n
	}
	rounds := 0
	probe := func() {
		if rounds < trialRounds {
			started[rounds] = t.paths.now()
			t.mu.Lock()
			answered, _ := selected.results(rounds)
			t.mu.Unlock()
			t.probe(selected, rounds, answered > 0)
			for _, path := range backups {
				t.probe(path, rounds, false)
			}
			rounds++
		}
	}
	probe()
	next := time.NewTimer(trialPortInterval)
	defer next.Stop()
	matured := time.NewTimer(portGrace) // 一輪等候期滿就看結果，不必等到下一次送出。
	defer matured.Stop()
	for mature := 0; mature < trialRounds; {
		due := false
		select {
		case <-done:
			return
		case <-restart:
			return
		case <-matured.C:
		case <-next.C:
			due = true
		}
		mature = overdue(rounds, grace)
		t.mu.Lock()
		better, settled := compareTrial(selected, backups, mature)
		if better == nil && !settled {
			better, _ = compareTrial(selected, ports, overdue(rounds, portGrace))
		}
		if now := t.paths.now(); better == nil && t.stuckLocked(began, now) {
			settled = false
			if answered, _ := selected.results(mature); answered >= silentChecks && now.Sub(began) >= max(trialStuck, 5*t.delay+trialStuckMargin) {
				better = t.bypassLocked(selected, backups, ports, mature, overdue(rounds, portGrace))
			}
		}
		t.mu.Unlock()
		if settled {
			return
		}
		if better != nil {
			t.nominate(done, grace, selected, better)
			return
		}
		if due {
			probe()
			if rounds < trialPortLead {
				next.Reset(trialPortInterval)
			} else {
				next.Reset(trialInterval)
			}
		}
		if n := overdue(rounds, portGrace); n < rounds {
			matured.Reset(portGrace - t.paths.now().Sub(started[n]))
		}
	}
}

// candidates 返回使用中的路徑、對端曾經回應過的其他路徑，以及檢視端剛出現的新位址。
func (t *pathTrial) candidates() (selected *trialPath, backups, appeared []*trialPath) {
	_, switchable := t.paths.state()
	t.mu.Lock()
	sockets := slices.Clone(t.sockets)
	t.mu.Unlock()
	for _, c := range sockets {
		c.mu.Lock()
		for key, target := range c.targets {
			path := &trialPath{socket: c, key: key, address: target.address}
			if t.paths.isSelected(c.socket, key) {
				if selected != nil { // 無法辨識對端位址，不知道哪一條才是使用中的。
					c.mu.Unlock()
					return nil, nil, nil
				}
				selected = path
			} else if target.check != nil {
				path.port, path.check = target.port, target.check
				target.port, target.check = nil, nil // 只用於這一次比較。
				c.targets[key] = target
				appeared = append(appeared, path)
			} else if switchable && target.answered && len(backups) < trialBackups {
				backups = append(backups, path)
			}
		}
		c.mu.Unlock()
	}
	return selected, backups, appeared
}

// probe 檢查一次路徑；nominate 表示同時要求檢視端使用它。
func (t *pathTrial) probe(path *trialPath, round int, nominate bool) {
	var nomination uint32
	if nominate {
		nomination = t.nomination()
	}
	request, err := t.request(nomination)
	if err != nil {
		return
	}
	t.mu.Lock()
	t.probes[request.TransactionID] = trialProbe{path, round, t.paths.now()}
	t.mu.Unlock()
	path.send(request.Raw)
}

// nominate 要求檢視端改走 path，直到確定改道。檢視端改道之前送出的檢查若隨後才得到回覆，它的函式庫可能
// 改回原本的路徑，因此改道後仍持續要求一段比往返更長的時間；已經改道時，重複的要求沒有作用。
func (t *pathTrial) nominate(done <-chan struct{}, grace time.Duration, selected, path *trialPath) {
	if path.check != nil {
		// 檢視端已經使用這個位址，不必要求它改道。函式庫收到檢查時才會改道，因此重新交給它一次。
		if t.paths.expect(selected, path) {
			t.forget(selected.key)
			path.socket.use(path.port, path.key, t.paths.now())
			path.socket.replay(receivedPacket{path.check, path.address, path.port})
		}
		return
	}
	arrived := func() bool { return t.paths.isSelected(path.socket.socket, path.key) }
	if path.port != nil {
		// 檢視端已由檢查得知這個連接埠，立即改由它送出；再要求檢視端也改為送往這裡。
		path.socket.use(path.port, path.key, t.paths.now())
		arrived = path.port.heard.Load
		if t.resume != nil {
			go t.resume()
		}
		slog.Warn("目前的連接埠收不到回覆，改用另一個連接埠")
		authlog.Event("path-switched", map[string]any{"reason": "port"})
	} else if !t.paths.expect(selected, path) {
		return
	}
	ticker := time.NewTicker(nominateInterval)
	defer ticker.Stop()
	var moved time.Time
	for start := t.paths.now(); ; {
		now := t.paths.now()
		if moved.IsZero() && arrived() {
			moved = now
			if path.port != nil && t.resume != nil {
				go t.resume() // 檢視端改道後，先前遺失的回報才能送達。
			}
		}
		if moved.IsZero() && now.Sub(start) >= nominateLimit || !moved.IsZero() && now.Sub(moved) >= grace {
			return
		}
		if request, err := t.request(t.nomination()); err == nil {
			path.send(request.Raw)
		}
		select {
		case <-done:
			return
		case <-ticker.C:
		}
	}
}

// forget 在檢視端的位址改變後呼叫；舊的位址不再是可用的路徑，再由它收到檢查時視為新的位址。
func (t *pathTrial) forget(key netip.AddrPort) {
	t.mu.Lock()
	sockets := slices.Clone(t.sockets)
	t.mu.Unlock()
	for _, c := range sockets {
		c.mu.Lock()
		if target, known := c.targets[key]; known {
			target.answered = false
			c.targets[key] = target
		}
		c.mu.Unlock()
	}
}

// nomination 返回下一個數值。對端只接受比先前大的；尚未確認過這條路徑時，第一次要求不會立即生效。
func (t *pathTrial) nomination() uint32 {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.nominations++
	return t.nominations
}

// request 建立路徑檢查；nomination 不為 0 時要求檢視端改走送達的路徑，數值須比先前的大。
func (t *pathTrial) request(nomination uint32) (*stun.Message, error) {
	t.mu.Lock()
	local, remote := t.local, t.remote
	t.mu.Unlock()
	if remote.Password == "" {
		return nil, errors.New("尚未接通")
	}
	setters := []stun.Setter{stun.TransactionID, stun.BindingRequest, stun.NewUsername(remote.UsernameFragment + ":" + local.UsernameFragment), ice.AttrControlling(0), ice.PriorityAttr(1)}
	if nomination != 0 {
		setters = append(setters, ice.UseCandidate(), ice.Nomination(nomination))
	}
	return stun.Build(append(setters, stun.NewShortTermIntegrity(remote.Password), stun.Fingerprint)...)
}
