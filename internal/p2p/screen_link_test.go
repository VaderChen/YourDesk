package p2p

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// simulatedLink 以虛擬時間模擬先進先出的線路，每次前進 0.5 毫秒。
type simulatedLink struct {
	link             screenLink
	now              time.Time
	rate             float64 // 每秒位元組
	rtt              time.Duration
	sent, queue, out float64
	history          []float64 // 每一步結束時已離開佇列的位元組。
	longest          time.Duration
	waited           time.Duration // 影格產生後，最後一片最久等了多久才送出。
}

const linkStep = 500 * time.Microsecond

func newSimulatedLink(mbps float64, rtt time.Duration) *simulatedLink {
	return &simulatedLink{now: time.Unix(1000, 0), rate: mbps * 1e6 / 8, rtt: rtt}
}

func (s *simulatedLink) buffered() uint64 {
	confirmed := 0.0
	if i := len(s.history) - 1 - int(s.rtt/linkStep); i >= 0 {
		confirmed = s.history[i]
	}
	return uint64(max(0, s.sent-confirmed+0.5))
}

// run 每 interval 產生一張 size 位元組的影格並傳回送達量；傳送端來不及時略過新的影格。
func (s *simulatedLink) run(duration, interval, lowest time.Duration, size int) (delivered float64) {
	begin, next, pending := s.out, s.now, 0
	for end := s.now.Add(duration); s.now.Before(end); s.now = s.now.Add(linkStep) {
		if pending == 0 && !s.now.Before(next) {
			pending, next = size, s.now.Add(interval)
		}
		for pending > 0 && s.queue < s.rate*screenQueueDelay.Seconds() { // 排隊上限與 screenWritable 相同。
			if ok, _ := s.link.allows(s.buffered(), 0, 1<<30, lowest, s.now); !ok {
				break
			}
			piece := min(pending, screenBurstPiece)
			pending -= piece
			s.sent += float64(piece)
			s.queue += float64(piece)
			s.link.add(piece, s.buffered(), 0, 1<<30, s.now)
			if pending == 0 {
				s.waited = max(s.waited, s.now.Sub(next.Add(-interval)))
			}
		}
		s.longest = max(s.longest, time.Duration(s.queue/s.rate*float64(time.Second)))
		served := min(s.queue, s.rate*linkStep.Seconds())
		s.queue -= served
		s.out += served
		s.history = append(s.history, s.out)
	}
	return s.out - begin
}

const frameInterval = time.Second / 30

func TestScreenLinkKeepsSlowNetworkFullWithoutQueuing(t *testing.T) {
	for _, c := range []struct {
		mbps   float64
		rtt    time.Duration
		lowest time.Duration // 連線期間曾有的最短往返時間；換過網路後可能遠低於目前。
	}{
		{3, 40 * time.Millisecond, 40 * time.Millisecond},
		{6, 40 * time.Millisecond, 40 * time.Millisecond},
		{10, 10 * time.Millisecond, 10 * time.Millisecond},
		{10, 90 * time.Millisecond, 5 * time.Millisecond},
		{10, 90 * time.Millisecond, 0},
		{50, 20 * time.Millisecond, 20 * time.Millisecond},
	} {
		s := newSimulatedLink(c.mbps, c.rtt)
		size := int(s.rate / 15) // 需要的流量是線路的兩倍。
		s.run(5*time.Second, frameInterval, c.lowest, size)
		s.longest = 0
		used := s.run(time.Minute, frameInterval, c.lowest, size) / (s.rate * 60)
		// 一片影像送完的時間無法再縮短，其餘排隊最多 30 毫秒。
		limit := time.Duration(screenBurstPiece/s.rate*float64(time.Second)) + 30*time.Millisecond
		if used < 0.8 || s.longest > limit {
			t.Errorf("%v Mbps、往返 %v（最短 %v）：使用 %.0f%%，最長排隊 %v，上限 %v", c.mbps, c.rtt, c.lowest, used*100, s.longest, limit)
		}
	}
}

func TestScreenLinkFollowsBandwidth(t *testing.T) {
	s := newSimulatedLink(40, 40*time.Millisecond)
	const size = 160_000 // 38 Mbps
	s.run(5*time.Second, frameInterval, s.rtt, size)
	s.rate /= 8
	s.run(3*time.Second, frameInterval, s.rtt, size)
	s.longest = 0
	s.run(5*time.Second, frameInterval, s.rtt, size)
	if limit := 100 * time.Millisecond; s.longest > limit {
		t.Errorf("頻寬降低後仍排隊 %v", s.longest)
	}
	s.rate *= 8
	s.run(3*time.Second, frameInterval, s.rtt, size)
	if used := s.run(5*time.Second, frameInterval, s.rtt, size) / (s.rate * 5); used < 0.75 {
		t.Errorf("頻寬恢復後只使用 %.0f%%", used*100)
	}
}

// 短暫變慢之後線路已經很快：不得一直停在每個往返只送一片，使每張畫面多等一至兩個往返。
func TestScreenLinkReleasesFastNetwork(t *testing.T) {
	for _, rtt := range []time.Duration{10 * time.Millisecond, 40 * time.Millisecond, 100 * time.Millisecond} {
		for _, size := range []int{45_000, 60_000, 100_000} {
			s := newSimulatedLink(3, rtt)
			s.run(3*time.Second, time.Second/15, rtt, size)
			if s.link.limited.IsZero() {
				t.Fatal("測試沒有用滿線路")
			}
			s.rate = 100e6 / 8 // 送完一片的時間比 screenLinkMargin 長，只送一片時量到的速度不會自行增加。
			s.run(3*time.Second, time.Second/15, rtt, size)
			slow := 0
			for range 75 {
				s.waited = 0
				if s.run(time.Second/15, time.Second/15, rtt, size); s.waited > 5*time.Millisecond {
					slow++
				}
			}
			if slow > 4 { // 每 2 秒排空一次佇列時，可以有一張稍慢。
				t.Errorf("往返 %v、每張 %d 位元組：線路恢復 3 秒後，75 張影格仍有 %d 張要等候才能送出", rtt, size, slow)
			}
		}
	}
}

// 線路快的時候送過一張大影格，留下很高的速度；線路變慢後必須忘記它，否則推算的上限過高，限制完全不生效。
func TestScreenLinkForgetsFastRate(t *testing.T) {
	for _, first := range []int{60_000, 600_000, 2_000_000} {
		s := newSimulatedLink(100, 40*time.Millisecond)
		s.run(200*time.Millisecond, 200*time.Millisecond, s.rtt, first)
		s.run(5*time.Second, time.Second/15, s.rtt, 60_000)
		s.rate = 6e6 / 8
		s.run(3*time.Second, time.Second/15, s.rtt, 60_000)
		s.longest = 0
		s.run(10*time.Second, time.Second/15, s.rtt, 60_000)
		if limit := 100 * time.Millisecond; s.longest > limit {
			t.Errorf("第一張 %d 位元組：線路變慢 3 秒後仍排隊 %v", first, s.longest)
		}
	}
}

// 線路一直很快時，定期排空佇列也會短暫受限，不得因此愈放愈多，使線路變慢時一次送出過多。
func TestScreenLinkBoundsProbing(t *testing.T) {
	const size = 45_000
	s := newSimulatedLink(3, 10*time.Millisecond)
	s.run(3*time.Second, time.Second/15, s.rtt, size)
	s.rate = 100e6 / 8
	s.run(5*time.Minute, time.Second/15, s.rtt, size)
	if s.link.extra > 2*size {
		t.Errorf("每張影格只有 %d KB，卻多放了 %.0f KB", size/1000, s.link.extra/1000)
	}
}

func TestScreenLinkIgnoresFastNetwork(t *testing.T) {
	for _, rtt := range []time.Duration{2 * time.Millisecond, 40 * time.Millisecond, 200 * time.Millisecond} {
		s := newSimulatedLink(200, rtt)
		s.run(20*time.Second, frameInterval, rtt, 45_000)
		if !s.link.limited.IsZero() {
			t.Errorf("往返 %v 的快速網路仍受限制", rtt)
		}
	}
}

// 往返時間長時，傳輸層的視窗需要數個往返才會放大，期間留在本機的資料不代表線路在排隊。
func TestScreenLinkIgnoresLocalWaiting(t *testing.T) {
	var l screenLink
	const rtt = 100 * time.Millisecond
	now := time.Unix(1000, 0)
	for i := range uint64(4) {
		l.add(screenBurstPiece, (i+1)*screenBurstPiece, 0, 2*screenBurstPiece, now)
	}
	for i := range 45 { // 前兩片一個往返後確認，後兩片再多等一個往返。
		now = now.Add(5 * time.Millisecond)
		buffered := uint64(4 * screenBurstPiece)
		if i >= 40 {
			buffered = 0
		} else if i >= 20 {
			buffered = 2 * screenBurstPiece
		}
		if ok, _ := l.allows(buffered, 0, 2*screenBurstPiece, rtt, now); !ok {
			t.Fatalf("第 %d 次檢查時誤判為線路已滿", i)
		}
	}
}

func TestScreenLinkCountsPastedData(t *testing.T) {
	s := newSimulatedLink(6, 40*time.Millisecond)
	s.run(5*time.Second, frameInterval, s.rtt, 50_000)
	buffered := s.buffered()
	for ok := false; !ok; { // 等到剛好可以再送一片。
		s.now = s.now.Add(linkStep)
		served := min(s.queue, s.rate*linkStep.Seconds())
		s.queue, s.out = s.queue-served, s.out+served
		s.history = append(s.history, s.out)
		buffered = s.buffered()
		ok, _ = s.link.allows(buffered, 0, 1<<30, s.rtt, s.now)
	}
	if buffered == 0 || s.link.pasteLimit(s.now) == 0 {
		t.Fatal("測試沒有用滿線路")
	}
	s.link.pasted.Add(40_000)
	ok, wake := s.link.allows(buffered, 40_000, 1<<30, s.rtt, s.now)
	if ok || wake >= buffered {
		t.Fatal("沒有計入貼上的資料", ok, wake, buffered)
	}
	if ok, _ := s.link.allows(0, 40_000, 1<<30, s.rtt, s.now); !ok {
		t.Fatal("貼上的資料使影像完全停住")
	}
	s.link.reset()
	if s.link.pasteLimit(s.now) != 0 {
		t.Fatal("換路徑後仍沿用舊線路的限制")
	}
}

// 6 Mbps、往返 40 毫秒且沒有隨機遺失，畫面需要的流量是線路的兩倍：不得使佇列溢出而反覆停頓。
func TestScreenDoesNotOverflowSlowNetwork(t *testing.T) {
	t.Run("只有畫面", func(t *testing.T) { testSlowScreen(t, false, 13) })
	t.Run("同時貼上", func(t *testing.T) { testSlowScreen(t, true, 10) })
}

func testSlowScreen(t *testing.T, paste bool, fps int) {
	synctest.Test(t, func(t *testing.T) {
		const delay, seconds = 20 * time.Millisecond, 20
		type arrival struct {
			sequence uint64
			at       time.Time
		}
		frames, requests := make(chan arrival, 30*seconds), make(chan struct{}, 8)
		var assembler frameAssembler
		var consumed atomic.Uint64
		var host *Peer
		ready := make(chan struct{})
		host, _ = limitedPeers(t, delay, 6_000_000, func(int, bool) bool { return false }, func(label string, data []byte) {
			<-ready
			switch label {
			case ScreenChannel:
				if f, ok := assembler.add(data); ok {
					frames <- arrival{f.Sequence, time.Now()}
				}
			case ClipboardChannel:
				n := consumed.Add(1)
				time.AfterFunc(delay, func() {
					host.acceptClipboardCredit(1, n)
					if n%2 == 0 {
						requests <- struct{}{}
					}
				})
			}
		})
		done := make(chan struct{})
		var pasting sync.WaitGroup
		if paste {
			clipboard, err := host.pc.CreateDataChannel(ClipboardChannel, nil)
			if err != nil {
				t.Fatal(err)
			}
			open := make(chan struct{})
			clipboard.OnOpen(func() { close(open) })
			<-open
			clipboard.OnBufferedAmountLow(func() { host.wakeClipboardSend(0); host.wakeClipboardSend(1) })
			host.clipboardDone = make(chan struct{})
			host.clipboardFlow.window = clipboardReceiveWindow
			host.clipboard = clipboard
			pasting.Go(func() {
				time.Sleep(2 * time.Second)
				data := append([]byte{2}, make([]byte, 16+clipboardChunk)...)
				for range 3 {
					requests <- struct{}{}
				}
				for {
					select {
					case <-done:
						return
					case <-requests:
					}
					for range 2 {
						if err := host.SendClipboard(t.Context(), data); err != nil {
							t.Error(err)
							return
						}
					}
				}
			})
		}
		close(ready)
		var sent []time.Time
		for begin := time.Now(); time.Since(begin) < seconds*time.Second; {
			sent = append(sent, time.Now())
			frame := Frame{Codec: 1, Sequence: uint64(len(sent)), Width: 1, Height: 1, Keyframe: true, JPEG: make([]byte, 50_000)}
			if err := host.SendFrameLimited(t.Context(), frame, func() int { return 20_000_000 }); err != nil {
				t.Error(err)
			}
			time.Sleep(max(0, frameInterval-time.Since(sent[len(sent)-1])))
		}
		close(done)
		pasting.Wait()
		time.Sleep(5 * time.Second)
		if len(frames) != len(sent) {
			t.Fatal("影格沒有全部送達", len(frames), len(sent))
		}
		var delays []time.Duration
		var gap time.Duration
		last := <-frames
		for range len(frames) {
			f := <-frames
			if f.sequence > 30 { // 最初還沒有速度可以參考，仍可能溢出一次。
				gap = max(gap, f.at.Sub(last.at))
			}
			last = f
			delays = append(delays, f.at.Sub(sent[f.sequence-1]))
		}
		slices.Sort(delays)
		// 一張影格本身就要 67 毫秒才能送完。
		if median := delays[len(delays)/2]; median > 200*time.Millisecond || gap > 600*time.Millisecond {
			t.Errorf("延遲中位 %v，最長間隔 %v", median, gap)
		}
		if len(sent) < fps*seconds {
			t.Errorf("%d 秒只送出 %d 張", seconds, len(sent))
		}
		if paste && consumed.Load() < 60 {
			t.Errorf("貼上只送達 %d 筆", consumed.Load())
		}
	})
}
