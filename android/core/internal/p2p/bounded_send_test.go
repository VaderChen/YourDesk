package p2p

import (
	"errors"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/transport/v4"
	"github.com/pion/transport/v4/stdnet"
	"github.com/pion/webrtc/v4"
)

// stalledWrites 模擬作業系統不再接受資料的 socket：與 Go 相同，一直等到期限或關閉。
type stalledWrites struct {
	mu       sync.Mutex
	stalled  bool
	deadline time.Time
	changed  chan struct{}
	closed   chan struct{}
	once     sync.Once
}

func newStalledWrites() *stalledWrites {
	return &stalledWrites{stalled: true, changed: make(chan struct{}), closed: make(chan struct{})}
}

func (s *stalledWrites) update(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *stalledWrites) wait() error {
	for {
		s.mu.Lock()
		stalled, deadline, changed := s.stalled, s.deadline, s.changed
		s.mu.Unlock()
		if !stalled {
			return nil
		}
		var expired <-chan time.Time
		if !deadline.IsZero() {
			expired = time.After(time.Until(deadline))
		}
		select {
		case <-s.closed:
			return net.ErrClosed
		case <-expired:
			return &net.OpError{Op: "write", Err: os.ErrDeadlineExceeded}
		case <-changed:
		}
	}
}

func (s *stalledWrites) SetWriteDeadline(t time.Time) error {
	s.update(func() { s.deadline = t })
	return nil
}

func (s *stalledWrites) WriteTo(b []byte, _ net.Addr) (int, error) {
	if err := s.wait(); err != nil {
		return 0, err
	}
	return len(b), nil
}

func TestBoundedSenderGivesUpOnStalledSocket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sender boundedSender
		conn := newStalledWrites()
		send := func() (time.Duration, error) {
			start := time.Now()
			_, err := sender.writeTo(conn, []byte{1}, nil)
			return time.Since(start), err
		}
		if waited, err := send(); !errors.Is(err, os.ErrDeadlineExceeded) || waited != sendWaitLimit {
			t.Fatalf("第一個封包等待 %v：%v", waited, err)
		}
		for range 5 { // 已知停住，不可每個封包都重新等滿。
			if waited, err := send(); !errors.Is(err, os.ErrDeadlineExceeded) || waited != stalledSendWait {
				t.Fatalf("停住期間等待 %v：%v", waited, err)
			}
		}
		conn.update(func() { conn.stalled = false })
		for i := range 5 {
			if waited, err := send(); err != nil || waited != 0 {
				t.Fatalf("恢復後第 %d 個封包：%v %v", i+1, waited, err)
			}
		}
		// 恢復後的短暫壅塞仍可等待，不會誤丟。
		conn.update(func() { conn.stalled = true })
		time.AfterFunc(100*time.Millisecond, func() { conn.update(func() { conn.stalled = false }) })
		if waited, err := send(); err != nil || waited != 100*time.Millisecond {
			t.Fatalf("短暫壅塞：%v %v", waited, err)
		}
	})
}

// 外層清除期限之後，socket 若停住，下一個封包仍只能等到自己的上限。
func TestBoundedSenderRearmsAfterOuterDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sender boundedSender
		conn := newStalledWrites()
		conn.update(func() { conn.stalled = false })
		if _, err := sender.writeTo(conn, []byte{1}, nil); err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(sender.setDeadline(conn, time.Now().Add(time.Millisecond)), sender.setDeadline(conn, time.Time{})); err != nil {
			t.Fatal(err)
		}
		conn.update(func() { conn.stalled = true })
		time.AfterFunc(time.Minute, func() { conn.update(func() { conn.stalled = false }) })
		start := time.Now()
		if _, err := sender.writeTo(conn, []byte{1}, nil); !errors.Is(err, os.ErrDeadlineExceeded) || time.Since(start) != sendWaitLimit {
			t.Fatalf("等待 %v：%v", time.Since(start), err)
		}
	})
}

func TestLinkLocalAddressesOnlyWhenNeeded(t *testing.T) {
	address := func(values ...string) (result []net.Addr) {
		for _, value := range values {
			ip, network, err := net.ParseCIDR(value)
			if err != nil {
				t.Fatal(err)
			}
			result = append(result, &net.IPNet{IP: ip, Mask: network.Mask})
		}
		return result
	}
	for _, test := range []struct {
		addresses []net.Addr
		skip      bool
	}{
		{address("127.0.0.1/8", "::1/128", "fe80::1/64"), false},
		{address("fe80::1/64", "192.168.1.2/24"), true},
		{address("fe80::1/64", "169.254.3.4/16"), true}, // 直接以線路相連的兩台電腦也有這種位址。
		{address("fe80::1/64", "fd07::1/64"), true},
		{nil, false},
	} {
		if got := skipLinkLocal(test.addresses); got != test.skip {
			t.Errorf("%v：略過 %v", test.addresses, got)
		}
	}
	const head, link, lan, tail = "v=0\r\n", "a=candidate:1 1 udp 2130706431 fe80::1 5000 typ host\r\n", "a=candidate:2 1 udp 2130706431 192.168.1.2 5000 typ host\r\n", "a=end-of-candidates\r\n"
	if got := withoutLinkLocal(head + link + lan + link + tail); got != head+lan+tail {
		t.Errorf("移除後為 %q", got)
	}
	for _, sdp := range []string{head + link + tail, head + lan + tail, head} {
		if got := withoutLinkLocal(sdp); got != sdp {
			t.Errorf("不應更動 %q：%q", sdp, got)
		}
	}
}

const stalledAddress = "127.0.0.2"

// stalledInterface 只有本機迴路的兩個位址，其中 stalledAddress 的 socket 無法送出。
type stalledInterface struct{ transport.Net }

type stalledUDP struct {
	transport.UDPConn
	*stalledWrites
}

func (stalledInterface) Interfaces() ([]*transport.Interface, error) {
	loopback := transport.NewInterface(net.Interface{Index: 1, MTU: 1500, Name: "loopback", Flags: net.FlagUp | net.FlagLoopback})
	for _, address := range []string{stalledAddress, "127.0.0.1"} {
		loopback.AddAddress(&net.IPNet{IP: net.ParseIP(address), Mask: net.CIDRMask(8, 32)})
	}
	return []*transport.Interface{loopback}, nil
}
func (n stalledInterface) ListenUDP(network string, address *net.UDPAddr) (transport.UDPConn, error) {
	stalled := address.IP.String() == stalledAddress
	if stalled { // 這個位址不一定真的存在。
		address = &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: address.Port}
	}
	conn, err := n.Net.ListenUDP(network, address)
	if err != nil || !stalled {
		return conn, err
	}
	return &stalledUDP{conn, newStalledWrites()}, nil
}
func (c *stalledUDP) SetWriteDeadline(t time.Time) error { return c.stalledWrites.SetWriteDeadline(t) }
func (c *stalledUDP) SetDeadline(t time.Time) error {
	_ = c.stalledWrites.SetWriteDeadline(t)
	return c.UDPConn.SetReadDeadline(t)
}
func (c *stalledUDP) WriteTo(b []byte, to net.Addr) (int, error) {
	return c.stalledWrites.WriteTo(b, to)
}
func (c *stalledUDP) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.UDPConn.Close()
}

// 一個端點停住時，其他路徑仍須接通，關閉也不可卡住。
func TestStalledSocketDoesNotBlockConnection(t *testing.T) {
	create := func() *webrtc.PeerConnection {
		network, err := stdnet.NewNet()
		if err != nil {
			t.Fatal(err)
		}
		settings := webrtc.SettingEngine{}
		settings.SetNet(testBoundedNet(stalledInterface{network}))
		settings.SetIncludeLoopbackCandidate(true)
		settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
		settings.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
		pc, err := newAPI(settings).NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		return pc
	}
	host, viewer := create(), create()
	opened := make(chan struct{})
	channel, err := host.CreateDataChannel(ControlChannel, nil)
	if err != nil {
		t.Fatal(err)
	}
	channel.OnOpen(func() { close(opened) })
	exchange := func(from, to *webrtc.PeerConnection, create func() (webrtc.SessionDescription, error)) error {
		description, err := create()
		if err != nil {
			return err
		}
		gathered := webrtc.GatheringCompletePromise(from)
		if err := from.SetLocalDescription(description); err != nil {
			return err
		}
		<-gathered
		if sdp := from.LocalDescription().SDP; !strings.Contains(sdp, " "+stalledAddress+" ") || !strings.Contains(sdp, " 127.0.0.1 ") {
			return errors.New("沒有同時使用兩個位址")
		}
		return to.SetRemoteDescription(*from.LocalDescription())
	}
	// 端點停住時，每一步都可能不再返回，因此各步都要有期限。
	within := func(limit time.Duration, problem string, step func() error) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- step() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(limit):
			t.Fatal(problem)
		}
	}
	within(10*time.Second, "一個端點停住，整條連線就無法建立", func() error {
		if err := exchange(host, viewer, func() (webrtc.SessionDescription, error) { return host.CreateOffer(nil) }); err != nil {
			return err
		}
		if err := exchange(viewer, host, func() (webrtc.SessionDescription, error) { return viewer.CreateAnswer(nil) }); err != nil {
			return err
		}
		<-opened
		return nil
	})
	within(5*time.Second, "關閉連線時卡住", func() error { return errors.Join(host.Close(), viewer.Close()) })
}
