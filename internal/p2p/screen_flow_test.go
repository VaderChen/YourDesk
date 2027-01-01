package p2p

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/logging"
	"github.com/pion/transport/v4/vnet"
	"github.com/pion/webrtc/v4"
)

func TestScreenQueueDelayTracksOldestUnacknowledged(t *testing.T) {
	var q screenQueue
	start := time.Unix(100, 0)
	at := func(ms int) time.Time { return start.Add(time.Duration(ms) * time.Millisecond) }
	if q.delay(0, start) != 0 {
		t.Fatal("空佇列有延遲")
	}
	q.add(100, 100, at(0))
	q.add(100, 200, at(10))
	q.add(100, 300, at(20))
	if d := q.delay(300, at(50)); d != 50*time.Millisecond {
		t.Fatal("全部未確認時須以第一片計算", d)
	}
	// 第二片只確認一半，仍以第二片計算。
	if d := q.delay(150, at(50)); d != 40*time.Millisecond {
		t.Fatal("部分確認計算錯誤", d)
	}
	if q.delay(0, at(50)) != 0 || len(q.marks) != 0 {
		t.Fatal("全部確認後仍有延遲或保留紀錄")
	}
	// 從未查詢延遲的呼叫端也不可無限累積紀錄。
	for i := range 10000 {
		q.add(100, 500, at(100+i))
	}
	if len(q.marks) > 5 || cap(q.marks) > 64 {
		t.Fatal("紀錄隨傳送量成長", len(q.marks), cap(q.marks))
	}
}

// screenFlowPeers 以正式通道設定連接兩端；drop 返回 true 時遺失該 UDP 封包。
func screenFlowPeers(t *testing.T, drop func(size int, fromHost bool) bool, receive func(Frame)) (*Peer, *webrtc.DataChannel) {
	t.Helper()
	var assembler frameAssembler
	return delayedPeers(t, 0, drop, func(label string, data []byte) {
		if f, ok := assembler.add(data); ok {
			receive(f)
		}
	})
}

// delayedPeers 另加上單向延遲，並把收到的資料連同通道名稱交給 receive。
func delayedPeers(t *testing.T, delay time.Duration, drop func(size int, fromHost bool) bool, receive func(label string, data []byte)) (*Peer, *webrtc.DataChannel) {
	t.Helper()
	return limitedPeers(t, delay, 0, drop, receive)
}

// limitedPeers 的 rate 是往檢視端的每秒位元數，零表示不限制；來不及送出的資料在路由器排隊。
func limitedPeers(t *testing.T, delay time.Duration, rate int, drop func(size int, fromHost bool) bool, receive func(label string, data []byte)) (*Peer, *webrtc.DataChannel) {
	t.Helper()
	return channelPeers(t, delay, rate, drop, func(dc *webrtc.DataChannel) {
		dc.OnMessage(func(m webrtc.DataChannelMessage) { receive(dc.Label(), m.Data) })
	})
}

// channelPeers 把檢視端收到的每個通道交給 accept。
func channelPeers(t *testing.T, delay time.Duration, rate int, drop func(size int, fromHost bool) bool, accept func(*webrtc.DataChannel)) (*Peer, *webrtc.DataChannel) {
	t.Helper()
	return wrappedPeers(t, delay, rate, func(n vnet.NIC) vnet.NIC { return n }, drop, accept)
}

// wrappedPeers 的 wrap 可替換兩端的網路介面，例如途中改變延遲。
func wrappedPeers(t *testing.T, delay time.Duration, rate int, wrap func(vnet.NIC) vnet.NIC, drop func(size int, fromHost bool) bool, accept func(*webrtc.DataChannel)) (*Peer, *webrtc.DataChannel) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	router, err := vnet.NewRouter(&vnet.RouterConfig{CIDR: "10.0.0.0/24", MinDelay: delay, LoggerFactory: logging.NewDefaultLoggerFactory()})
	check(err)
	const hostIP = "10.0.0.1"
	paths := newPathFailover()
	connect := func(ip string) *webrtc.PeerConnection {
		n, err := vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{ip}})
		check(err)
		var nic vnet.NIC = n
		if rate > 0 && ip != hostIP {
			queue, err := vnet.NewQueue(n, vnet.NewTBFQueue(rate, 3000, 40_000))
			check(err)
			t.Cleanup(func() { _ = queue.Close() })
			nic = queue
		}
		check(router.AddNet(wrap(nic)))
		var settings webrtc.SettingEngine
		tuneSCTP(&settings)
		settings.SetNet(n)
		if ip == hostIP {
			check(paths.apply(&settings, true))
			settings.SetNet(&probeLimitNet{Net: n, paths: paths})
		}
		pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(settings)).NewPeerConnection(webrtc.Configuration{})
		check(err)
		t.Cleanup(func() { _ = pc.Close() })
		return pc
	}
	host, viewer := connect(hostIP), connect("10.0.0.2")
	router.AddChunkFilter(func(c vnet.Chunk) bool {
		return !drop(len(c.UserData()), c.SourceAddr().String()[:len(hostIP)+1] == hostIP+":")
	})
	check(router.Start())
	t.Cleanup(func() { _ = router.Stop() })
	p := &Peer{pc: host, done: make(chan struct{}), paths: paths}
	t.Cleanup(p.markClosed) // 結束時可能仍在比較路徑。
	p.watchPath(host)
	dc, err := host.CreateDataChannel(ScreenChannel, screenChannelOptions())
	check(err)
	p.screen = dc
	viewer.OnDataChannel(accept)
	open := make(chan struct{})
	dc.OnOpen(func() { close(open) })
	exchange := func(from, to *webrtc.PeerConnection, create func() (webrtc.SessionDescription, error)) {
		description, err := create()
		check(err)
		gathered := webrtc.GatheringCompletePromise(from)
		check(from.SetLocalDescription(description))
		<-gathered
		check(to.SetRemoteDescription(*from.LocalDescription()))
	}
	exchange(host, viewer, func() (webrtc.SessionDescription, error) { return host.CreateOffer(nil) })
	exchange(viewer, host, func() (webrtc.SessionDescription, error) { return viewer.CreateAnswer(nil) })
	select {
	case <-open:
	case <-time.After(20 * time.Second):
		t.Fatal("通道未開啟")
	}
	return p, dc
}

func TestScreenFramesSurvivePacketLossInOrder(t *testing.T) {
	var sending atomic.Bool
	var packets, lost atomic.Int64
	received := make(chan Frame, 256)
	p, dc := screenFlowPeers(t, func(size int, fromHost bool) bool {
		// 每 40 個資料封包遺失 1 個，約 2.5%。
		if !sending.Load() || !fromHost || size < 500 || packets.Add(1)%40 != 0 {
			return false
		}
		lost.Add(1)
		return true
	}, func(f Frame) { received <- f })
	if !dc.Ordered() || dc.MaxPacketLifeTime() == nil || dc.MaxRetransmits() != nil {
		t.Fatal("影像通道須有序並以時間限制重傳")
	}
	sending.Store(true)
	const frames = 80
	payload := func(i int) []byte { return bytes.Repeat([]byte{byte(i)}, 20_000) }
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	for i := 1; i <= frames; i++ {
		if err := p.SendFrameLimited(ctx, Frame{Sequence: uint64(i), Width: 64, Height: 64, JPEG: payload(i)}, func() int { return 20_000_000 }); err != nil {
			t.Fatal(i, err)
		}
	}
	for i := 1; i <= frames; i++ {
		select {
		case f := <-received:
			if f.Sequence != uint64(i) || !bytes.Equal(f.JPEG, payload(i)) {
				t.Fatalf("第 %d 張遺失或損毀，收到 %d", i, f.Sequence)
			}
		case <-ctx.Done():
			t.Fatalf("第 %d 張未送達，已遺失 %d 個封包", i, lost.Load())
		}
	}
	if lost.Load() < 10 {
		t.Fatal("測試未實際遺失封包", lost.Load())
	}
}

func TestStalledScreenChannelStopsQueueingAndReportsDrop(t *testing.T) {
	var blocked atomic.Bool
	p, dc := screenFlowPeers(t, func(int, bool) bool { return blocked.Load() }, func(Frame) {})
	blocked.Store(true)
	frame := Frame{Sequence: 1, Width: 64, Height: 64, JPEG: make([]byte, 4<<20)}
	start := time.Now()
	err := p.SendFrameLimited(t.Context(), frame, func() int { return 12_000_000 })
	elapsed := time.Since(start)
	if !errors.Is(err, ErrFrameDropped) {
		t.Fatal("停滯的通道未放棄影格", err)
	}
	if elapsed < screenStallLimit || elapsed > screenStallLimit+5*time.Second {
		t.Fatal("放棄時間不合理", elapsed)
	}
	// 12 Mbps 在 250 ms 內約 375 KB；舊行為會排滿 2 MiB。
	if queued := dc.BufferedAmount(); queued == 0 || queued > 768<<10 {
		t.Fatal("停滯期間仍持續累積資料", queued)
	}
	if !time.Now().Before(p.screenPacer.resume) {
		t.Fatal("提早送出後停滯，卻沒有恢復平時的速度")
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	start = time.Now()
	if err := p.SendFrameLimited(ctx, frame, func() int { return 12_000_000 }); !errors.Is(err, context.Canceled) || time.Since(start) > time.Second {
		t.Fatal("等待佇列時無法取消", err, time.Since(start))
	}
}

// 調高上限時，正在傳送的影格不可繼續以舊上限慢慢送完。
func TestSendFrameFollowsLimitChanges(t *testing.T) {
	received := make(chan Frame, 1)
	p, _ := screenFlowPeers(t, func(int, bool) bool { return false }, func(f Frame) { received <- f })
	var limit atomic.Int64
	limit.Store(1_000_000) // 1 MB 需要 8 秒。
	time.AfterFunc(300*time.Millisecond, func() { limit.Store(100_000_000) })
	start := time.Now()
	if err := p.SendFrameLimited(t.Context(), Frame{Sequence: 1, Width: 64, Height: 64, JPEG: make([]byte, 1<<20)}, func() int { return int(limit.Load()) }); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 300*time.Millisecond || elapsed > 4*time.Second {
		t.Fatal("沒有採用新的上限", elapsed)
	}
	select {
	case <-received:
	case <-time.After(5 * time.Second):
		t.Fatal("影格未送達")
	}
	if err := p.SendFrameLimited(t.Context(), Frame{Sequence: 2, Width: 64, Height: 64, JPEG: []byte{1}}, func() int { return 0 }); err == nil {
		t.Fatal("接受了無效的上限")
	}
}

// 通道開啟前就結束的連線，不可讓被控端一直等待。
func TestWaitScreenEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &Peer{done: make(chan struct{})}
		time.AfterFunc(time.Second, p.markClosed)
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		if err := p.WaitScreen(ctx); !errors.Is(err, io.EOF) || time.Since(start) != time.Second {
			t.Fatal("連線結束後仍在等待", err, time.Since(start))
		}
		cancelled, stop := context.WithCancel(t.Context())
		stop()
		if err := (&Peer{done: make(chan struct{})}).WaitScreen(cancelled); !errors.Is(err, context.Canceled) {
			t.Fatal("取消後仍在等待", err)
		}
	})
}
