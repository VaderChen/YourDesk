package p2p

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/webrtc/v4"
)

func TestStallProbeWaitsForStalledData(t *testing.T) {
	const interval = 150 * time.Millisecond
	var s stallProbe
	defer func() { s.timer.Stop() }()
	start := time.Now()
	at := func(ms int) time.Time { return start.Add(time.Duration(ms) * time.Millisecond) }
	check := func(ms int, outstanding uint64, want bool) {
		t.Helper()
		if got, _ := s.due(func() uint64 { return outstanding }, at(ms), interval, func() {}); got != want {
			t.Fatalf("%d 毫秒時判斷為 %v，應為 %v", ms, got, want)
		}
	}
	s.add(3000, 3000, start, func() {})
	check(100, 3000, false) // 尚在等待確認。
	check(200, 3000, true)
	check(300, 3000, false) // 與上次補送相隔太近。
	check(400, 3000, true)
	s.add(500, 3500, at(650), func() {})
	check(700, 3500, true) // 送出新資料不是進展。
	check(900, 2600, true) // 停滯後有進展，催促傳輸層補齊其餘的資料。
	check(905, 2600, true)
	check(910, 1300, true)
	check(915, 1300, false) // 次數足夠後停止。
	check(1000, 1300, false)
	check(1100, 1300, true)
	check(1150, 1800, false) // 檢查落在送出與 add 之間，已確認的量暫時算少，不是進展。
	check(1300, 0, false)
	if s.armed {
		t.Fatal("全部確認後仍在計時")
	}
	s.add(100, 100, at(5000), func() {})
	if !s.armed {
		t.Fatal("新資料未重新開始計時")
	}
	check(5100, 100, false) // 閒置期間不算停滯。
}

// 往返時間取自前面幾乎沒有未確認資料的一段；排在大量資料之後的不算，也不可高估。
func TestStallProbeTimesQuietData(t *testing.T) {
	const ms = time.Millisecond
	start := time.Now()
	at := func(n int) time.Time { return start.Add(time.Duration(n) * ms) }
	var s stallProbe
	add := func(n, size int, outstanding uint64) { s.add(size, outstanding, at(n), func() {}) }
	due := func(n int, outstanding uint64, want time.Duration) {
		t.Helper()
		if _, got := s.due(func() uint64 { return outstanding }, at(n), time.Hour, func() {}); got != want {
			t.Fatalf("%d 毫秒檢查時量測到 %v，應為 %v", n, got, want)
		}
	}
	defer func() { s.timer.Stop() }()
	add(0, 400, 400)
	due(100, 400, 0)
	add(300, 400, 800) // 仍在量測第一段，不重新開始。
	due(500, 800, 0)
	due(600, 400, 500*ms) // 500 毫秒時仍未確認，只能確定至少這麼久。
	due(700, 400, 0)      // 每段只回報一次。
	add(800, 400, 800)    // 前面只有 400 位元組，可以量測。
	due(900, 800, 0)
	due(1000, 400, 0) // 確認的是前一段。
	due(1100, 0, 200*ms)
	add(1400, 90000, 90000)
	due(1500, 90000, 0)
	due(1600, 60000, 100*ms)
	add(1700, 400, 60400) // 前面有大量資料，等待的是排隊。
	due(1800, 60400, 0)
	due(1900, 0, 0)
}

// addAudio 在模擬的連線建立聲音通道。
func addAudio(t *testing.T, host *Peer) {
	t.Helper()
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
}

// startStream 每 50 毫秒送出影格；interval 不為零時同時送出聲音。
func startStream(t *testing.T, host *Peer, size int, voice time.Duration) (stop func()) {
	done := make(chan struct{})
	var wg sync.WaitGroup
	every := func(interval time.Duration, send func()) {
		wg.Go(func() {
			for {
				select {
				case <-done:
					return
				case <-time.After(interval):
					send()
				}
			}
		})
	}
	if voice > 0 {
		every(voice, func() { _ = host.SendAudio(make([]byte, 264)) })
	}
	if size > 0 {
		var sequence uint64
		every(50*time.Millisecond, func() {
			sequence++
			_ = host.SendFrameLimited(t.Context(), Frame{Sequence: sequence, Width: 1, Height: 1, JPEG: make([]byte, size)}, func() int { return 60_000_000 })
		})
	}
	return func() { close(done); wg.Wait() }
}

// 傳輸層只在中斷後第 1、3、7 秒重送；網路提早恢復時不應等到那時。
func TestPictureReturnsSoonAfterOutage(t *testing.T) {
	for name, tc := range map[string]struct {
		delay, outage, limit, voice time.Duration
		size                        int
	}{
		"半秒":      {delay: 50 * time.Millisecond, outage: 450 * time.Millisecond, limit: 300 * time.Millisecond},
		"半秒並播放聲音": {delay: 50 * time.Millisecond, outage: 450 * time.Millisecond, limit: 300 * time.Millisecond, voice: 20 * time.Millisecond},
		// 傳輸層在中斷期間已重送過一次而再度遺失，恢復後不得等到第 3 秒的逾時。
		"逾時之後":      {delay: 50 * time.Millisecond, outage: 1200 * time.Millisecond, limit: 500 * time.Millisecond},
		"逾時之後並播放聲音": {delay: 5 * time.Millisecond, outage: 2200 * time.Millisecond, limit: 200 * time.Millisecond, voice: 20 * time.Millisecond},
		"四秒並播放聲音":   {delay: 20 * time.Millisecond, outage: 4 * time.Second, limit: 250 * time.Millisecond, voice: 20 * time.Millisecond},
		// 前一次中斷不得使傳輸層縮小視窗，否則這次連補送都送不出去。
		"多次較長的中斷": {delay: 5 * time.Millisecond, outage: 5 * time.Second, limit: 200 * time.Millisecond, size: 6000},
		// 傳輸層每個往返只重送數個封包，遺失的資料愈多就愈慢。
		"較大的影格":      {delay: 60 * time.Millisecond, outage: 600 * time.Millisecond, limit: 900 * time.Millisecond, size: 40_000},
		"較大的影格並播放聲音": {delay: 60 * time.Millisecond, outage: 2200 * time.Millisecond, limit: 900 * time.Millisecond, size: 40_000, voice: 20 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				var from, until time.Time
				var waits []time.Duration
				var assembler frameAssembler
				host, _ := delayedPeers(t, tc.delay, func(int, bool) bool {
					mu.Lock()
					defer mu.Unlock()
					now := time.Now()
					return now.After(from) && now.Before(until)
				}, func(label string, data []byte) {
					if label != ScreenChannel {
						return
					}
					mu.Lock()
					defer mu.Unlock()
					if _, ok := assembler.add(data); ok && !until.IsZero() && time.Now().After(until) {
						waits, until = append(waits, time.Since(until)), time.Time{}
					}
				})
				addAudio(t, host)
				stop := startStream(t, host, max(tc.size, 1500), tc.voice)
				defer stop()
				time.Sleep(3 * time.Second)
				const rounds = 6
				for i := range rounds {
					mu.Lock()
					from = time.Now().Add(time.Duration(i) * 9 * time.Millisecond)
					until = from.Add(tc.outage)
					mu.Unlock()
					time.Sleep(12 * time.Second)
				}
				mu.Lock()
				defer mu.Unlock()
				if len(waits) != rounds {
					t.Fatalf("%d 次中斷後只恢復 %d 次", rounds, len(waits))
				}
				var total time.Duration
				for _, wait := range waits {
					total += wait
				}
				average := total / rounds
				t.Logf("平均 %v：%v", average, waits)
				if average > tc.limit {
					t.Fatalf("網路恢復後平均等待 %v，應在 %v 以內：%v", average, tc.limit, waits)
				}
			})
		})
	}
}

// 點擊與按鍵很零星，傳輸層的平滑往返時間在一次中斷後會長時間停在數秒；補送不得因此跟著變慢。
func TestTapArrivesSoonAfterOutage(t *testing.T) {
	for _, delay := range []time.Duration{30 * time.Millisecond, 75 * time.Millisecond} {
		t.Run((2 * delay).String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				var from, until, arrived time.Time
				var taps int
				viewer, _ := delayedPeers(t, delay, func(int, bool) bool {
					mu.Lock()
					defer mu.Unlock()
					now := time.Now()
					return now.After(from) && now.Before(until)
				}, func(label string, data []byte) {
					mu.Lock()
					defer mu.Unlock()
					if label == ControlChannel {
						if taps--; taps == 0 {
							arrived = time.Now()
						}
					}
				})
				control, err := viewer.pc.CreateDataChannel(ControlChannel, &webrtc.DataChannelInit{Ordered: boolPtr(true)})
				if err != nil {
					t.Fatal(err)
				}
				viewer.mu.Lock()
				viewer.control = control
				viewer.mu.Unlock()
				addAudio(t, viewer)
				tap := func() {
					t.Helper()
					if err := viewer.SendControl(Control{Type: "text", Text: "a"}); err != nil {
						t.Fatal(err)
					}
				}
				for range 3 {
					tap()
					time.Sleep(500 * time.Millisecond)
				}
				// 前幾次較長的中斷使平滑往返時間變長，之後的短暫中斷也不得受影響。
				const long, short = 5, 8
				var total [2]time.Duration
				for i := range long + short {
					outage, count := 2600*time.Millisecond+time.Duration(i)*370*time.Millisecond, 8
					if i >= long {
						count = 1
						outage = time.Duration(400+(i-long)*70) * time.Millisecond
					}
					mu.Lock()
					arrived, from, taps = time.Time{}, time.Now(), count
					until = from.Add(outage)
					end := until
					mu.Unlock()
					for range count { // 中斷期間連續點擊，全部送達才算恢復。
						time.Sleep(20 * time.Millisecond)
						tap()
						time.Sleep(280 * time.Millisecond)
					}
					time.Sleep(15 * time.Second)
					mu.Lock()
					if arrived.IsZero() {
						t.Fatal("點擊未送達")
					}
					if i >= long {
						total[1] += arrived.Sub(end)
					} else {
						total[0] += arrived.Sub(end)
					}
					mu.Unlock()
				}
				after, limit := [2]time.Duration{total[0] / long, total[1] / short}, 8*delay
				if t.Logf("較長與較短的中斷後，平均等待 %v", after); after[0] > limit || after[1] > limit {
					t.Fatalf("網路恢復後平均等待 %v 才送達，應在 %v 以內", after, limit)
				}
			})
		})
	}
}

// 影像的缺口尚未補上時，其間遺失的聲音不得被當成排隊而使聲音停止。
func TestAudioContinuesWhileScreenGapIsOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var running bool
		var large, small, lost int
		var last time.Time
		var gap time.Duration
		host, _ := delayedPeers(t, 60*time.Millisecond, func(size int, fromHost bool) bool {
			mu.Lock()
			defer mu.Unlock()
			switch {
			case !running || !fromHost || lost >= 14:
				return false
			case size > 900 && large < 2: // 原封包與第一次重送。
				large++
				lost++
				return true
			case size > 250 && size < 500 && large > 0: // 聲音每三包遺失一包。
				if small++; small%3 == 0 {
					lost++
					return true
				}
			}
			return false
		}, func(label string, data []byte) {
			if label != AudioChannel || len(data) <= 24 {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if now := time.Now(); running {
				gap = max(gap, now.Sub(last))
			}
			last = time.Now()
		})
		addAudio(t, host)
		stop := startStream(t, host, 1000, 20*time.Millisecond)
		defer stop()
		time.Sleep(3 * time.Second)
		mu.Lock()
		running = true
		mu.Unlock()
		time.Sleep(4 * time.Second)
		mu.Lock()
		defer mu.Unlock()
		if large != 2 || lost != 14 {
			t.Fatalf("只遺失 %d 個影像封包，共 %d 個", large, lost)
		}
		if gap > 100*time.Millisecond {
			t.Fatalf("聲音中斷 %v", gap)
		}
	})
}

// 路徑沒有回應時停止送出聲音，恢復後不送達過時的聲音，並立即繼續。
func TestAudioStopsWithoutResponse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var from, until, resumed time.Time
		packets := 0
		host, _ := delayedPeers(t, 20*time.Millisecond, func(size int, fromHost bool) bool {
			mu.Lock()
			defer mu.Unlock()
			now := time.Now()
			if !now.After(from) || !now.Before(until) {
				return false
			}
			if fromHost && size > 250 {
				packets++
			}
			return true
		}, func(label string, data []byte) {
			mu.Lock()
			defer mu.Unlock()
			if label == AudioChannel && len(data) > 24 && resumed.IsZero() && !until.IsZero() && time.Now().After(until) {
				resumed = time.Now()
			}
		})
		addAudio(t, host)
		stop := startStream(t, host, 0, 20*time.Millisecond)
		defer stop()
		time.Sleep(3 * time.Second)
		mu.Lock()
		from = time.Now()
		until = from.Add(5 * time.Second)
		mu.Unlock()
		time.Sleep(8 * time.Second)
		mu.Lock()
		defer mu.Unlock()
		// 約 140 毫秒後判定沒有回應，其後每 100 毫秒探測一次；全部送出則是 250 包。
		if packets > 70 {
			t.Fatalf("中斷期間仍送出 %d 包聲音", packets)
		}
		if resumed.IsZero() || resumed.Sub(until) > 250*time.Millisecond {
			t.Fatalf("網路恢復後 %v 才有聲音", resumed.Sub(until))
		}
	})
}

// 頻寬不足時，聲音不得加長線路上的排隊。
func TestAudioDoesNotAddToQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var last time.Time
		var silent time.Duration
		host, _ := limitedPeers(t, 60*time.Millisecond, 800_000, func(int, bool) bool { return false }, func(label string, data []byte) {
			if label != AudioChannel || len(data) <= 24 {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			// 接收端的播放佇列約 60 毫秒；間隔更長時會斷音。
			if gap := time.Since(last) - 100*time.Millisecond; !last.IsZero() && gap > 0 {
				silent += gap
			}
			last = time.Now()
		})
		addAudio(t, host)
		stop := startStream(t, host, 4000, 20*time.Millisecond)
		defer stop()
		time.Sleep(60 * time.Second)
		mu.Lock()
		defer mu.Unlock()
		if silent > 300*time.Millisecond {
			t.Fatalf("60 秒內聲音中斷 %v", silent)
		}
	})
}
