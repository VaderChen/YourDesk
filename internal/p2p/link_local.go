package p2p

import (
	"net"
	"net/netip"
	"strings"

	"github.com/pion/transport/v4"
	"github.com/pion/transport/v4/stdnet"
	"github.com/pion/webrtc/v4"
)

// avoidLinkLocal 判斷本機是否有其他位址，可以略過 IPv6 區域連結位址。
func avoidLinkLocal(network transport.Net) bool {
	interfaces, err := network.Interfaces()
	if err != nil {
		return false
	}
	var addresses []net.Addr
	for _, i := range interfaces {
		if found, err := i.Addrs(); err == nil {
			addresses = append(addresses, found...)
		}
	}
	return skipLinkLocal(addresses)
}

// remoteDescription 套用對端的連線資料。舊版對端仍會附上區域連結位址。
func remoteDescription(pc *webrtc.PeerConnection, description webrtc.SessionDescription) error {
	if network, err := stdnet.NewNet(); err == nil && avoidLinkLocal(network) {
		description.SDP = withoutLinkLocal(description.SDP)
	}
	return pc.SetRemoteDescription(description)
}

// skipLinkLocal 判斷是否略過 IPv6 區域連結位址。每個介面都有一個（包括 VPN 與 AirDrop），對端多半
// 連不到，卻會讓要檢查的路徑多出數倍，也最容易讓 socket 停住。沒有其他位址時仍須使用。
func skipLinkLocal(addresses []net.Addr) bool {
	for _, address := range addresses {
		network, ok := address.(*net.IPNet)
		if ok && (network.IP.IsGlobalUnicast() || network.IP.To4() != nil && !network.IP.IsLoopback()) {
			return true
		}
	}
	return false
}

func isLinkLocal(ip net.IP) bool { return ip.To4() == nil && ip.IsLinkLocalUnicast() }

// withoutLinkLocal 移除對端連線資料中的 IPv6 區域連結位址；沒有其他位址時原樣保留。
func withoutLinkLocal(sdp string) string {
	var kept strings.Builder
	others := false
	for line := range strings.Lines(sdp) {
		if fields := strings.Fields(line); len(fields) > 5 && strings.HasPrefix(line, "a=candidate:") {
			if ip, err := netip.ParseAddr(fields[4]); err == nil && ip.Is6() && ip.IsLinkLocalUnicast() {
				continue
			}
			others = true
		}
		kept.WriteString(line)
	}
	if !others {
		return sdp
	}
	return kept.String()
}
