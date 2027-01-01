package p2p

import (
	"net"
	"net/netip"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/pion/stun/v4"
	"github.com/pion/transport/v4"
	"github.com/pion/transport/v4/vnet"
)

// natNet 模擬路由器：程式看到的位址不變，remap 之後對外改用另一個連接埠，舊的不再有效。
type natNet struct {
	transport.Net
	strict bool          // 只放行曾經送往的位址與連接埠，多數家用路由器如此。
	expire time.Duration // 這麼久沒有送出就不再放行；0 表示一直保留。

	mu    sync.Mutex
	conns []*natUDP
}

type natUDP struct {
	transport.UDPConn // 只用來提供程式看到的位址。
	nat               *natNet
	network           string
	packets           chan natPacket
	closed            chan struct{}
	once              sync.Once

	mu       sync.Mutex
	outside  transport.UDPConn
	allowed  map[string]time.Time // 最近送往各位址的時間。
	deadline time.Time
	changed  chan struct{} // 期限改變時關閉。
}

type natPacket struct {
	data []byte
	from net.Addr
}

func (n *natNet) ListenUDP(network string, address *net.UDPAddr) (transport.UDPConn, error) {
	conn, err := n.Net.ListenUDP(network, address)
	if err != nil {
		return nil, err
	}
	c := &natUDP{UDPConn: conn, nat: n, network: network, packets: make(chan natPacket, 4096), closed: make(chan struct{}), outside: conn, allowed: map[string]time.Time{}, changed: make(chan struct{})}
	n.mu.Lock()
	n.conns = append(n.conns, c)
	n.mu.Unlock()
	go c.receive(conn)
	return c, nil
}

// remap 更換所有對外的連接埠。
func (n *natNet) remap(t *testing.T) {
	t.Helper()
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, c := range n.conns {
		select {
		case <-c.closed:
			continue
		default:
		}
		address := *c.LocalAddr().(*net.UDPAddr)
		address.Port = 0
		outside, err := n.Net.ListenUDP(c.network, &address)
		if err != nil {
			t.Fatal(err)
		}
		c.mu.Lock()
		previous := c.outside
		c.outside, c.allowed = outside, map[string]time.Time{}
		c.mu.Unlock()
		_ = previous.Close()
		go c.receive(outside)
	}
}

func (c *natUDP) receive(outside transport.UDPConn) {
	b := make([]byte, 9000)
	for {
		n, from, err := outside.ReadFrom(b)
		if err != nil {
			return
		}
		c.mu.Lock()
		sent, known := c.allowed[from.String()]
		pass := !c.nat.strict || known && (c.nat.expire == 0 || time.Since(sent) < c.nat.expire)
		c.mu.Unlock()
		if !pass {
			continue
		}
		select {
		case c.packets <- natPacket{slices.Clone(b[:n]), from}:
		default:
		}
	}
}

func (c *natUDP) WriteTo(b []byte, to net.Addr) (int, error) {
	c.mu.Lock()
	outside := c.outside
	c.allowed[to.String()] = time.Now()
	c.mu.Unlock()
	return outside.WriteTo(b, to)
}

func (c *natUDP) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		c.mu.Lock()
		deadline, changed := c.deadline, c.changed
		c.mu.Unlock()
		var expired <-chan time.Time
		if !deadline.IsZero() {
			if !time.Now().Before(deadline) {
				return 0, nil, os.ErrDeadlineExceeded
			}
			expired = time.After(time.Until(deadline))
		}
		select {
		case packet := <-c.packets:
			return copy(b, packet.data), packet.from, nil
		case <-c.closed:
			return 0, nil, net.ErrClosed
		case <-expired:
			return 0, nil, os.ErrDeadlineExceeded
		case <-changed:
		}
	}
}

func (c *natUDP) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = t
	close(c.changed)
	c.changed = make(chan struct{})
	return nil
}

func (c *natUDP) SetDeadline(t time.Time) error { return c.SetReadDeadline(t) }

func (c *natUDP) Close() error {
	c.once.Do(func() { close(c.closed) })
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.outside.Close()
}

// serveAddresses 在虛擬網路中提供位址查詢服務（STUN）。
func serveAddresses(t *testing.T, router *vnet.Router, address string) {
	t.Helper()
	at := net.UDPAddrFromAddrPort(netip.MustParseAddrPort(address))
	network, err := vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{at.IP.String()}})
	if err != nil {
		t.Fatal(err)
	}
	if err = router.AddNet(network); err != nil {
		t.Fatal(err)
	}
	server, err := network.ListenUDP("udp4", at)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	go func() {
		b := make([]byte, 1500)
		for {
			n, from, err := server.ReadFrom(b)
			if err != nil {
				return
			}
			request := &stun.Message{Raw: slices.Clone(b[:n])}
			if request.Decode() != nil {
				continue
			}
			client := from.(*net.UDPAddr)
			if reply, err := stun.Build(stun.NewTransactionIDSetter(request.TransactionID), stun.BindingSuccess, &stun.XORMappedAddress{IP: client.IP, Port: client.Port}, stun.Fingerprint); err == nil {
				_, _ = server.WriteTo(reply.Raw, from)
			}
		}
	}()
}
