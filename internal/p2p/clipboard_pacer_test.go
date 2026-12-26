package p2p

import (
	"testing"
	"time"
)

// pacedLink 以虛擬時間模擬固定頻寬與延遲的線路，並以每 2 ms 一次的節奏送出資料。
type pacedLink struct {
	pacer    clipboardPacer
	now      time.Time
	rtt      time.Duration
	rate     int // 每秒位元組
	free     time.Time
	unacked  []clipboardMark // at 為確認抵達時間
	sent     int
	maxQueue time.Duration
}

func newPacedLink(rate int, rtt time.Duration) *pacedLink {
	return &pacedLink{now: time.Unix(1000, 0), rate: rate, rtt: rtt}
}

// other 為影像等其他資料佔用的位元組。
func (l *pacedLink) occupy(size int) {
	if l.free.Before(l.now) {
		l.free = l.now
	}
	l.free = l.free.Add(time.Duration(size) * time.Second / time.Duration(l.rate))
}

func (l *pacedLink) run(duration time.Duration, each func()) {
	const size = 17 + clipboardChunk
	for end := l.now.Add(duration); l.now.Before(end); l.now = l.now.Add(2 * time.Millisecond) {
		if each != nil {
			each()
		}
		for len(l.unacked) > 0 && !l.unacked[0].at.After(l.now) {
			l.unacked = l.unacked[1:]
		}
		buffered := 0
		for _, m := range l.unacked {
			buffered += m.size
		}
		l.pacer.observe(uint64(buffered), l.now)
		for l.pacer.writable(0, size, 0, 0, 0) {
			l.occupy(size)
			l.maxQueue = max(l.maxQueue, l.free.Sub(l.now))
			l.unacked = append(l.unacked, clipboardMark{size: size, at: l.free.Add(l.rtt)})
			l.pacer.add(0, size, l.now)
			l.sent += size
		}
	}
}

func TestClipboardPacerUsesIdleNetwork(t *testing.T) {
	l := newPacedLink(12_500_000, 30*time.Millisecond) // 100 Mbps
	l.run(time.Second, nil)
	l.sent = 0
	l.run(time.Second, nil)
	if l.sent < 9_000_000 {
		t.Fatalf("每秒只送出 %d 位元組", l.sent)
	}
}

func TestClipboardPacerLimitsQueueOnSlowNetwork(t *testing.T) {
	l := newPacedLink(1_000_000, 40*time.Millisecond) // 8 Mbps
	l.run(10*time.Second, nil)
	if l.sent < 4_000_000 {
		t.Fatalf("10 秒只送出 %d 位元組", l.sent)
	}
	if l.maxQueue > 80*time.Millisecond {
		t.Fatal("排隊過長", l.maxQueue)
	}
}

func TestClipboardPacerYieldsToSustainedTraffic(t *testing.T) {
	l := newPacedLink(2_500_000, 30*time.Millisecond) // 20 Mbps
	l.run(2*time.Second, nil)
	alone := l.pacer.window
	// 單張大影格只影響一小段時間，不應使速度大幅降低。
	l.occupy(60_000)
	l.run(300*time.Millisecond, nil)
	if l.pacer.window < alone/3 {
		t.Fatal("單次突發造成過度減量", alone, l.pacer.window)
	}
	// 其他資料持續用滿線路時，降到只剩一筆。
	l.run(1200*time.Millisecond, func() { l.occupy(5_200) })
	if l.pacer.window > 3*clipboardChunk {
		t.Fatal("持續排隊仍未減量", alone, l.pacer.window)
	}
}

func TestClipboardPacerRecoversAfterRouteChange(t *testing.T) {
	l := newPacedLink(12_500_000, 10*time.Millisecond)
	l.run(2*time.Second, nil)
	l.rtt = 150 * time.Millisecond
	l.run(8*time.Second, nil)
	l.sent = 0
	l.run(2*time.Second, nil)
	if l.sent < 2_000_000 {
		t.Fatalf("延遲增加後兩秒只送出 %d 位元組", l.sent)
	}
}

func TestClipboardPacerIgnoresUnreliableTimings(t *testing.T) {
	var c clipboardPacer
	now := time.Unix(1000, 0)
	c.observe(0, now)
	c.add(0, clipboardChunk, now)
	// 傳送端暫停後才看到確認，實際時間未知。
	c.observe(0, now.Add(time.Second))
	if c.base != 0 || c.inFlight[0] != 0 || len(c.marks) != 0 {
		t.Fatal("採用了不準確的時間", c.base, c.inFlight, len(c.marks))
	}
	now = now.Add(time.Second)
	c.add(0, 100, now) // 小訊息
	c.add(1, clipboardChunk, now)
	c.observe(0, now.Add(time.Millisecond))
	if c.base != 0 || c.window != MaxClipboardMessage {
		t.Fatal("小訊息或優先回覆影響基準", c.base, c.window)
	}
}

func TestClipboardPacerKeepsPriorityAndYieldsToBacklog(t *testing.T) {
	c := clipboardPacer{window: clipboardMaxWindow}
	now := time.Unix(1000, 0)
	for range 31 {
		c.add(0, clipboardChunk, now)
	}
	if !c.writable(1, MaxClipboardMessage, controlHighWater+1, maxScreenBuffer, 0) {
		t.Fatal("普通資料阻塞了確認與檔案回覆")
	}
	if !c.writable(0, clipboardChunk, 1, 1, 0) || c.writable(0, clipboardChunk+1, 1, 1, 0) {
		t.Fatal("在途上限錯誤")
	}
	if c.writable(0, 100, controlHighWater+1, 0, time.Second) || c.writable(0, 100, 0, 256*1024, time.Second) {
		t.Fatal("控制或影像積壓時仍持續送出")
	}
	c = clipboardPacer{window: clipboardMaxWindow}
	if c.writable(0, 100, controlHighWater+1, 0, 0) || !c.writable(0, 100, controlHighWater+1, 0, time.Second) {
		t.Fatal("積壓時應限速但不可停住")
	}
}
