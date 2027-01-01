package p2p

import (
	"encoding/binary"
	"math/rand"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/webrtc/v4"
)

// 影像持續送出時輪不到傳輸層的尾端探測，重送的封包再遺失也必須由之後的確認發現，不得等到逾時。
func TestScreenRecoversWhenRetransmissionIsLost(t *testing.T) {
	for name, tc := range map[string]struct {
		delay, limit time.Duration
		audio        bool
	}{
		"無聲":        {delay: 10 * time.Millisecond, limit: 150 * time.Millisecond},
		"播放聲音":      {delay: 10 * time.Millisecond, limit: 150 * time.Millisecond, audio: true},
		"往返較長並播放聲音": {delay: 60 * time.Millisecond, limit: 450 * time.Millisecond, audio: true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const frames, marked = 90, 45
				var mu sync.Mutex
				var dropped, voices int
				sent, waited := make([]time.Time, frames), make([]time.Duration, frames)
				lastVoice, voiceGap := time.Time{}, time.Duration(0)
				finished := make(chan struct{})
				var assembler frameAssembler
				host, _ := delayedPeers(t, tc.delay, func(size int, fromHost bool) bool {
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
				if tc.audio {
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
				if waited[marked] > tc.limit {
					t.Fatalf("重送也遺失後 %v 才恢復", waited[marked])
				}
				if tc.audio && voiceGap > 100*time.Millisecond {
					t.Fatalf("聲音中斷 %v", voiceGap)
				}
				t.Logf("等待 %v，聲音最長間隔 %v", waited[marked], voiceGap)
			})
		})
	}
}

// lossyStream 以固定的影格與聲音傳送一段時間，返回每張影格的延遲與聲音中斷的總長。
func lossyStream(t *testing.T, delay time.Duration, size, frames int, drop func(size int, fromHost bool) bool) ([]time.Duration, int, time.Duration) {
	var mu sync.Mutex
	// 不可用具名的傳回值：接收端仍可能寫入，而具名的傳回值在 defer 解鎖之後才複製。
	var delays []time.Duration
	var stalls int
	var silent time.Duration
	var running bool
	var last, heard time.Time
	sent := make(map[uint64]time.Time)
	var assembler frameAssembler
	host, _ := delayedPeers(t, delay, func(size int, fromHost bool) bool {
		mu.Lock()
		defer mu.Unlock()
		return running && drop(size, fromHost)
	}, func(label string, data []byte) {
		mu.Lock()
		defer mu.Unlock()
		now := time.Now()
		if label == AudioChannel && len(data) > 24 {
			if gap := now.Sub(heard) - 100*time.Millisecond; !heard.IsZero() && gap > 0 {
				silent += gap
			}
			heard = now
		}
		if label != ScreenChannel {
			return
		}
		if f, ok := assembler.add(data); ok {
			if delays = append(delays, now.Sub(sent[f.Sequence])); !last.IsZero() && now.Sub(last) > 800*time.Millisecond {
				stalls++
			}
			last = now
		}
	})
	addAudio(t, host)
	mu.Lock()
	running = true
	mu.Unlock()
	stop := startStream(t, host, 0, 20*time.Millisecond)
	for i := range uint64(frames) {
		begin := time.Now()
		mu.Lock()
		sent[i+1] = begin
		mu.Unlock()
		_ = host.SendFrameLimited(t.Context(), Frame{Sequence: i + 1, Width: 1, Height: 1, JPEG: make([]byte, size)}, func() int { return 60_000_000 })
		time.Sleep(max(time.Millisecond, 50*time.Millisecond-time.Since(begin)))
	}
	stop()
	mu.Lock()
	defer mu.Unlock()
	return delays, stalls, silent
}

func meanDelay(delays []time.Duration) (total time.Duration) {
	for _, d := range delays {
		total += d
	}
	return total / time.Duration(max(1, len(delays)))
}

// 持續掉包時，每隔一陣子就有重送的封包也遺失；畫面不得因此停頓，聲音也不得中斷。
func TestScreenKeepsFlowingWithAudioAndLoss(t *testing.T) {
	for name, delay := range map[string]time.Duration{"往返 10 毫秒": 5 * time.Millisecond, "往返 40 毫秒": 20 * time.Millisecond, "往返 120 毫秒": 60 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const frames = 3000
				rnd := rand.New(rand.NewSource(1))
				delays, stalls, silent := lossyStream(t, delay, 12_000, frames, func(int, bool) bool { return rnd.Float64() < 0.03 })
				t.Logf("收到 %d 張，平均延遲 %v，停頓 %d 次，無聲 %v", len(delays), meanDelay(delays), stalls, silent)
				if len(delays) < frames*99/100 || stalls > 0 || silent > 0 || meanDelay(delays) > 3*delay+20*time.Millisecond {
					t.Fatal("掉包時畫面或聲音中斷")
				}
			})
		})
	}
}

// 有些線路直接丟棄超速的封包。重送得再快也送不過去時必須放慢，否則送出的資料大多被丟棄，並擠壓其他連線。
func TestRetransmissionSlowsDownOverLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const frames, rate, bucket = 2000, 250_000, 30_000 // 影像本身約每秒 240 KB，加上聲音就超過。
		var tokens float64 = bucket
		var refilled time.Time
		packets, dropped := 0, 0
		delays, stalls, silent := lossyStream(t, 20*time.Millisecond, 12_000, frames, func(size int, fromHost bool) bool {
			if !fromHost {
				return false
			}
			now := time.Now()
			if !refilled.IsZero() {
				tokens = min(bucket, tokens+now.Sub(refilled).Seconds()*rate)
			}
			refilled = now
			if packets++; tokens < float64(size) {
				dropped++
				return true
			}
			tokens -= float64(size)
			return false
		})
		t.Logf("收到 %d 張，平均延遲 %v，停頓 %d 次，無聲 %v，丟棄 %d／%d 個封包", len(delays), meanDelay(delays), stalls, silent, dropped, packets)
		// 正常約 35～41%；沒有放慢時為 60% 以上。
		if dropped*2 > packets {
			t.Fatal("超速的線路上仍持續快速重送")
		}
		if len(delays) < frames*4/5 || meanDelay(delays) > 600*time.Millisecond {
			t.Fatal("放慢過多")
		}
	})
}

// 沒有掉包時，聲音不得使傳輸層的通知與確認互相引發而不斷增加。
func TestAudioDoesNotMultiplyPackets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const seconds = 20
		var mu sync.Mutex
		var counts [seconds + 5]int
		begin := time.Now()
		host, _ := limitedPeers(t, 20*time.Millisecond, 6_000_000, func(int, bool) bool {
			mu.Lock()
			defer mu.Unlock()
			if i := int(time.Since(begin) / time.Second); i < len(counts) {
				counts[i]++
			}
			return false
		}, func(string, []byte) {})
		addAudio(t, host)
		stop := startStream(t, host, 12_000, 20*time.Millisecond)
		time.Sleep(seconds * time.Second)
		stop()
		mu.Lock()
		defer mu.Unlock()
		// 每秒 20 張影格各 11 個封包，加上 50 個聲音封包；確認再多也不應超過資料。
		if last := counts[seconds-1]; last > 2*(20*11+50) {
			t.Fatalf("每秒的封包數增加到 %d：%v", last, counts)
		}
	})
}

// 兩秒的壅塞結束後網路完全正常：停用一分鐘後須恢復提早送出，不得因傳輸層的視窗停在低點而自行延長。
func TestBurstReturnsAfterShortOverload(t *testing.T) {
	for seed := range int64(4) {
		synctest.Test(t, func(t *testing.T) {
			var mu sync.Mutex
			bad, rnd := false, rand.New(rand.NewSource(seed))
			host, _ := delayedPeers(t, 5*time.Millisecond, func(_ int, fromHost bool) bool {
				mu.Lock()
				defer mu.Unlock()
				return bad && fromHost && rnd.Float64() < 0.5
			}, func(string, []byte) {})
			addAudio(t, host)
			var sequence uint64
			send := func(size int) time.Duration {
				sequence++
				start := time.Now()
				_ = host.SendFrameLimited(t.Context(), Frame{Sequence: sequence, Width: 1, Height: 1, JPEG: make([]byte, size)}, func() int { return 12_000_000 })
				return time.Since(start)
			}
			run := func(length time.Duration, size int, lossy bool) {
				mu.Lock()
				bad = lossy
				mu.Unlock()
				for end := time.Now().Add(length); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
					send(size)
				}
			}
			run(3*time.Second, 3000, false)
			run(3*time.Second, 30_000, true)
			run(10*time.Minute, 3000, false) // 小幅變動不會用滿傳輸層的視窗。
			// 通常約 90 毫秒。最後落單的封包要等重送探測才獲得確認時約 170 毫秒，數百次中出現一次；視窗停在低點時超過 400。
			if took := send(600 << 10); took > 250*time.Millisecond || host.screenPacer.hold > screenHoldMin {
				t.Fatalf("網路恢復十分鐘後，大畫面仍要 %v，停用時間 %v", took, host.screenPacer.hold)
			}
		})
	}
}

// 傳輸層的視窗在訊息送到一半時用滿，之後的探測都排在它後面。這時仍須持續探測，網路恢復後立即繼續；
// 只靠傳輸層的逾時，要等到中斷後第 3 秒。
func TestFullWindowKeepsProbing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var broken bool
		var arrived time.Time
		host, _ := delayedPeers(t, 5*time.Millisecond, func(int, bool) bool {
			mu.Lock()
			defer mu.Unlock()
			return broken
		}, func(label string, _ []byte) {
			mu.Lock()
			defer mu.Unlock()
			if label == ScreenChannel && arrived.IsZero() {
				arrived = time.Now()
			}
		})
		addAudio(t, host)
		var sequence uint64
		run := func(length time.Duration) {
			for end := time.Now().Add(length); time.Now().Before(end); time.Sleep(16 * time.Millisecond) {
				sequence++
				_ = host.SendFrame(Frame{Sequence: sequence, Width: 1, Height: 1, Codec: 1, JPEG: make([]byte, 1250)})
			}
		}
		set := func(v bool) {
			mu.Lock()
			defer mu.Unlock()
			broken, arrived = v, time.Time{}
		}
		run(2 * time.Second)
		set(true)
		run(1700 * time.Millisecond)
		if window := host.rtc().SCTP().Stats().CongestionWindow; uint64(window) > host.screen.BufferedAmount() {
			t.Fatal("視窗沒有用滿", window, host.screen.BufferedAmount())
		}
		set(false)
		restored := time.Now()
		run(3 * time.Second)
		mu.Lock()
		defer mu.Unlock()
		if arrived.IsZero() || arrived.Sub(restored) > 300*time.Millisecond {
			t.Fatal("恢復後太晚收到畫面", arrived.Sub(restored))
		}
	})
}
