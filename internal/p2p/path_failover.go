package p2p

import (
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
}

type pathKey struct {
	local, remote         string
	localPort, remotePort int
	socket                int // 本機實際使用的連接埠；經路由器查得的位址與 localPort 不同。
}

// uses 回報由本機連接埠 socket 送往 target 是否就是這條路徑。無法辨識對端位址時視為是，避免誤擋。
func (k pathKey) uses(socket int, target netip.AddrPort) bool {
	address, err := netip.ParseAddr(k.remote)
	return err != nil || (k.socket == socket && probeKey(netip.AddrPortFrom(address, uint16(k.remotePort))) == target)
}

func newPathFailover() *pathFailover {
	return &pathFailover{now: time.Now, addresses: readLocalAddresses}
}

// apply 須在建立 PeerConnection 前呼叫。
func (f *pathFailover) apply(settings *webrtc.SettingEngine, host bool) error {
	settings.SetICEBindingRequestHandler(func(_ *stun.Message, local, remote ice.Candidate, _ *ice.CandidatePair) bool {
		path := pathKey{local.Address(), remote.Address(), local.Port(), remote.Port(), local.Port()}
		if base := local.RelatedAddress(); base != nil && base.Port != 0 {
			path.socket = base.Port
		}
		return f.request(path)
	})
	if !host {
		return nil
	}
	// 只借用它定期檢查所有路徑的功能。內建的改道依延遲比較，會在兩條正常的路徑之間來回切換，
	// 因此把間隔設為不會到達。
	return settings.SetICERenomination(webrtc.WithRenominationInterval(math.MaxInt64))
}

// request 在收到已驗證的路徑檢查時呼叫，返回 true 表示改用這條路徑。
func (f *pathFailover) request(path pathKey) bool {
	silent := f.silence(path)
	if silent < pathSilence {
		return false
	}
	slog.Warn("原網路路徑已中斷，改用另一條路徑", "silent", silent.Round(time.Millisecond))
	authlog.Event("path-switched", map[string]any{"silentMilliseconds": silent.Milliseconds()})
	return true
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

func (f *pathFailover) use(path pathKey) {
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.selected, f.heard = path, now
	if f.established.IsZero() {
		f.established = now
	}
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
func (f *pathFailover) probeDue(socket int, address netip.AddrPort, target probeTarget, now time.Time) bool {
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
		c.socket = local.Port
	}
	return c
}

type probeLimitUDP struct {
	transport.UDPConn
	paths   *pathFailover
	socket  int
	mu      sync.Mutex
	targets map[netip.AddrPort]probeTarget // 只記錄曾送出檢查的位址，數量不受外來封包影響。
}

type probeTarget struct {
	answered bool // 對端曾由此位址回應。
	sent     time.Time
}

// 同一位址在收送兩邊可能分別以 4 或 16 位元組表示。
func probeKey(address netip.AddrPort) netip.AddrPort {
	return netip.AddrPortFrom(address.Addr().Unmap().WithZone(""), address.Port())
}

func (c *probeLimitUDP) WriteTo(b []byte, address net.Addr) (int, error) {
	if len(b) > 1 && b[0] == 0 && b[1] == 1 && stun.IsMessage(b) { // 只處理 Binding Request。
		if target, ok := address.(*net.UDPAddr); ok {
			key := probeKey(target.AddrPort())
			c.mu.Lock()
			state, now := c.targets[key], c.paths.now()
			due := c.paths.probeDue(c.socket, key, state, now)
			if due {
				state.sent = now
				c.targets[key] = state
			}
			c.mu.Unlock()
			if !due {
				return len(b), nil
			}
		}
	}
	return c.UDPConn.WriteTo(b, address)
}

func (c *probeLimitUDP) ReadFrom(b []byte) (int, net.Addr, error) {
	n, address, err := c.UDPConn.ReadFrom(b)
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
	pc.SCTP().Transport().ICETransport().OnSelectedCandidatePairChange(func(pair *webrtc.ICECandidatePair) {
		if pair == nil || pair.Local == nil || pair.Remote == nil || !p.reach(pc) { // 選定後不再更換連線，paths 才不會混入另一條的狀態。
			return
		}
		path := pathKey{pair.Local.Address, pair.Remote.Address, int(pair.Local.Port), int(pair.Remote.Port), int(pair.Local.Port)}
		if pair.Local.RelatedPort != 0 {
			path.socket = int(pair.Local.RelatedPort)
		}
		paths.use(path)
		paths.through(localAddressOf(pair))
		p.pathDelay.reset()
	})
}
