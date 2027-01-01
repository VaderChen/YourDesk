package p2p

import (
	"log/slog"
	"net"
	"net/netip"
	"time"

	"github.com/pion/webrtc/v4"

	"yourdesk/internal/authlog"
)

// movedGrace 是確認已換到另一個網路後，再等候的時間。沒有綁定位址的 socket 會改由新網路送出，
// 對端的 NAT 允許時可以直接接續，約需兩次路徑檢查。還有接通時的其他位址時加倍，讓改道先完成。
var movedGrace = 5 * time.Second

// localNetwork 記錄連線實際使用的本機位址，以及接通時本機擁有的所有位址。
type localNetwork struct {
	used  netip.Addr
	known map[netip.Addr]bool
}

// left 判斷是否已離開原本的網路：使用中的位址消失，並取得新的位址。只有消失可能是短暫斷線，
// 同一個位址恢復後可以接續。原本使用 IPv4 時，新位址也須是 IPv4；重新連上同一個 Wi-Fi 時，
// 新的 IPv6 位址可能比原本的 IPv4 更早出現。
func (n localNetwork) left(current map[netip.Addr]bool) bool {
	if !n.known[n.used] || current[n.used] {
		return false
	}
	for ip := range current {
		if !n.known[ip] && (ip.Is4() || !n.used.Is4()) {
			return true
		}
	}
	return false
}

// patience 返回離開原本的網路後還要等候多久。
func (n localNetwork) patience(current map[netip.Addr]bool) time.Duration {
	for ip := range current {
		if n.known[ip] {
			return 2 * movedGrace
		}
	}
	return movedGrace
}

// localAddressOf 返回 pair 使用的本機位址；經路由器查得的位址由沒有綁定的 socket 取得，須由系統的路由判斷。
func localAddressOf(pair *webrtc.ICECandidatePair) netip.Addr {
	text := pair.Local.Address
	if pair.Local.RelatedAddress != "" {
		text = pair.Local.RelatedAddress
	}
	if ip, err := netip.ParseAddr(text); err == nil && !ip.IsUnspecified() {
		return ip.Unmap().WithZone("")
	}
	remote, err := netip.ParseAddr(pair.Remote.Address)
	if err != nil {
		return netip.Addr{}
	}
	conn, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(remote, pair.Remote.Port))) // 不送出封包。
	if err != nil {
		return netip.Addr{}
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap().WithZone("")
}

// leaveLostNetwork 在路徑中斷期間留意本機是否已換到另一個網路，例如改連另一個 Wi-Fi，或對外的位址是否
// 已改變。這時原連線無法恢復，提早結束讓上層重新連線，不必等 ICE 在 30 秒後判定失效。
func (p *Peer) leaveLostNetwork(pc *webrtc.PeerConnection) {
	ticker := time.NewTicker(movedGrace / 5)
	defer ticker.Stop()
	var since time.Time
	p.paths.public.interrupted()
	for {
		select {
		case <-p.Done():
			return
		case <-ticker.C:
		}
		if pc.ICEConnectionState() != webrtc.ICEConnectionStateDisconnected {
			return
		}
		current, err := p.paths.addresses()
		network := p.paths.localNetwork()
		left, patience := err == nil && network.left(current), readdressedGrace
		if left {
			patience = network.patience(current)
		}
		if readdressed := p.paths.public.changed(); !left && !readdressed {
			since = time.Time{}
			continue
		}
		if since.IsZero() {
			since = time.Now()
		}
		if time.Since(since) >= patience {
			slog.Warn("本機的網路或對外位址已改變，結束無法恢復的連線")
			authlog.Event("session-network-changed", map[string]any{"publicAddress": !left})
			p.markClosedReason(networkMovedMessage)
			_ = p.Close()
			return
		}
	}
}
