package p2p

import (
	"encoding/binary"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestScreenPacerCredit(t *testing.T) {
	const cost = 20 * time.Millisecond
	start := time.Unix(100, 0)
	var s screenPacer
	now, sent := start, time.Duration(0)
	for range 500 {
		wait, early := s.take(cost, now)
		if wait > cost {
			t.Fatal("比平均速度更慢", wait)
		}
		if !early {
			now = now.Add(wait)
		}
		if sent += cost; sent > now.Sub(start)+screenCredit {
			t.Fatalf("%v 內送出 %v 的資料", now.Sub(start), sent)
		}
	}
	if elapsed := now.Sub(start); elapsed > sent {
		t.Fatal("沒有用到額度", elapsed, sent)
	}
	now = now.Add(cost * 5)
	early := 0
	for range 20 {
		if _, ok := s.take(cost, now); ok {
			early++
		}
	}
	if early != 5 {
		t.Fatal("閒置累積的額度不正確", early)
	}
}

func TestScreenBurstWindow(t *testing.T) {
	const piece, delay = screenBurstPiece, 20 * time.Millisecond
	start := time.Unix(100, 0)
	fill := func(s *screenPacer, now time.Time) (sent int) {
		for s.ready(piece, sent*piece, false, now, delay) {
			sent++
			now = now.Add(delay) // 只測未確認量，不受分散時間影響。
		}
		return sent
	}
	var s screenPacer
	if s.ready(piece, 0, true, start, delay) {
		t.Fatal("線路已滿仍提早送出")
	}
	if !s.ready(piece, 0, false, start, delay) || s.ready(piece, piece, false, start, delay) {
		t.Fatal("沒有將分片分散在往返時間內")
	}
	if !s.ready(piece, piece, false, start.Add(delay/2), delay) || s.ready(piece, 2*piece, false, start.Add(delay), delay) {
		t.Fatal("開始時應只有兩片未確認")
	}
	// 只送小影格時無從得知線路能否負荷。
	for i := range 100 {
		s.ready(3000, 0, false, start.Add(time.Duration(i+2)*delay), delay)
	}
	if s.window != screenBurstMin {
		t.Fatal("只送小影格卻放寬", s.window)
	}
	now := start.Add(time.Minute)
	if n := fill(&s, now); n != screenBurstMax/piece {
		t.Fatal("沒有放寬到上限", n)
	}
	if s.ready(piece, 0, true, now, delay); s.window != screenBurstMin {
		t.Fatal("線路已滿後沒有回到開始的大小", s.window)
	}
}

func TestScreenBurstStopsAfterLoss(t *testing.T) {
	const delay = 5 * time.Millisecond
	now := time.Unix(100, 0)
	var s screenPacer
	early := func() bool { return s.ready(1000, 0, false, now, delay) }
	s.lost(now)
	if !early() {
		t.Fatal("與提早送出無關的遺失不應影響速度")
	}
	now = now.Add(2 * screenBurstBlame)
	s.lost(now)
	if !early() {
		t.Fatal("提早送出很久之後的遺失不應影響速度")
	}
	for _, hold := range []time.Duration{screenHoldMin, 2 * screenHoldMin, 4 * screenHoldMin} {
		s.lost(now)
		s.lost(now.Add(delay)) // 同一次遺失會連續回報。
		if now = now.Add(hold - time.Second); early() {
			t.Fatal("遺失後仍提早送出", hold)
		}
		if now = now.Add(time.Second); !early() {
			t.Fatal("沒有再次嘗試", hold)
		}
	}
	now = now.Add(5 * screenHoldMin)
	early()
	s.lost(now)
	if s.hold != screenHoldMin {
		t.Fatal("正常使用一段時間後仍停用太久", s.hold)
	}
}

// 整張更新的畫面在快的網路應立即送達；直接丟棄超速封包的線路最多受影響一次，之後不比逐片等待慢。
func TestLargeFrameArrivesPromptly(t *testing.T) {
	const size, limit, frames = 600 * 1024, 12_000_000, 6
	paced := time.Duration(size * 8 * int(time.Second) / limit)
	once := func(w []time.Duration, dropped int) bool {
		// 通常一張就知道線路負荷不了；剛好很快補齊時看不出來，要再一兩張才恢復平時的速度。
		return dropped > 0 && slices.Max(w) < 4*time.Second && w[frames-1] < paced*11/10
	}
	for name, test := range map[string]struct {
		delay   time.Duration
		allowed float64 // 線路每秒可通過的位元組；0 表示不限。
		buffer  float64 // 可以短暫超過的位元組。
		check   func(waits []time.Duration, dropped int) bool
	}{
		"快的網路":     {5 * time.Millisecond, 0, 0, func(w []time.Duration, _ int) bool { return w[0] < paced*3/4 && w[frames-1] < paced/4 }},
		"丟棄超速的封包":  {5 * time.Millisecond, 20e6 / 8, 50_000, once},
		"尾端整段遭到丟棄": {500 * time.Microsecond, 20e6 / 8, 100_000, once}, // 全部送完後才發現，沒有缺口可以判斷。
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				var level float64
				var leveled time.Time
				var dropped int
				var assembler frameAssembler
				arrived := make(chan uint32, frames)
				host, _ := delayedPeers(t, test.delay, func(size int, fromHost bool) bool {
					if !fromHost || test.allowed == 0 {
						return false
					}
					mu.Lock()
					defer mu.Unlock()
					level, leveled = max(0, level-time.Since(leveled).Seconds()*test.allowed), time.Now()
					if level+float64(size) > test.buffer {
						dropped++
						return true
					}
					level += float64(size)
					return false
				}, func(label string, data []byte) {
					if f, ok := assembler.add(data); ok {
						arrived <- binary.BigEndian.Uint32(f.JPEG)
					}
				})
				var waits []time.Duration
				for i := range frames {
					time.Sleep(5 * time.Second)
					data := make([]byte, size)
					binary.BigEndian.PutUint32(data, uint32(i))
					start := time.Now()
					if err := host.SendFrameLimited(t.Context(), Frame{Sequence: uint64(i + 1), Width: 1, Height: 1, JPEG: data}, func() int { return limit }); err != nil {
						t.Fatal(err)
					}
					select {
					case got := <-arrived:
						if got != uint32(i) {
							t.Fatal("影格順序錯誤", got, i)
						}
						waits = append(waits, time.Since(start))
					case <-time.After(20 * time.Second):
						t.Fatal("影格未送達", i)
					}
				}
				if !test.check(waits, dropped) {
					t.Fatalf("送達時間 %v，遺失 %d 個封包", waits, dropped)
				}
				t.Logf("送達時間 %v，遺失 %d 個封包", waits, dropped)
			})
		})
	}
}
