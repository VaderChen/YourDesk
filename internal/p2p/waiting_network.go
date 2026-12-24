package p2p

import (
	"context"
	"errors"
	"maps"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/stun/v4"
	"github.com/pion/transport/v4"
	"yourdesk/internal/authlog"
)

// Host 的 offer 可能待機數小時才被使用，期間必須維持其中的位址有效。
const natKeepaliveInterval = 20 * time.Second

// 測試以替身模擬切換網路；正式執行不變更。
var (
	networkWatchInterval = 5 * time.Second
	readLocalAddresses   = localAddresses
)

// ErrNetworkChanged 讓 Host 以新網路的位址重新註冊，不沿用失效的 offer。
var ErrNetworkChanged = errors.New("本機網路已變更，重新建立待機連線資料")

// natKeepaliveNet 在待機期間沿用原 socket 定期查詢同一 STUN 服務，避免 NAT
// 回收公開位址的映射（RFC 8445 5.1.1.4）。waiting 結束後由 ICE 自行維持。
type natKeepaliveNet struct {
	transport.Net
	waiting  context.Context
	interval time.Duration
}

func (n *natKeepaliveNet) ListenUDP(network string, address *net.UDPAddr) (transport.UDPConn, error) {
	conn, err := n.Net.ListenUDP(network, address)
	if err != nil {
		return nil, err
	}
	return &natKeepaliveUDP{UDPConn: conn, waiting: n.waiting, interval: n.interval, closed: make(chan struct{})}, nil
}

type natKeepaliveUDP struct {
	transport.UDPConn
	waiting  context.Context
	interval time.Duration
	started  sync.Once
	ended    sync.Once
	closed   chan struct{}
	last     atomic.Pointer[[stun.TransactionIDSize]byte]
}

// 收到 answer 前，socket 送出的 STUN Binding Request 只會是位址查詢。
func (c *natKeepaliveUDP) WriteTo(b []byte, address net.Addr) (int, error) {
	n, err := c.UDPConn.WriteTo(b, address)
	if err == nil && c.waiting.Err() == nil && stun.IsMessage(b) {
		c.started.Do(func() { go c.keepalive(address) })
	}
	return n, err
}

func (c *natKeepaliveUDP) keepalive(server net.Addr) {
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()
	for {
		select {
		case <-c.waiting.Done():
			return
		case <-c.closed:
			return
		case <-ticker.C:
		}
		request, err := stun.Build(stun.TransactionID, stun.BindingRequest, stun.Fingerprint)
		if err != nil {
			continue
		}
		c.last.Store(&request.TransactionID)
		// 暫時無網路時留待下次；網路變更另由 watchNetwork 處理。
		_, _ = c.UDPConn.WriteTo(request.Raw, server)
	}
}

// 保活回覆不交給 ICE，避免被當成來路不明的連線檢查。
func (c *natKeepaliveUDP) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, address, err := c.UDPConn.ReadFrom(b)
		if err == nil && c.keepaliveReply(b[:n]) {
			continue
		}
		return n, address, err
	}
}

func (c *natKeepaliveUDP) keepaliveReply(b []byte) bool {
	id := c.last.Load()
	return id != nil && stun.IsMessage(b) && [stun.TransactionIDSize]byte(b[8:20]) == *id
}

func (c *natKeepaliveUDP) Close() error {
	c.ended.Do(func() { close(c.closed) })
	return c.UDPConn.Close()
}

// localAddresses 只取可對外連線的單播位址；loopback 與 link-local 不影響 offer。
func localAddresses() (map[netip.Addr]bool, error) {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	result := make(map[netip.Addr]bool)
	for _, address := range addresses {
		prefix, err := netip.ParsePrefix(address.String())
		if err != nil {
			continue
		}
		if ip := prefix.Addr().Unmap(); ip.IsGlobalUnicast() {
			result[ip] = true
		}
	}
	return result, nil
}

// offer 內的位址消失，或出現新的 IPv4 網路時才算變更。IPv6 隱私位址會定期
// 新增，舊位址仍有效，不因此重新註冊。
func offerOutdated(offered, current map[netip.Addr]bool) bool {
	for ip := range offered {
		if !current[ip] {
			return true
		}
	}
	for ip := range current {
		if ip.Is4() && !offered[ip] {
			return true
		}
	}
	return false
}

// watchNetwork 連續兩次讀到相同的新狀態才通知，略過切換途中的短暫狀態。
func watchNetwork(ctx context.Context, offered map[netip.Addr]bool, read func() (map[netip.Addr]bool, error), interval time.Duration, changed func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var previous map[netip.Addr]bool
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		current, err := read()
		if err != nil || !offerOutdated(offered, current) {
			previous = nil
			continue
		}
		if previous != nil && maps.Equal(previous, current) {
			authlog.Event("host-network-changed", map[string]any{"offered": len(offered), "current": len(current)})
			changed()
			return
		}
		previous = current
	}
}
