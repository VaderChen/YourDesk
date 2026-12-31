package p2p

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestClipboardSendWaitCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &Peer{done: make(chan struct{}), clipboardDone: make(chan struct{})}
		if err := p.acquireClipboardSend(context.Background(), 0); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		result := make(chan error, 1)
		go func() { result <- p.acquireClipboardSend(ctx, 0) }()
		synctest.Wait()
		select {
		case err := <-result:
			t.Fatalf("第二個工作者越過門檻：%v", err)
		default:
		}
		time.Sleep(time.Second)
		if err := <-result; !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		<-p.clipboardSendGate[0]
		if err := p.acquireClipboardSend(context.Background(), 0); err != nil {
			t.Fatal(err)
		}
		close(p.done)
		if err := p.acquireClipboardSend(context.Background(), 0); err == nil {
			t.Fatal("斷線後仍等待送出")
		}
	})
}

// 關閉定期檢查，傳送只能靠對端的確認與額度喚醒；漏掉任何一次就會停住。
func TestClipboardSendWakesWithoutPolling(t *testing.T) {
	poll := clipboardPoll
	clipboardPoll = time.Hour
	t.Cleanup(func() { clipboardPoll = poll })
	a, b := clipboardTestPeers(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const count = 200
	// 對端還沒處理任何資料，不會歸還額度，只能由傳輸層的確認喚醒。
	for range clipboardReceiveWindow {
		if err := a.SendClipboard(ctx, bytes.Repeat([]byte{2}, 17+clipboardChunk)); err != nil {
			t.Fatal("收到確認後沒有喚醒：", err)
		}
	}
	results := make(chan error, 4)
	for _, p := range []*Peer{a, b} {
		for _, kind := range []byte{1, 2} { // 一般資料與檔案回覆各自排隊。
			go func() {
				data := bytes.Repeat([]byte{kind}, 17+clipboardChunk)
				for range count {
					if err := p.SendClipboard(ctx, data); err != nil {
						results <- err
						return
					}
				}
				results <- nil
			}()
		}
	}
	for _, p := range []*Peer{a, b} {
		go func() {
			for i := 0; ; i++ {
				select {
				case data := <-p.ClipboardMessages():
					if i%40 < 20 { // 交替快慢，兼顧在途上限與接收額度兩種等待。
						time.Sleep(time.Millisecond)
					}
					p.ClipboardConsumed(data)
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	for range 4 {
		if err := <-results; err != nil {
			t.Fatal("等待中的傳送沒有被喚醒：", err)
		}
	}
}

func TestClipboardPacerReportsWhenToWake(t *testing.T) {
	now, c := time.Unix(1000, 0), clipboardPacer{windows: [2]clipboardWindow{{size: 2 * clipboardChunk}, {size: clipboardPriorityWindow}}}
	if _, wait := c.waitFor(0, clipboardChunk); wait {
		t.Fatal("沒有在途資料仍要求等待")
	}
	c.add(0, clipboardChunk, now)
	c.add(1, 100, now)
	c.add(0, clipboardChunk, now)
	// 第一筆確認後還有 100 與 16 KiB 未確認，此時即可送出。
	if remaining, wait := c.waitFor(0, clipboardChunk); !wait || remaining != 100+clipboardChunk {
		t.Fatal(remaining, wait)
	}
	for range 4 {
		c.add(1, clipboardChunk, now)
	}
	// 兩類都在等待時以較早的為準：一般資料只需第一筆確認，檔案回覆還要等之後的 100 位元組。
	if remaining, wait := c.waitFor(1, MaxClipboardMessage); !wait || remaining != 100+5*clipboardChunk {
		t.Fatal(remaining, wait)
	}
	c.observe(100+5*clipboardChunk, now)
	if !c.writable(0, clipboardChunk, 0, 0, 0) || c.writable(1, MaxClipboardMessage, 0, 0, 0) {
		t.Fatal("回報的位置與實際可送出的時機不同")
	}
	if remaining, wait := c.waitFor(1, MaxClipboardMessage); !wait || remaining != 5*clipboardChunk {
		t.Fatal(remaining, wait)
	}
	c.observe(5*clipboardChunk, now)
	if !c.writable(1, MaxClipboardMessage, 0, 0, 0) {
		t.Fatal("到達回報的位置後仍不能送出")
	}
}

func TestClipboardCreditTiming(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &Peer{done: make(chan struct{}), clipboardDone: make(chan struct{})}
		p.clipboardFlow.changed = make(chan struct{}, 1)
		type credit struct {
			consumed uint64
			at       time.Duration
		}
		started := time.Now()
		var broken atomic.Bool
		var attempts atomic.Int32
		sent := make(chan credit, 300)
		finish := sync.OnceFunc(func() { close(p.done) })
		defer finish()
		go p.sendClipboardCredits(func(consumed [2]uint64) error {
			sent <- credit{consumed[1], time.Since(started)}
			if attempts.Add(1) == 200 {
				finish() // 不間斷重試時虛擬時間不會前進，須由此結束。
			}
			if broken.Load() {
				return errors.New("控制通道積壓")
			}
			return nil
		})
		consume := func(count int) {
			for range count {
				p.ClipboardConsumed([]byte{2})
			}
			synctest.Wait()
		}
		wait := func(d time.Duration) { time.Sleep(d); synctest.Wait() }
		consume(clipboardReceiveWindow/2 - 1)
		if len(sent) != 0 {
			t.Fatal("少量資料沒有合併確認", <-sent)
		}
		wait(clipboardCreditDelay)
		if len(sent) != 1 {
			t.Fatal("少量資料沒有在間隔後確認", len(sent))
		}
		if got := <-sent; got != (credit{clipboardReceiveWindow/2 - 1, clipboardCreditDelay}) {
			t.Fatal(got)
		}
		consume(clipboardReceiveWindow / 2)
		if len(sent) != 1 {
			t.Fatal("額度用掉一半時沒有立即歸還", len(sent))
		}
		if got := <-sent; got != (credit{clipboardReceiveWindow - 1, clipboardCreditDelay}) {
			t.Fatal(got)
		}
		broken.Store(true)
		consume(clipboardReceiveWindow)
		wait(10*clipboardCreditDelay + clipboardCreditDelay/2)
		if len(sent) != 11 {
			t.Fatalf("送不出去時嘗試了 %d 次", len(sent))
		}
		broken.Store(false)
		wait(clipboardCreditDelay)
		var last credit
		for len(sent) > 0 {
			last = <-sent
		}
		if last.consumed != 2*clipboardReceiveWindow-1 {
			t.Fatal("恢復後沒有補送確認", last)
		}
	})
}

// 6 Mbps、往返 40 毫秒且沒有隨機遺失：貼上不得使佇列溢出，造成畫面與貼上反覆停頓。
func TestPasteDoesNotOverflowSlowNetwork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const delay, seconds = 20 * time.Millisecond, 20
		type arrival struct {
			sequence uint64
			at       time.Time
		}
		frames, blocks := make(chan arrival, 30*seconds), make(chan time.Time, 4096)
		requests := make(chan struct{}, 8)
		var assembler frameAssembler
		var consumed uint64
		var host *Peer
		ready := make(chan struct{})
		host, _ = limitedPeers(t, delay, 6_000_000, func(int, bool) bool { return false }, func(label string, data []byte) {
			<-ready
			if label == ScreenChannel {
				if f, ok := assembler.add(data); ok {
					frames <- arrival{f.Sequence, time.Now()}
				}
				return
			}
			consumed++
			n := consumed
			blocks <- time.Now()
			time.AfterFunc(delay, func() {
				host.acceptClipboardCredit(1, n)
				if n%2 == 0 { // 收齊一塊 32 KB 才要求下一塊。
					requests <- struct{}{}
				}
			})
		})
		clipboard, err := host.pc.CreateDataChannel(ClipboardChannel, nil)
		if err != nil {
			t.Fatal(err)
		}
		open := make(chan struct{})
		clipboard.OnOpen(func() { close(open) })
		<-open
		host.clipboardDone = make(chan struct{})
		host.clipboardFlow.window = clipboardReceiveWindow
		host.clipboard = clipboard
		close(ready)
		done := make(chan struct{})
		var pasting sync.WaitGroup
		pasting.Go(func() {
			time.Sleep(time.Second) // 畫面先播放一段時間才貼上。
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
		var sent []time.Time
		for range 30 * seconds {
			time.Sleep(time.Second / 30)
			sent = append(sent, time.Now())
			frame := Frame{Codec: 1, Sequence: uint64(len(sent)), Width: 1, Height: 1, Keyframe: true, JPEG: make([]byte, 12_000)}
			if err := host.SendFrameLimited(t.Context(), frame, func() int { return 20_000_000 }); err != nil {
				t.Error(err)
			}
		}
		close(done)
		pasting.Wait()
		time.Sleep(5 * time.Second)
		if len(frames) != len(sent) {
			t.Fatal("影格沒有全部送達", len(frames), len(sent))
		}
		late := make([]time.Duration, 0, len(sent))
		for range len(frames) {
			f := <-frames
			late = append(late, f.at.Sub(sent[f.sequence-1]))
		}
		slices.Sort(late)
		// 正常時九成影格約 95 毫秒、最慢約 130 毫秒；不限制貼上時九成就超過 180 毫秒。對端太晚確認會使佇列溢出一次，最慢達 200 至 300 毫秒。
		usual, slowest, stall := late[len(late)*9/10], late[len(late)-1], time.Duration(0)
		count, last := len(blocks), <-blocks
		for range count - 1 {
			at := <-blocks
			stall, last = max(stall, at.Sub(last)), at
		}
		if usual > 140*time.Millisecond || slowest > 180*time.Millisecond || stall > 800*time.Millisecond {
			t.Fatalf("九成影格在 %v 內，最慢 %v，貼上最長停頓 %v", usual, slowest, stall)
		}
		if count < 200 {
			t.Fatalf("%d 秒只送達 %d 筆", seconds, count)
		}
	})
}
