package p2p

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/logging"
	"github.com/pion/stun/v4"
	"github.com/pion/transport/v4"
	"github.com/pion/transport/v4/vnet"
	"github.com/pion/webrtc/v4"
)

func TestPathFailoverWaitsForSilence(t *testing.T) {
	now := time.Unix(1000, 0)
	paths := &pathFailover{now: func() time.Time { return now }}
	wired, wireless := pathKey{local: "10.0.0.1", localPort: 1}, pathKey{local: "10.0.0.2", localPort: 2}
	if paths.request(wireless) {
		t.Fatal("尚未連上就改道")
	}
	paths.use(wired)
	// 兩條路徑都正常時，不論誰先到都不改道。
	for range 30 {
		now = now.Add(2 * time.Second)
		if paths.request(wired) || paths.request(wireless) {
			t.Fatal("使用中的路徑正常卻改道")
		}
	}
	// 連續遺失兩次檢查仍不改道。
	now = now.Add(6 * time.Second)
	if paths.request(wireless) {
		t.Fatal("零星丟包造成改道")
	}
	now = now.Add(2 * time.Second)
	if !paths.request(wireless) {
		t.Fatal("路徑中斷後沒有改道")
	}
	if paths.request(wireless) || paths.request(wired) {
		t.Fatal("改道後立刻又切換")
	}
}

type recordingUDP struct {
	transport.UDPConn
	sent  int
	reply []byte
	from  net.Addr
}

func (c *recordingUDP) LocalAddr() net.Addr                       { return &net.UDPAddr{Port: 1} }
func (c *recordingUDP) WriteTo(b []byte, _ net.Addr) (int, error) { c.sent++; return len(b), nil }
func (c *recordingUDP) ReadFrom(b []byte) (int, net.Addr, error) {
	return copy(b, c.reply), c.from, nil
}

func TestBackupPathProbesAreSparse(t *testing.T) {
	now := time.Unix(1000, 0)
	paths := &pathFailover{now: func() time.Time { return now }}
	inner := &recordingUDP{}
	conn := newProbeLimitUDP(newPortSwitcher(inner, nil), paths)
	request, err := stun.Build(stun.TransactionID, stun.BindingRequest, stun.NewUsername("a:b")) // 送往對端的都有使用者名稱。
	if err != nil {
		t.Fatal(err)
	}
	selected, backup, silent := &net.UDPAddr{IP: net.IP{10, 0, 0, 2}, Port: 2}, &net.UDPAddr{IP: net.IP{10, 0, 0, 3}, Port: 3}, &net.UDPAddr{IP: net.IP{10, 0, 0, 4}, Port: 4}
	sends := func(b []byte, to net.Addr) bool {
		t.Helper()
		before := inner.sent
		if n, err := conn.WriteTo(b, to); n != len(b) || err != nil {
			t.Fatal(n, err)
		}
		return inner.sent > before
	}
	for _, to := range []net.Addr{selected, backup, silent} {
		if !sends(request.Raw, to) || !sends(request.Raw, to) {
			t.Fatal("建立連線期間的檢查被略過")
		}
	}
	response, err := stun.Build(stun.TransactionID, stun.BindingSuccess)
	if err != nil {
		t.Fatal(err)
	}
	// 收送兩邊的 IPv4 位址長度不同，仍須視為同一對端。
	receive := func(b []byte, last byte) {
		t.Helper()
		inner.reply, inner.from = b, &net.UDPAddr{IP: net.IPv4(10, 0, 0, last), Port: int(last)}
		if _, _, err := conn.ReadFrom(make([]byte, 1500)); err != nil {
			t.Fatal(err)
		}
	}
	receive(response.Raw, 2)
	receive(response.Raw, 3)
	// 對外的連接埠與本機 socket 不同。
	path := pathKey{local: "203.0.113.1", localPort: 5000, socket: localSocket{port: 1}, remote: "10.0.0.2", remotePort: 2}
	paths.use(path)
	// 檢視端沒有表明支援改道時，連上後只檢查使用中的路徑，中斷時也一樣。
	for range 30 {
		now = now.Add(2 * time.Second)
		if !sends(request.Raw, selected) || now.Sub(paths.established) >= pathProbeGrace && sends(request.Raw, backup) {
			t.Fatal("對端不支援改道，仍檢查備用路徑")
		}
	}
	paths.allowSwitch()
	paths.established = time.Time{} // 以下重新計算連上後的時間。
	paths.use(path)
	counts := map[net.Addr]int{}
	for range 60 { // 2 分鐘，每 2 秒一次。
		now = now.Add(2 * time.Second)
		paths.request(path)
		for _, to := range []net.Addr{selected, selected, backup, silent} {
			if sends(request.Raw, to) {
				counts[to]++
			}
		}
	}
	if counts[selected] != 60 || counts[backup] != 6 || counts[silent] != 2 {
		t.Fatalf("檢查次數：使用中 %d、備用 %d、沒有回應 %d", counts[selected], counts[backup], counts[silent])
	}
	if !sends([]byte{23, 1, 2}, silent) {
		t.Fatal("誤擋一般資料")
	}
	// 另一個本機 socket 送往相同對端仍是備用路徑。
	other := newProbeLimitUDP(newPortSwitcher(inner, nil), paths)
	other.socket.port = 7
	other.targets[probeKey(selected.AddrPort())] = probeTarget{answered: true, sent: now}
	before := inner.sent
	now = now.Add(2 * time.Second)
	paths.request(path)
	if _, _ = other.WriteTo(request.Raw, selected); inner.sent != before {
		t.Fatal("備用路徑被當成使用中")
	}
	// 使用中的路徑沒有回應時，立即檢查可用的備用路徑。
	now = now.Add(6 * time.Second)
	if !sends(request.Raw, backup) || !sends(request.Raw, backup) || sends(request.Raw, silent) {
		t.Fatal("路徑可能中斷時沒有檢查備用路徑")
	}
	// 無法辨識對端位址時不限制，避免誤擋使用中的路徑。
	paths.use(pathKey{remote: "host.local", remotePort: 9})
	if !sends(request.Raw, silent) {
		t.Fatal("無法辨識使用中的路徑仍略過檢查")
	}
}

// twoPathPeers 的兩端各有兩個位址；cut 指定的位址不再收送任何封包，"*" 代表全部。
func twoPathPeers(t *testing.T, cut *atomic.Pointer[string]) (host, viewer *Peer, paths *pathFailover) {
	t.Helper()
	return filteredPathPeers(t, func(from, to string, _ []byte) bool {
		ip := cut.Load()
		return ip != nil && (*ip == "*" || from == *ip || to == *ip)
	})
}

// filteredPathPeers 的兩端各有兩個位址；drop 決定由 from 送往 to 的封包是否遺失。
func filteredPathPeers(t *testing.T, drop func(from, to string, packet []byte) bool) (host, viewer *Peer, paths *pathFailover) {
	t.Helper()
	return portPathPeers(t, []string{"10.0.0.1", "10.0.0.11"}, []string{"10.0.0.2", "10.0.0.12"}, func(from, to string, packet []byte) bool {
		from, _, _ = strings.Cut(from, ":")
		to, _, _ = strings.Cut(to, ":")
		return drop(from, to, packet)
	})
}

// portPathPeers 可指定兩端的位址；drop 的 from 與 to 包括連接埠。
func portPathPeers(t *testing.T, hostIPs, viewerIPs []string, drop func(from, to string, packet []byte) bool) (host, viewer *Peer, paths *pathFailover) {
	t.Helper()
	return delayedPathPeers(t, 10*time.Millisecond, hostIPs, viewerIPs, drop)
}

// delayedPathPeers 另可指定單程的時間。
func delayedPathPeers(t *testing.T, delay time.Duration, hostIPs, viewerIPs []string, drop func(from, to string, packet []byte) bool) (host, viewer *Peer, paths *pathFailover) {
	t.Helper()
	return pathNetwork{delay: delay, cidr: "10.0.0.0/24", hostIPs: hostIPs, viewerIPs: viewerIPs, drop: drop}.connect(t)
}

// pathNetwork 描述兩端之間的網路；server 不為空白時另有位址查詢服務，nats 是兩端各自的路由器，可以為 nil。
type pathNetwork struct {
	delay              time.Duration
	cidr               string
	hostIPs, viewerIPs []string
	drop               func(from, to string, packet []byte) bool
	server             string
	nats               [2]*natNet
	plain              bool // 檢視端不會自行改道，只由函式庫處理被控端的要求。
	unaware            bool // 被控端不知道資料是否停滯，只以檢查判斷路徑。
}

func (network pathNetwork) connect(t *testing.T) (host, viewer *Peer, paths *pathFailover) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	router, err := vnet.NewRouter(&vnet.RouterConfig{CIDR: network.cidr, MinDelay: network.delay, LoggerFactory: logging.NewDefaultLoggerFactory()})
	check(err)
	peer := func(isHost bool, ips ...string) (*Peer, *pathFailover) {
		n, err := vnet.NewNet(&vnet.NetConfig{StaticIPs: ips})
		check(err)
		check(router.AddNet(n))
		settings, paths := baseSettings(), newPathFailover()
		follows := isHost || !network.plain
		if check(paths.apply(&settings, isHost)); !follows {
			settings.SetICEBindingRequestHandler(nil)
		}
		side, configuration := transport.Net(n), webrtc.Configuration{}
		if network.server != "" {
			configuration.ICEServers = []webrtc.ICEServer{{URLs: []string{"stun:" + network.server}}}
		}
		if nat := network.nats[map[bool]int{true: 0, false: 1}[isHost]]; nat != nil {
			nat.Net = n
			side = nat
		}
		if isHost {
			side = &probeLimitNet{Net: side, paths: paths}
		} else {
			side = &publicAddressNet{Net: side, state: paths.public}
		}
		settings.SetNet(side)
		pc, err := newAPI(settings).NewPeerConnection(configuration)
		check(err)
		p := &Peer{pc: pc, done: make(chan struct{})}
		p.paths = paths
		if follows {
			p.watchPath(pc)
		}
		if isHost && network.unaware {
			p.stall.notify = nil
		}
		p.bindConnectionStates(pc)
		t.Cleanup(func() { _ = p.Close() })
		return p, paths
	}
	host, paths = peer(true, network.hostIPs...)
	viewer, _ = peer(false, network.viewerIPs...)
	if network.server != "" {
		serveAddresses(t, router, network.server)
	}
	router.AddChunkFilter(func(c vnet.Chunk) bool {
		return network.drop == nil || !network.drop(c.SourceAddr().String(), c.DestinationAddr().String(), c.UserData())
	})
	check(router.Start())
	t.Cleanup(func() { _ = router.Stop() })
	control, err := host.pc.CreateDataChannel(ControlChannel, &webrtc.DataChannelInit{Ordered: boolPtr(true)})
	check(err)
	host.control = control
	open := make(chan struct{})
	control.OnOpen(func() { close(open) })
	control.OnMessage(func(m webrtc.DataChannelMessage) {
		var c Control
		if decodeControl(m.Data, &c) == nil {
			host.handleCommand(c)
		}
	})
	host.audio, err = host.pc.CreateDataChannel(AudioChannel, audioChannelOptions())
	check(err)
	viewer.pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() == AudioChannel {
			viewer.mu.Lock()
			viewer.audio = dc
			viewer.mu.Unlock()
			return
		}
		viewer.mu.Lock()
		viewer.control = dc
		viewer.mu.Unlock()
		dc.OnOpen(func() { viewer.announceCommands() })
		dc.OnMessage(func(m webrtc.DataChannelMessage) {
			var c Control
			if len(m.Data) == 1 {
				_ = dc.Send(m.Data)
			} else if decodeControl(m.Data, &c) == nil {
				viewer.handleCommand(c)
			}
		})
	})
	paths.allowSwitch() // 正式連線由 answer 得知。
	exchange := func(from, to *webrtc.PeerConnection, create func() (webrtc.SessionDescription, error)) {
		t.Helper()
		description, err := create()
		check(err)
		gathered := webrtc.GatheringCompletePromise(from)
		check(from.SetLocalDescription(description))
		<-gathered
		check(to.SetRemoteDescription(*from.LocalDescription()))
	}
	exchange(host.pc, viewer.pc, func() (webrtc.SessionDescription, error) { return host.pc.CreateOffer(nil) })
	exchange(viewer.pc, host.pc, func() (webrtc.SessionDescription, error) { return viewer.pc.CreateAnswer(nil) })
	select {
	case <-open:
	case <-time.After(20 * time.Second):
		t.Fatal("通道未開啟")
	}
	return host, viewer, paths
}

// 使用中的網路中斷後，工作階段改走另一條路徑並繼續，不必重新連線。
func TestSessionMovesToWorkingPath(t *testing.T) {
	for _, lost := range []string{"host", "viewer"} {
		t.Run(lost, func(t *testing.T) {
			var cut atomic.Pointer[string]
			host, viewer, paths := twoPathPeers(t, &cut)
			t.Parallel() // 虛擬網路共用全域計數器，須先依序建立。
			echoed := make(chan struct{}, 64)
			host.control.OnMessage(func(m webrtc.DataChannelMessage) {
				var c Control
				if len(m.Data) == 1 {
					echoed <- struct{}{}
				} else if decodeControl(m.Data, &c) == nil {
					host.handleCommand(c)
				}
			})
			trip := func(limit time.Duration) time.Duration {
				t.Helper()
				start := time.Now()
				if err := host.control.Send([]byte{1}); err != nil {
					t.Fatal(err)
				}
				select {
				case <-echoed:
				case <-host.Done():
					t.Fatal("被控端結束了工作階段")
				case <-viewer.Done():
					t.Fatal("檢視端結束了工作階段")
				case <-time.After(limit):
					t.Fatalf("%v 內沒有恢復", limit)
				}
				return time.Since(start)
			}
			trip(5 * time.Second)
			time.Sleep(3 * time.Second)
			paths.mu.Lock()
			before := paths.selected
			paths.mu.Unlock()
			victim := before.local
			if lost == "viewer" {
				victim = before.remote
			}
			cut.Store(&victim)
			t.Logf("恢復時間 %v", trip(20*time.Second).Round(10*time.Millisecond))
			paths.mu.Lock()
			after := paths.selected
			paths.mu.Unlock()
			if after == before || after.local == victim || after.remote == victim {
				t.Fatalf("沒有改道：%v → %v", before, after)
			}
			trip(2 * time.Second)
		})
	}
}

// 網路恢復後，傳輸層最遲在重送間隔上限內繼續；沒有上限時此情境要再等約 11 秒。
func TestDataResumesSoonAfterOutage(t *testing.T) {
	var cut atomic.Bool
	received := make(chan struct{}, 4096)
	p, _ := delayedPeers(t, 20*time.Millisecond, func(int, bool) bool { return cut.Load() }, func(string, []byte) { received <- struct{}{} })
	control, err := p.pc.CreateDataChannel(ControlChannel, &webrtc.DataChannelInit{Ordered: boolPtr(true)})
	if err != nil {
		t.Fatal(err)
	}
	open := make(chan struct{})
	control.OnOpen(func() { close(open) })
	select {
	case <-open:
	case <-time.After(10 * time.Second):
		t.Fatal("控制通道未開啟")
	}
	t.Parallel()            // 虛擬網路共用全域計數器，須先依序建立。
	time.Sleep(time.Second) // 先有往返量測，才是一般使用中的情況。
	cut.Store(true)
	for start := time.Now(); time.Since(start) < 20*time.Second; time.Sleep(500 * time.Millisecond) {
		if err := control.Send(make([]byte, 100)); err != nil {
			t.Fatal(err)
		}
	}
	for len(received) > 0 {
		<-received
	}
	cut.Store(false)
	restored := time.Now()
	select {
	case <-received:
	case <-time.After(retransmitTimeoutLimit + time.Second):
		t.Fatal("網路恢復後資料沒有及時繼續")
	}
	t.Logf("網路恢復後 %v 繼續", time.Since(restored).Round(10*time.Millisecond))
}

// 改道期間送出的指令只執行一次，恢復後得到回覆；不耐等的指令仍在固定時間內回報中斷。
func TestCommandWaitsThroughPathSwitch(t *testing.T) {
	var cut atomic.Pointer[string]
	host, viewer, paths := twoPathPeers(t, &cut)
	t.Parallel() // 虛擬網路共用全域計數器，須先依序建立。
	host.control.OnMessage(func(m webrtc.DataChannelMessage) {
		var c Control
		if decodeControl(m.Data, &c) == nil {
			host.handleCommand(c)
		}
	})
	var ran atomic.Int32
	if err := host.RegisterCommand("test.count", func(context.Context) (any, error) { return ran.Add(1), nil }); err != nil {
		t.Fatal(err)
	}
	if err := host.RegisterCommand("test.other", func(context.Context) (any, error) { return true, nil }); err != nil {
		t.Fatal(err)
	}
	clipboardEventually(t, func() bool { return viewer.SupportsCommand("test.count") && viewer.SupportsCommand("test.other") })
	time.Sleep(3 * time.Second)
	paths.mu.Lock()
	victim := paths.selected.local
	paths.mu.Unlock()
	// 改道通常不到 3 秒；先全部中斷，讓停頓超過一般指令的期限。
	all := "*"
	cut.Store(&all)
	time.AfterFunc(commandTimeout+2*time.Second, func() { cut.Store(&victim) })
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	impatient := make(chan error, 1)
	start := time.Now()
	go func() { _, err := viewer.CallCommand(ctx, "test.other"); impatient <- err }()
	out, err := viewer.CallCommandPatient(ctx, "test.count", nil)
	if err != nil || string(out.Result) != "1" || ran.Load() != 1 {
		t.Fatalf("回覆 %s，執行 %d 次：%v", out.Result, ran.Load(), err)
	}
	if elapsed := time.Since(start); elapsed < commandTimeout {
		t.Fatalf("沒有經過中斷：%v", elapsed)
	}
	if err := <-impatient; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("一般指令：%v", err)
	}
}
