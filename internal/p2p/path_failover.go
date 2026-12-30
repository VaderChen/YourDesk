package p2p

import (
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
	"github.com/pion/transport/v4"
	"github.com/pion/webrtc/v4"

	"yourdesk/internal/authlog"
)

const (
	// 兩端每 2 秒檢查一次使用中的路徑；連續三次沒有收到才視為中斷，零星丟包不會改道。
	pathSilence = 7 * time.Second
	// 使用中的路徑正常時，備用路徑只需偶爾檢查，足以維持 NAT 映射；兩次沒有收到就全部檢查。
	pathProbeInterval = 20 * time.Second
	pathSuspect       = 5 * time.Second
	// 函式庫每輪會對使用中的路徑檢查兩次，只需送出一次。
	pathRepeat = time.Second
	// 連上後仍未回應的位址不再檢查。
	pathProbeGrace = 5 * time.Second
)

// pathFailover 在使用中的路徑中斷、但另一條路徑仍能收到對端時改走後者，例如拔除有線網路後
// 改用原本就連著的 Wi-Fi。工作階段與傳輸中的檔案都保留，不必等 ICE 判定失效再重新連線。
//
// 被控端定期檢查所有路徑；檢視端由收到的檢查得知哪些路徑可用並先改道，被控端再跟著改道。
// 只限連線時已知的路徑，之後才接上的網路仍須重新連線。
type pathFailover struct {
	now       func() time.Time
	addresses func() (map[netip.Addr]bool, error)

	mu          sync.Mutex
	selected    pathKey
	heard       time.Time // 最近一次由使用中的路徑收到檢查。
	established time.Time
	switchable  bool // 檢視端已表明會改道。
	network     localNetwork
	expected    expectedPath // 已要求檢視端改走的路徑。
	trial       *pathTrial   // 只有被控端使用；建立 socket 前設定，之後不變。
}

type expectedPath struct {
	socket localSocket
	remote netip.AddrPort
}

type pathKey struct {
	local, remote         string
	localPort, remotePort int
	socket                localSocket // 本機實際使用的 socket；經路由器查得的位址與 local 不同。
}

// localSocket 辨識本機的 socket。不同位址的 socket 可能剛好使用相同的連接埠；沒有綁定位址時 address 為空白。
type localSocket struct {
	address netip.Addr
	port    int
}

func newLocalSocket(address netip.Addr, port int) localSocket {
	if address = address.Unmap().WithZone(""); address.IsUnspecified() {
		address = netip.Addr{}
	}
	return localSocket{address, port}
}

// newPathKey 的 base 是經路由器查得的位址所使用的本機位址；直接使用本機位址時 basePort 為 0。
func newPathKey(local string, localPort int, base string, basePort int, remote string, remotePort int) pathKey {
	if basePort == 0 {
		base, basePort = local, localPort
	}
	address, _ := netip.ParseAddr(base)
	return pathKey{local, remote, localPort, remotePort, newLocalSocket(address, basePort)}
}

// uses 回報由 socket 送往 target 是否就是這條路徑。無法辨識對端位址時視為是，避免誤擋。
func (k pathKey) uses(socket localSocket, target netip.AddrPort) bool {
	address, err := netip.ParseAddr(k.remote)
	return err != nil || (k.socket == socket && probeKey(netip.AddrPortFrom(address, uint16(k.remotePort))) == target)
}

func (k pathKey) expected() expectedPath {
	address, err := netip.ParseAddr(k.remote)
	if err != nil {
		return expectedPath{}
	}
	return expectedPath{k.socket, probeKey(netip.AddrPortFrom(address, uint16(k.remotePort)))}
}

func newPathFailover() *pathFailover {
	return &pathFailover{now: time.Now, addresses: readLocalAddresses}
}

// apply 須在建立 PeerConnection 前呼叫。
func (f *pathFailover) apply(settings *webrtc.SettingEngine, host bool) error {
	settings.SetICEBindingRequestHandler(func(_ *stun.Message, local, remote ice.Candidate, _ *ice.CandidatePair) bool {
		var base ice.CandidateRelatedAddress
		if related := local.RelatedAddress(); related != nil {
			base = *related
		}
		return f.request(newPathKey(local.Address(), local.Port(), base.Address, base.Port, remote.Address(), remote.Port()))
	})
	if !host {
		return nil
	}
	f.trial = &pathTrial{paths: f}
	// 只借用它定期檢查所有路徑的功能。內建的改道依延遲比較，會在兩條正常的路徑之間來回切換，
	// 因此把間隔設為不會到達。
	return settings.SetICERenomination(webrtc.WithRenominationInterval(math.MaxInt64))
}

// request 在收到已驗證的路徑檢查時呼叫，返回 true 表示改用這條路徑。
func (f *pathFailover) request(path pathKey) bool {
	if f.follow(path) {
		slog.Warn("原網路路徑大量遺失封包，改用另一條路徑")
		authlog.Event("path-switched", map[string]any{"reason": "loss"})
		return true
	}
	silent := f.silence(path)
	if silent < pathSilence {
		return false
	}
	slog.Warn("原網路路徑已中斷，改用另一條路徑", "silent", silent.Round(time.Millisecond))
	authlog.Event("path-switched", map[string]any{"silentMilliseconds": silent.Milliseconds()})
	return true
}

// expect 記下已要求檢視端改走 path；使用中的路徑已不是 selected 時返回 false。
func (f *pathFailover) expect(selected, path *trialPath) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.selected.uses(selected.socket.socket, selected.key) {
		return false
	}
	f.expected = expectedPath{path.socket.socket, path.key}
	return true
}

// follow 判斷檢視端是否已依要求改走 path。檢視端接通後只檢查它使用中的路徑，因此收到檢查即代表已改道。
func (f *pathFailover) follow(path pathKey) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.expected == (expectedPath{}) || path == f.selected || path.expected() != f.expected {
		return false
	}
	f.selected, f.heard, f.expected = path, f.now(), expectedPath{}
	return true
}

func (f *pathFailover) isSelected(socket localSocket, remote netip.AddrPort) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.selected.uses(socket, remote)
}

// canSwitch 回報是否已接通，而且檢視端支援改道。
func (f *pathFailover) canSwitch() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.switchable && !f.established.IsZero()
}

// silence 返回使用中的路徑已中斷多久；達到門檻時改記 path 為使用中的路徑。
func (f *pathFailover) silence(path pathKey) time.Duration {
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.established.IsZero() {
		return 0
	}
	silent := now.Sub(f.heard)
	if path == f.selected || silent >= pathSilence {
		f.heard = now
	}
	if path == f.selected {
		return 0
	}
	if silent >= pathSilence {
		f.selected = path
	}
	return silent
}

// use 記錄目前使用的路徑，返回是否為接通後的改道。
func (f *pathFailover) use(path pathKey) (moved bool) {
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.selected, f.heard, f.expected = path, now, expectedPath{}
	if f.established.IsZero() {
		f.established = now
		return false
	}
	return true
}

// through 記錄使用中的路徑經過哪個本機位址；接通時擁有的位址只讀取一次。
func (f *pathFailover) through(local netip.Addr) {
	f.mu.Lock()
	known := f.network.known
	f.mu.Unlock()
	if known == nil {
		known, _ = f.addresses()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.network = localNetwork{local, known}
}

func (f *pathFailover) localNetwork() localNetwork {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.network
}

// allowSwitch 在對端表明支援改道後呼叫。不支援的檢視端（舊版與 Android）收到備用路徑的檢查，
// 會誤以為被控端仍有回應，使用中的路徑中斷時要晚數秒至約 30 秒才發現。
func (f *pathFailover) allowSwitch() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.switchable = true
}

// probeDue 決定是否送出一次路徑檢查。
func (f *pathFailover) probeDue(socket localSocket, address netip.AddrPort, target probeTarget, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case f.established.IsZero():
		return true
	case f.selected.uses(socket, address):
		return now.Sub(target.sent) >= pathRepeat
	case !target.answered || !f.switchable:
		return now.Sub(f.established) < pathProbeGrace
	case now.Sub(f.heard) >= pathSuspect:
		return true
	default:
		return now.Sub(target.sent) >= pathProbeInterval
	}
}

// probeLimitNet 減少備用路徑的檢查次數；其他封包原樣送出。
type probeLimitNet struct {
	transport.Net
	paths *pathFailover
}

func (n *probeLimitNet) ListenUDP(network string, address *net.UDPAddr) (transport.UDPConn, error) {
	conn, err := n.Net.ListenUDP(network, address)
	if err != nil {
		return nil, err
	}
	return newProbeLimitUDP(conn, n.paths), nil
}

func newProbeLimitUDP(conn transport.UDPConn, paths *pathFailover) *probeLimitUDP {
	c := &probeLimitUDP{UDPConn: conn, paths: paths, targets: make(map[netip.AddrPort]probeTarget)}
	if local, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		c.socket = newLocalSocket(local.AddrPort().Addr(), local.Port)
	}
	if paths.trial != nil {
		paths.trial.add(c)
	}
	return c
}

type probeLimitUDP struct {
	transport.UDPConn
	paths   *pathFailover
	socket  localSocket
	mu      sync.Mutex
	targets map[netip.AddrPort]probeTarget // 只記錄曾送出檢查的位址，數量不受外來封包影響。
}

type probeTarget struct {
	answered bool // 對端曾由此位址回應。
	sent     time.Time
	address  net.Addr
}

// 同一位址在收送兩邊可能分別以 4 或 16 位元組表示。
func probeKey(address netip.AddrPort) netip.AddrPort {
	return netip.AddrPortFrom(address.Addr().Unmap().WithZone(""), address.Port())
}

func (c *probeLimitUDP) WriteTo(b []byte, address net.Addr) (int, error) {
	trial := c.paths.trial
	if len(b) > 1 && b[0] == 0 && b[1] == 1 && stun.IsMessage(b) { // 只處理 Binding Request。
		if target, ok := address.(*net.UDPAddr); ok {
			key := probeKey(target.AddrPort())
			c.mu.Lock()
			state, now := c.targets[key], c.paths.now()
			due := c.paths.probeDue(c.socket, key, state, now)
			if due {
				state.sent, state.address = now, address
				c.targets[key] = state
			}
			c.mu.Unlock()
			if !due {
				return len(b), nil
			}
			if trial != nil && c.paths.isSelected(c.socket, key) {
				trial.watch(probeID(b[8:20]), now)
			}
		}
	} else if trial != nil && len(b) > 0 && b[0] > 3 { // STUN 以外的封包只會送往使用中的路徑。
		trial.confirm(c, address, c.paths.now())
	}
	return c.UDPConn.WriteTo(b, address)
}

func (c *probeLimitUDP) ReadFrom(b []byte) (int, net.Addr, error) {
	n, address, err := c.UDPConn.ReadFrom(b)
	if trial := c.paths.trial; trial != nil && n > 0 {
		trial.unanswered.Store(0)
	}
	// STUN 以外的封包首位元組不小於 4，影音與檔案資料不必進一步檢查。
	if err == nil && n > 0 && b[0] < 4 && stun.IsMessage(b[:n]) {
		if source, ok := address.(*net.UDPAddr); ok {
			key := probeKey(source.AddrPort())
			c.mu.Lock()
			if state, known := c.targets[key]; known && !state.answered {
				state.answered = true
				c.targets[key] = state
			}
			c.mu.Unlock()
			if trial := c.paths.trial; trial != nil && b[0] == 1 && b[1] == 1 { // Binding Success。
				trial.receive(c, key, probeID(b[8:20]), c.paths.now())
			}
		}
	}
	return n, address, err
}

// watchPath 記錄使用中的路徑；改道後往返時間可能不同，須重新量測。
func (p *Peer) watchPath(pc *webrtc.PeerConnection) {
	paths := p.paths
	if paths == nil {
		return
	}
	transport := pc.SCTP().Transport().ICETransport()
	transport.OnSelectedCandidatePairChange(func(pair *webrtc.ICECandidatePair) {
		if pair == nil || pair.Local == nil || pair.Remote == nil || !p.reach(pc) { // 選定後不再更換連線，paths 才不會混入另一條的狀態。
			return
		}
		path := newPathKey(pair.Local.Address, int(pair.Local.Port), pair.Local.RelatedAddress, int(pair.Local.RelatedPort), pair.Remote.Address, int(pair.Remote.Port))
		if paths.trial != nil {
			local, localErr := transport.GetLocalParameters()
			remote, remoteErr := transport.GetRemoteParameters()
			if localErr == nil && remoteErr == nil {
				paths.trial.start(p.Done(), local, remote)
			}
		}
		moved := paths.use(path)
		paths.through(localAddressOf(pair))
		p.pathDelay.reset()
		p.screenLink.reset()
		if moved {
			go p.resumeOnPath(pc)
		}
	})
}

// resumeOnPath 在改道後呼叫，讓對端與傳輸層立即得知，不必等到下一次定期檢查（最久 2 秒）或重送（最久 5 秒）。
func (p *Peer) resumeOnPath(pc *webrtc.PeerConnection) {
	if p.paths.trial == nil {
		// 被控端收到檢視端在新路徑送出的檢查才會跟著改道。做法與 hastenPath 相同。
		_ = pc.AddICECandidate(webrtc.ICECandidateInit{Candidate: fmt.Sprintf("candidate:1 1 tcp 1 127.0.0.1 %d typ host tcptype passive", p.pathMoves.Add(1))})
	}
	p.exposeLoss()
}
