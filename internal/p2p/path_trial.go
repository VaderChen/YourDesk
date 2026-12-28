package p2p

import (
	"cmp"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
	"github.com/pion/webrtc/v4"
)

const (
	// 傳送資料期間至少每隔 trialCheckInterval 確認一次路徑；送出後這麼久都沒有收到任何封包則立即確認。
	// 閒置時由函式庫每 2 秒檢查一次。傳輸層在中斷後第 1、3、7 秒重送，改道須趕在第 3 秒之前，
	// 否則要多停 4 秒。
	trialCheckInterval = time.Second
	trialUnanswered    = 500 * time.Millisecond
	// 檢查超過最近往返時間的兩倍再加餘裕仍沒有回覆，就視為遺失。資料排隊時回覆會變慢，不可設得太短。
	trialGraceMargin = 200 * time.Millisecond
	trialGraceMin    = 500 * time.Millisecond
	trialGraceMax    = 2 * time.Second
	// 比較時每隔 trialInterval 檢查每條路徑一次。備用路徑多收到 trialLead 次回覆才改道，
	// 因此 1 秒以內的停頓不會改道；各路徑同樣不穩時分不出高下，也不會改道。
	trialInterval = 200 * time.Millisecond
	trialRounds   = 20
	trialLead     = 6
	trialBackups  = 8 // 一次最多比較幾條備用路徑。
	// 指定新路徑的訊息也可能遺失，在檢視端跟上之前重複送出。
	nominateInterval = 150 * time.Millisecond
	nominateLimit    = 3 * time.Second
)

// pathTrial 處理仍有少數封包通過、或只有一個方向中斷的路徑。這時兩端偶爾還會收到對方的檢查，
// 只看有沒有收到會一直認為路徑正常；檢查有沒有得到回覆則同時反映兩個方向。
//
// 只由被控端執行：檢查沒有得到回覆時，在所有可用的路徑密集檢查並比較，備用路徑明顯較好就以 ICE 的
// 重新指定（draft-thatcher-ice-renomination）要求檢視端改道，再由檢視端在新路徑送來的檢查跟著改道。
// 函式庫能接受這種要求，但沒有提供送出的方法，因此在 socket 這一層自行送出。
type pathTrial struct {
	paths      *pathFailover
	checked    atomic.Int64 // 最近一次檢查使用中路徑的時間。
	unanswered atomic.Int64 // 送出資料後還沒有收到任何封包，由何時開始；0 表示沒有。

	mu            sync.Mutex
	done          <-chan struct{} // 工作階段結束時關閉；nil 表示尚未接通。
	local, remote webrtc.ICEParameters
	sockets       []*probeLimitUDP
	waiting       probeID // 等候回覆的檢查；空白表示沒有。
	sent          time.Time
	timer         *time.Timer
	delay         time.Duration // 最近的往返時間；較長的值逐漸遺忘。
	running       bool
	probes        map[probeID]trialProbe // 比較期間送出、尚未回覆的檢查。
	nominations   uint32
}

type probeID [stun.TransactionIDSize]byte

type trialProbe struct {
	path  *trialPath
	round int
	sent  time.Time
}

// trialPath 是由本機 socket 送往 address 的路徑。answered 是各輪的往返時間，0 表示沒有回覆。
type trialPath struct {
	socket   *probeLimitUDP
	key      netip.AddrPort
	address  net.Addr
	answered [trialRounds]time.Duration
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
	if len(backups) == 0 {
		return nil, false
	}
	better = slices.MaxFunc(backups, func(a, b *trialPath) int {
		answeredA, delayA := a.results(rounds)
		answeredB, delayB := b.results(rounds)
		return cmp.Or(cmp.Compare(answeredA, answeredB), cmp.Compare(delayB, delayA))
	})
	if answered, _ := better.results(rounds); answered < count+trialLead {
		return nil, false
	}
	return better, false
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
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done == nil || t.running || t.waiting != (probeID{}) || !t.paths.canSwitch() {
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
	at, last, limit := now.UnixNano(), t.checked.Load(), trialCheckInterval
	if !t.unanswered.CompareAndSwap(0, at) && at-t.unanswered.Load() >= int64(trialUnanswered) {
		limit = trialUnanswered
	}
	if at-last < int64(limit) || !t.checked.CompareAndSwap(last, at) || !t.paths.canSwitch() {
		return
	}
	if request, err := t.request(0); err == nil {
		t.watch(request.TransactionID, now)
		_, _ = c.UDPConn.WriteTo(request.Raw, address)
	}
}

func (t *pathTrial) receive(c *probeLimitUDP, source netip.AddrPort, id probeID, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if id == t.waiting {
		t.waiting = probeID{}
		t.timer.Stop()
		t.delay = max(now.Sub(t.sent), t.delay*7/8)
	}
	if probe, ok := t.probes[id]; ok && probe.path.socket == c && probe.path.key == source {
		delete(t.probes, id)
		probe.path.answered[probe.round] = max(1, now.Sub(probe.sent))
	}
}

func (t *pathTrial) overdue() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.waiting == (probeID{}) || t.running {
		return
	}
	t.waiting, t.running, t.probes = probeID{}, true, map[probeID]trialProbe{}
	go t.run(t.done, t.grace())
}

func (t *pathTrial) run(done <-chan struct{}, grace time.Duration) {
	defer func() {
		t.mu.Lock()
		t.running, t.probes = false, nil
		t.mu.Unlock()
	}()
	selected, backups := t.candidates()
	if selected == nil || len(backups) == 0 {
		return
	}
	ticker := time.NewTicker(trialInterval)
	defer ticker.Stop()
	var started [trialRounds]time.Time
	for round, mature := 0, 0; mature < trialRounds; round++ {
		if round < trialRounds {
			started[round] = t.paths.now()
			t.probe(selected, round)
			for _, path := range backups {
				t.probe(path, round)
			}
		}
		select {
		case <-done:
			return
		case <-ticker.C:
		}
		for now := t.paths.now(); mature < min(round+1, trialRounds) && now.Sub(started[mature]) >= grace; {
			mature++
		}
		t.mu.Lock()
		better, settled := compareTrial(selected, backups, mature)
		t.mu.Unlock()
		if settled {
			return
		}
		if better != nil {
			t.nominate(done, selected, better)
			return
		}
	}
}

// candidates 返回使用中的路徑，以及對端曾經回應過的其他路徑。
func (t *pathTrial) candidates() (selected *trialPath, backups []*trialPath) {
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
					return nil, nil
				}
				selected = path
			} else if target.answered && len(backups) < trialBackups {
				backups = append(backups, path)
			}
		}
		c.mu.Unlock()
	}
	return selected, backups
}

func (t *pathTrial) probe(path *trialPath, round int) {
	request, err := t.request(0)
	if err != nil {
		return
	}
	t.mu.Lock()
	t.probes[request.TransactionID] = trialProbe{path, round, t.paths.now()}
	t.mu.Unlock()
	_, _ = path.socket.UDPConn.WriteTo(request.Raw, path.address)
}

// nominate 要求檢視端改走 path，直到被控端也跟著改道。
func (t *pathTrial) nominate(done <-chan struct{}, selected, path *trialPath) {
	if !t.paths.expect(selected, path) {
		return
	}
	ticker := time.NewTicker(nominateInterval)
	defer ticker.Stop()
	for start := t.paths.now(); t.paths.now().Sub(start) < nominateLimit && !t.paths.isSelected(path.socket.socket, path.key); {
		t.mu.Lock()
		t.nominations++ // 對端只接受比先前大的數值；尚未確認過這條路徑時，第一次要求不會立即生效。
		value := t.nominations
		t.mu.Unlock()
		if request, err := t.request(value); err == nil {
			_, _ = path.socket.UDPConn.WriteTo(request.Raw, path.address)
		}
		select {
		case <-done:
			return
		case <-ticker.C:
		}
	}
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
