package p2p

import (
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/stun/v4"
	"github.com/pion/transport/v4"
)

const (
	// readdressedGrace 是確認對外位址已改變後，再等候的時間。對端的路由器允許新位址送入時，被控端約 2 秒內
	// 就會接上（pathTrial），舊版約 8 秒；判定中斷已需 5 秒。
	readdressedGrace = 3 * time.Second
	// 查詢服務與對端看到的位址不同時，這種路由器無法判斷，不再嘗試。
	publicQueries     = 3
	publicQueriesOnce = 12 // 整個連線期間的上限，不含中斷期間。
)

// publicAddress 讓檢視端得知自己的對外位址是否已在連線途中改變，例如路由器重新撥號。程式看到的本機位址
// 沒有變動，因此 localNetwork 無法發現；而多數家用路由器只接受曾經送往的位址，兩端都無法再送達對方，
// 原本要等 ICE 在 30 秒後判定失效。
//
// 接通後以使用中的 socket 向收集位址時的同一個查詢服務查詢一次，與對端看到的位址相同才能作為依據；
// 每個目的地使用不同連接埠的路由器，以及區域網路內的連線都不符合。中斷期間再查詢，不同就是已經改變。
type publicAddress struct {
	following atomic.Bool // 已接通。
	silent    silentPath

	mu      sync.Mutex
	servers map[bool]net.Addr // 收集位址時使用的查詢服務；索引為是否使用 IPv4。
	conn    *publicAddressUDP // 使用中的 socket。
	seen    netip.AddrPort    // 對端看到的位址。
	home    netip.AddrPort    // 查詢服務與對端都看到的位址；尚未確定時為零值。
	current netip.AddrPort    // 中斷後查得的位址。
	query   *stun.Message     // 最近的查詢；中斷期間重複送出同一個，往返超過重送間隔時才不會漏掉回覆。
	asked   int               // 為目前的 seen 查詢的次數。
	total   int
}

// 同一位址在收送兩邊可能分別以 4 或 16 位元組表示。
func probeKey(address netip.AddrPort) netip.AddrPort {
	return netip.AddrPortFrom(address.Addr().Unmap().WithZone(""), address.Port())
}

// forPeer 判斷檢查是否送往對端；收集位址時送往查詢服務（STUN）的沒有使用者名稱。
func forPeer(request []byte) bool {
	m := &stun.Message{Raw: request}
	return m.Decode() == nil && m.Contains(stun.AttrUsername)
}

// follow 在接通後呼叫。p 為 nil 時，這裡的方法都不做任何事。
func (p *publicAddress) follow() {
	if p != nil {
		p.following.Store(true)
	}
}

// interrupted 在路徑中斷時呼叫，只採用之後查得的位址。
func (p *publicAddress) interrupted() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.current, p.query = netip.AddrPort{}, nil
	if p.home.IsValid() {
		p.askLocked()
	}
}

// changed 回報對外位址是否已與接通時不同，並再查詢一次供下次使用。沒有網路時沒有回覆，視為未改變。
func (p *publicAddress) changed() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.home.IsValid() {
		return false
	}
	p.askLocked()
	return p.current.IsValid() && p.current != p.home
}

func (p *publicAddress) askLocked() {
	server := p.servers[p.seen.Addr().Is4()]
	if p.conn == nil || server == nil {
		return
	}
	if p.query == nil {
		request, err := stun.Build(stun.TransactionID, stun.BindingRequest, stun.Fingerprint)
		if err != nil {
			return
		}
		p.query = request
	}
	_, _ = p.conn.UDPConn.WriteTo(p.query.Raw, server)
}

// serve 記下收集位址時使用的查詢服務。
func (p *publicAddress) serve(b []byte, address net.Addr) {
	target, ok := address.(*net.UDPAddr)
	if !ok || forPeer(b) {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if v4 := probeKey(target.AddrPort()).Addr().Is4(); p.servers[v4] == nil {
		if p.servers == nil {
			p.servers = make(map[bool]net.Addr)
		}
		p.servers[v4] = address
	}
}

// reply 處理檢查的回覆，返回 true 表示是查詢服務的回覆，不應交給 ICE。
func (p *publicAddress) reply(c *publicAddressUDP, b []byte, from net.Addr) bool {
	response := &stun.Message{Raw: b}
	var mapped stun.XORMappedAddress
	if response.Decode() != nil || mapped.GetFrom(response) != nil {
		return false
	}
	ip, _ := netip.AddrFromSlice(mapped.IP)
	address := probeKey(netip.AddrPortFrom(ip, uint16(mapped.Port)))
	ip = address.Addr()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.query != nil && p.query.TransactionID == response.TransactionID {
		if p.current = address; address == p.seen {
			p.home = address
		}
		return true
	}
	if server := p.servers[ip.Is4()]; server != nil && server.String() == from.String() { // 先前查詢的回覆。
		return true
	}
	if address != p.seen {
		p.seen, p.home, p.asked = address, netip.AddrPort{}, 0
	}
	p.conn = c
	if !p.home.IsValid() && p.asked < publicQueries && p.total < publicQueriesOnce && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
		p.asked++
		p.total++
		p.query = nil
		p.askLocked()
	}
	return false
}

type publicAddressNet struct {
	transport.Net
	state *publicAddress
}

func (n *publicAddressNet) ListenUDP(network string, address *net.UDPAddr) (transport.UDPConn, error) {
	conn, err := n.Net.ListenUDP(network, address)
	if err != nil {
		return nil, err
	}
	return &publicAddressUDP{conn, n.state}, nil
}

type publicAddressUDP struct {
	transport.UDPConn
	state *publicAddress
}

func (c *publicAddressUDP) WriteTo(b []byte, address net.Addr) (int, error) {
	if !c.state.following.Load() && len(b) >= 20 && b[0] == 0 && b[1] == 1 {
		c.state.serve(b, address)
	}
	return c.UDPConn.WriteTo(b, address)
}

func (c *publicAddressUDP) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, address, err := c.UDPConn.ReadFrom(b)
		if err != nil || n < 20 || !c.state.following.Load() {
			return n, address, err
		}
		// 接通後每 2 秒才有一個檢查與它的回覆，影音與檔案資料不必進一步檢查。
		switch {
		case b[0] > 3:
			c.state.silent.heard()
		case b[0] == 0 && b[1] == 1 && c.state.silent.ignores(c.LocalAddr(), address, time.Now()):
			continue
		case b[0] == 1 && b[1] == 1 && c.state.reply(c, b[:n], address):
			continue
		}
		return n, address, err
	}
}
