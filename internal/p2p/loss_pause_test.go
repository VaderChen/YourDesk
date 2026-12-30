package p2p

import (
	"encoding/binary"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/webrtc/v4"
)

func TestLossPauseOnlyReportsPersistentGaps(t *testing.T) {
	const window, frame = 1 << 20, 4000
	const delay = 40 * time.Millisecond
	type check struct{ held, inFlight, partial, others uint64 }
	for name, tc := range map[string]struct {
		checks func(i int) check
		delay  time.Duration
		every  time.Duration
		want   bool
	}{
		"沒有掉包":       {func(i int) check { return check{inFlight: frame + uint64(i%3)*500} }, delay, 33 * time.Millisecond, false},
		"其他通道傳送中":    {func(i int) check { return check{inFlight: frame, others: uint64(i) * 3000} }, delay, 33 * time.Millisecond, false},
		"分片尚未收齊":     {func(i int) check { return check{held: 3000, inFlight: frame, partial: 3000} }, delay, 33 * time.Millisecond, false},
		"缺口持續":       {func(i int) check { return check{held: uint64(i) * frame, inFlight: frame + 1156} }, delay, 33 * time.Millisecond, true},
		"缺口陸續補上":     {func(i int) check { return check{held: uint64(1+i%3) * frame, inFlight: frame + 1156} }, delay, 33 * time.Millisecond, false},
		"往返時間太長":     {func(i int) check { return check{held: uint64(i) * frame, inFlight: frame} }, 2 * lossMaxDelay, 33 * time.Millisecond, false},
		"尚無往返時間":     {func(i int) check { return check{held: uint64(i) * frame, inFlight: frame} }, 0, 33 * time.Millisecond, false},
		"影格間隔長得足以探測": {func(i int) check { return check{held: uint64(i) * frame, inFlight: 1156} }, delay, 200 * time.Millisecond, false},
	} {
		t.Run(name, func(t *testing.T) {
			var l lossPause
			now, got := time.Now(), false
			l.stuck(window, 0, 0, 0, now, tc.delay)
			for i := range 12 {
				l.last, now = now, now.Add(tc.every)
				c := tc.checks(i)
				got = got || l.stuck(window-c.held-c.inFlight-c.others, c.inFlight, c.partial, c.others, now, tc.delay)
			}
			if got != tc.want {
				t.Fatalf("判斷為 %v，應為 %v", got, tc.want)
			}
		})
	}
}

func TestScreenRecoversWhenRetransmissionIsLost(t *testing.T) {
	for name, audio := range map[string]bool{"無聲": false, "播放聲音": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const frames, marked = 90, 45
				var mu sync.Mutex
				var dropped, voices int
				sent, waited := make([]time.Time, frames), make([]time.Duration, frames)
				lastVoice, voiceGap := time.Time{}, time.Duration(0)
				finished := make(chan struct{})
				var assembler frameAssembler
				host, _ := delayedPeers(t, 10*time.Millisecond, func(size int, fromHost bool) bool {
					mu.Lock()
					defer mu.Unlock()
					// 只有標記的影格這麼大；遺失原封包與第一次重送。
					if !fromHost || sent[marked].IsZero() || size < 900 || dropped == 2 {
						return false
					}
					dropped++
					return true
				}, func(label string, data []byte) {
					mu.Lock()
					defer mu.Unlock()
					now := time.Now()
					if label == AudioChannel && len(data) > 24 {
						if voices++; voices > 1 {
							voiceGap = max(voiceGap, now.Sub(lastVoice))
						}
						lastVoice = now
					}
					if label != ScreenChannel {
						return
					}
					if frame, ok := assembler.add(data); ok {
						i := int(binary.BigEndian.Uint32(frame.JPEG))
						if waited[i] = now.Sub(sent[i]); i == frames-1 {
							close(finished)
						}
					}
				})
				voice, err := host.pc.CreateDataChannel(AudioChannel, audioChannelOptions())
				if err != nil {
					t.Fatal(err)
				}
				host.mu.Lock()
				host.audio = voice
				host.mu.Unlock()
				for voice.ReadyState() != webrtc.DataChannelStateOpen {
					time.Sleep(time.Millisecond)
				}
				if audio {
					go func() {
						for {
							select {
							case <-finished:
								return
							case <-time.After(20 * time.Millisecond):
								_ = host.SendAudio(make([]byte, 200))
							}
						}
					}()
				}
				for i := range frames {
					time.Sleep(time.Second / 30)
					size := 300
					if i == marked {
						size = 900
					}
					data := make([]byte, size)
					binary.BigEndian.PutUint32(data, uint32(i))
					mu.Lock()
					sent[i] = time.Now()
					mu.Unlock()
					if err := host.SendFrameLimited(t.Context(), Frame{Sequence: uint64(i + 1), Width: 1, Height: 1, JPEG: data}, func() int { return 60_000_000 }); err != nil {
						t.Fatal(err)
					}
				}
				select {
				case <-finished:
				case <-time.After(10 * time.Second):
					t.Fatal("影格未送達")
				}
				mu.Lock()
				defer mu.Unlock()
				if dropped != 2 {
					t.Fatalf("只遺失 %d 個封包", dropped)
				}
				// 傳輸層的逾時至少一秒。
				if waited[marked] > 400*time.Millisecond {
					t.Fatalf("重送也遺失後 %v 才恢復", waited[marked])
				}
				if audio && voiceGap > 160*time.Millisecond {
					t.Fatalf("聲音中斷 %v", voiceGap)
				}
				t.Logf("等待 %v，聲音最長間隔 %v", waited[marked], voiceGap)
			})
		})
	}
}

func TestArrivalsKeepLargestRecentMessage(t *testing.T) {
	var a arrivals
	now := time.Unix(100, 0)
	if a.total(now) != 0 {
		t.Fatal("沒有訊息時應為零")
	}
	a.add(ClipboardChannel, 16_000, now)
	a.add(ClipboardChannel, 100, now.Add(time.Millisecond)) // 前一筆可能仍未取走。
	a.add(ControlChannel, 300, now.Add(time.Millisecond))
	if got := a.total(now.Add(2 * time.Millisecond)); got != 16_300 {
		t.Fatal(got)
	}
	now = now.Add(arrivalRecent + time.Millisecond)
	if got := a.total(now); got != 0 {
		t.Fatal("很久以前的訊息仍列入計算", got)
	}
	if a.add(ClipboardChannel, 100, now); a.total(now) != 100 {
		t.Fatal("沿用了很久以前的大小", a.total(now))
	}
}

// 貼上檔案時，每次確認都把剛送達而尚未取走的資料算進接收視窗。沒有掉包就不得當成缺口，
// 否則之後至少一分鐘，整張更新的畫面都不能提早送出。
func TestPastedDataIsNotMistakenForLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const frames = 60
		var assembler frameAssembler
		var received atomic.Int32
		host, _ := delayedPeers(t, time.Millisecond, func(int, bool) bool { return false }, func(label string, data []byte) {
			if label != ScreenChannel {
				time.Sleep(200 * time.Microsecond) // 處理期間抵達的下一筆會暫存在接收端。
			} else if _, ok := assembler.add(data); ok {
				received.Add(1)
			}
		})
		clipboard, err := host.pc.CreateDataChannel(ClipboardChannel, nil)
		if err != nil {
			t.Fatal(err)
		}
		host.clipboard = clipboard
		open := make(chan struct{})
		clipboard.OnOpen(func() { close(open) })
		<-open
		done := make(chan struct{})
		var pasting sync.WaitGroup
		stop := sync.OnceFunc(func() {
			close(done)
			pasting.Wait()
			time.Sleep(time.Second) // 接收端仍在處理時結束測試會被判為死結。
		})
		defer stop()
		pasting.Go(func() {
			data := make([]byte, 17+clipboardChunk)
			for {
				select {
				case <-done:
					return
				default:
				}
				if clipboard.BufferedAmount() < 64*1024 {
					if err := host.sendData(clipboard, data); err != nil {
						t.Error(err)
						return
					}
				}
				time.Sleep(500 * time.Microsecond)
			}
		})
		for i := range frames {
			frame := Frame{Codec: 1, Sequence: uint64(i + 1), Width: 1, Height: 1, Keyframe: true, JPEG: make([]byte, 4*1024)}
			if err := host.SendFrameLimited(t.Context(), frame, func() int { return 20_000_000 }); err != nil {
				t.Fatal(err)
			}
			if host.lossPause.overdue || host.screenPacer.hold != 0 {
				t.Fatalf("第 %d 張影格時誤判為掉包", i)
			}
			time.Sleep(33 * time.Millisecond)
		}
		stop()
		if received.Load() != frames {
			t.Fatal("影格沒有全部送達", received.Load())
		}
	})
}
