package p2p

import (
	"net"
	"net/netip"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/transport/v4"
)

// 有些基地台與路由器會在傳送途中封住某一條 UDP 連線：同一組位址與連接埠每秒只放行一個封包，兩端的
// 其他連線都正常，只要繼續傳送就不會恢復。偶爾通過的封包足以讓 ICE 認為路徑正常，工作階段卻已停住。
// 這時換一個本機連接埠即可繼續，見 docs/NETWORK-SWITCH-2026-12-25.md（單一連線被封住）。
const (
	portLimit = 4                // 包括原本的連接埠；被封住的停用後會恢復，因此輪流使用。
	portRest  = 20 * time.Second // 實測停用 10～20 秒後恢復。
	portQueue = 64
)

// localPort 是實際收送的 socket。
type localPort struct {
	conn  transport.UDPConn
	left  time.Time   // 停止使用的時間。
	heard atomic.Bool // 對端已改為送往這裡。
}

type receivedPacket struct {
	data []byte
	from net.Addr
	port *localPort
}

// portSwitcher 讓一個 ICE 位址可以更換實際使用的本機連接埠，ICE 與上層都不受影響。更換前直接使用原本的
// socket；之後由 ReadFrom 讀取對端正在使用的 socket，其餘 socket 的封包很少，由各自的 goroutine 轉交。
type portSwitcher struct {
	transport.UDPConn // 原本的 socket。
	open              func() (transport.UDPConn, error)
	origin            *localPort
	extra             atomic.Bool // 曾開啟其他連接埠。

	mu       sync.Mutex
	ports    []*localPort
	out      *localPort     // 送往 target 時使用。
	target   netip.AddrPort // 其他位址一律使用原本的連接埠。
	reading  *localPort     // ReadFrom 正在讀取的。
	reader   *localPort     // ReadFrom 應改為讀取的。
	wake     bool           // 已中斷 ReadFrom，等它處理。
	queue    []receivedPacket
	request  probeID // 最近收到的路徑檢查，回覆須由收到的連接埠送出。
	replier  *localPort
	deadline time.Time
	closed   bool
}

func newPortSwitcher(conn transport.UDPConn, open func() (transport.UDPConn, error)) *portSwitcher {
	origin := &localPort{conn: conn}
	return &portSwitcher{UDPConn: conn, open: open, origin: origin, ports: []*localPort{origin}, out: origin, reading: origin, reader: origin}
}

func (s *portSwitcher) ReadFrom(b []byte) (int, net.Addr, error) {
	n, from, _, err := s.receive(b)
	return n, from, err
}

func (s *portSwitcher) receive(b []byte) (int, net.Addr, *localPort, error) {
	for {
		port := s.origin
		if s.extra.Load() {
			s.mu.Lock()
			if s.wake {
				s.wake = false
				_ = s.reading.conn.SetReadDeadline(s.deadline)
				if s.reading != s.reader {
					go s.listen(s.reading)
					s.reading = s.reader
				}
			}
			if len(s.queue) > 0 {
				packet := s.queue[0]
				s.queue = slices.Delete(s.queue, 0, 1)
				s.mu.Unlock()
				n := copy(b, packet.data)
				s.received(packet.port, b[:n], packet.from)
				return n, packet.from, packet.port, nil
			}
			port = s.reading
			s.mu.Unlock()
		}
		n, from, err := port.conn.ReadFrom(b)
		if err == nil {
			if s.extra.Load() {
				s.received(port, b[:n], from)
			}
			return n, from, port, nil
		}
		s.mu.Lock()
		again := s.wake && !s.closed && (s.deadline.IsZero() || time.Now().Before(s.deadline))
		if !again && !s.closed && port != s.origin && !os.IsTimeout(err) { // 後來開啟的 socket 失效，退回原本的。
			s.out, s.reading, s.reader, again = s.origin, s.origin, s.origin, true
		}
		s.mu.Unlock()
		if !again {
			return n, from, port, err
		}
	}
}

// received 記下對端送來的路徑檢查與資料使用哪一個連接埠。
func (s *portSwitcher) received(port *localPort, b []byte, from net.Addr) {
	if len(b) >= 20 && b[0] == 0 && b[1] == 1 {
		s.mu.Lock()
		s.request, s.replier = probeID(b[8:20]), port
		s.mu.Unlock()
	}
	if len(b) == 0 || b[0] <= 3 || port.heard.Load() { // 對端在改道之前也會檢查這條路徑，收到資料才算。
		return
	}
	if source, ok := from.(*net.UDPAddr); ok {
		s.mu.Lock()
		port.heard.Store(probeKey(source.AddrPort()) == s.target)
		s.mu.Unlock()
	}
}

// listen 轉交 ReadFrom 沒有讀取的 socket 收到的封包；對端開始由此傳送資料時，改由 ReadFrom 直接讀取。
func (s *portSwitcher) listen(port *localPort) {
	b := make([]byte, 8192)
	for {
		n, from, err := port.conn.ReadFrom(b)
		s.mu.Lock()
		if err != nil || s.closed {
			s.mu.Unlock()
			return
		}
		if len(s.queue) < portQueue {
			s.queue = append(s.queue, receivedPacket{slices.Clone(b[:n]), from, port})
		}
		takeover := n > 0 && b[0] > 3 && s.reader == s.reading
		if takeover {
			s.reader = port
		}
		s.interrupt()
		s.mu.Unlock()
		if takeover {
			return
		}
	}
}

// interrupt 讓等待中的 ReadFrom 返回；呼叫者須持有鎖。
func (s *portSwitcher) interrupt() {
	s.wake = true
	_ = s.reading.conn.SetReadDeadline(time.Unix(0, 1))
}

func (s *portSwitcher) WriteTo(b []byte, address net.Addr) (int, error) {
	if !s.extra.Load() {
		return s.UDPConn.WriteTo(b, address)
	}
	port := s.origin
	s.mu.Lock()
	if target, ok := address.(*net.UDPAddr); ok && probeKey(target.AddrPort()) == s.target {
		port = s.out
	}
	if len(b) >= 20 && b[0] == 1 && s.replier != nil && probeID(b[8:20]) == s.request {
		port = s.replier
	}
	s.mu.Unlock()
	return port.conn.WriteTo(b, address)
}

// spares 返回可以改用的連接埠，都沒有時開啟一個新的。比較後沒有採用的留待下次使用：檢視端的函式庫會記住
// 收過檢查的每一個位址，直到連線結束都不移除，每次都開啟新的會使它持續增加。
func (s *portSwitcher) spares(now time.Time) (spares []*localPort) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.open == nil {
		return nil
	}
	for _, port := range s.ports {
		if port != s.out && now.Sub(port.left) >= portRest {
			spares = append(spares, port)
		}
	}
	if len(spares) > 0 || len(s.ports) >= portLimit {
		return spares
	}
	conn, err := s.open()
	if err != nil {
		return nil
	}
	port := &localPort{conn: conn}
	s.ports = append(s.ports, port)
	s.extra.Store(true)
	go s.listen(port)
	return []*localPort{port}
}

// use 改由 port 送往 target。
func (s *portSwitcher) use(port *localPort, target netip.AddrPort, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if port != s.out {
		s.out.left = now
		port.heard.Store(false)
	}
	s.out, s.target = port, target
}

// replay 讓 ReadFrom 再返回一次先前收到的封包。
func (s *portSwitcher) replay(packet receivedPacket) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.extra.Store(true)
	s.queue = append(s.queue, packet)
	s.interrupt()
}

func (s *portSwitcher) setDeadline(t time.Time, set func(transport.UDPConn) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deadline = t
	if s.reading != s.origin {
		_ = set(s.reading.conn)
	}
	return set(s.UDPConn)
}

func (s *portSwitcher) SetDeadline(t time.Time) error {
	return s.setDeadline(t, func(c transport.UDPConn) error { return c.SetDeadline(t) })
}

func (s *portSwitcher) SetReadDeadline(t time.Time) error {
	return s.setDeadline(t, func(c transport.UDPConn) error { return c.SetReadDeadline(t) })
}

func (s *portSwitcher) Close() error {
	s.mu.Lock()
	s.closed = true
	ports := s.ports[1:]
	s.ports = s.ports[:1]
	s.mu.Unlock()
	for _, port := range ports {
		_ = port.conn.Close()
	}
	return s.UDPConn.Close()
}
