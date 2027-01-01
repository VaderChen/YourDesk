package p2p

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
)

// 畫面需要的流量超過線路時，傳輸層仍至少允許 64 KB 同時在途；慢速線路容納不下就整批掉封包，重送的也遺失，
// 畫面要等一秒以上的逾時。佇列較長的線路不會掉封包，但延遲會一直累積到上限。因此依對端確認的速度推算
// 線路每個往返能送多少，看到排隊時只讓這麼多資料在途。剪貼簿走同一條傳輸，貼上檔案時也要計入。
const (
	// 每隔這麼久捨棄較舊的速度，頻寬改變後才會跟上。
	screenLinkRate = 500 * time.Millisecond
	// 往返時間也定期重新量測；連線期間的最低值可能早已不適用。
	screenLinkDelay = 2 * time.Second
	// 補償確認時間的量測誤差；沒有餘裕時，速度估計會愈來愈低。更多則會使佇列較短的線路溢出。
	screenLinkMargin = 2 * time.Millisecond
	// 量測往返時間之前先讓佇列排空一些，否則量到的包含自己造成的排隊，會一次比一次長。
	screenLinkDrain = 0.8
	// 影像用滿線路時，剪貼簿可以使用的比例；兩者相加才不會使佇列溢出。
	screenLinkPaste = 0.25
	// 受限而沒有排隊時，每個往返多放這麼多。
	screenLinkProbe = screenBurstPiece / 4
	// 兩次檢查相隔超過此時間時，不知道實際何時獲得確認。
	screenLinkGap = 10 * time.Millisecond
)

type linkMark struct {
	start, end uint64 // 這一片在累計位元組中的起點與終點。
	delivered  uint64 // 送出時影像與剪貼簿合計已獲得確認的位元組。
	at         time.Time
	clear      bool      // 送出時前面沒有排隊。
	started    bool      // 對端已確認這一片的開頭。
	entered    time.Time // 進入傳輸層視窗的時間；在那之前留在本機等待，不代表線路在排隊。
}

// screenLink 依影像分片的確認時間估計線路的速度與目前的往返時間。
type screenLink struct {
	mu       sync.Mutex
	sent     uint64
	pasted   atomic.Uint64 // 剪貼簿累計送出的位元組。
	marks    []linkMark
	observed time.Time

	full     bool             // 線路已滿；沒有時不限制。
	limited  time.Time        // 上次因達到上限而等待。
	limit    float64          // 當時的上限。
	rates    [2]float64       // 前一段與這一段時間內最快的速度，每秒位元組。
	delays   [2]time.Duration // 前一段與這一段時間內最短的往返時間。
	rateAt   time.Time
	delayAt  time.Time
	drainage time.Time // 上次排空的時間。
	queued   time.Time // 上次看到排隊的時間。
	queuing  time.Time // 這次排隊從何時持續到現在；沒有排隊時為零值。
	clear    bool      // 上次允許送出時，前面沒有排隊。
	extra    float64   // 受限期間沒有看到排隊時，另外多放的量。
	probedAt time.Time // 上次增加 extra 的時間。
}

// buffered 與 pasting 是影像與剪貼簿目前的未確認量，window 是傳輸層目前允許的在途量。
func (l *screenLink) add(size int, buffered, pasting, window uint64, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.marks) == 0 {
		l.observed = now
	}
	start := l.sent
	l.sent += uint64(size)
	l.marks = append(l.marks, linkMark{start: start, end: l.sent, delivered: l.delivered(buffered, pasting), at: now, clear: l.clear})
	l.enter(buffered, pasting, window, now)
}

// enter 記錄剛進入傳輸層視窗的分片。視窗需要數個往返才會放大，剛連線或往返時間長時會先留在本機。
func (l *screenLink) enter(buffered, pasting, window uint64, now time.Time) {
	limit := l.sent - min(l.sent, buffered) + window - min(window, pasting)
	for i := range l.marks {
		if m := &l.marks[i]; m.entered.IsZero() {
			if m.end > limit {
				return
			}
			m.entered = now
		}
	}
}

func (l *screenLink) delivered(buffered, pasting uint64) uint64 {
	pasted := l.pasted.Load()
	return l.sent - min(l.sent, buffered) + pasted - min(pasted, pasting)
}

// reset 在改走另一條路徑後呼叫。
func (l *screenLink) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.full, l.extra, l.rates, l.delays, l.queuing = false, 0, [2]float64{}, [2]time.Duration{}, time.Time{}
	l.marks = l.marks[:0] // 在舊路徑送出的資料不能用來估計新路徑。
}

// allows 回報能否再送一片影像；不能時，另傳回影像的未確認量降到多少需要再檢查一次。
// lowest 是連線期間最短的往返時間，尚無量測時為 0。
func (l *screenLink) allows(buffered, pasting, window uint64, lowest time.Duration, now time.Time) (ok bool, wake uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.enter(buffered, pasting, window, now)
	l.observe(buffered, pasting, lowest, now)
	rate := max(l.rates[0], l.rates[1])
	l.clear = buffered == 0 || float64(buffered+pasting) <= rate*(lowest+screenLinkMargin).Seconds()
	if buffered == 0 || !l.full || rate == 0 {
		return true, 0
	}
	limit := rate*(l.delay(lowest)+screenLinkMargin).Seconds() + l.extra
	drain := now.Sub(l.drainage) >= screenLinkDelay
	if drain {
		limit = (limit - l.extra) * screenLinkDrain // 多放的量也要排空，否則往返時間會一次比一次長。
	}
	if float64(buffered+pasting) <= limit {
		if drain {
			l.drainage = now
		}
		return true, 0
	}
	l.limited, l.limit = now, limit
	// 每一片開始與完成確認時也要檢查，才能準確得知時間。
	wake = uint64(max(0, limit-float64(pasting)))
	if len(l.marks) > 0 {
		next := l.sent - l.marks[0].end
		if !l.marks[0].started {
			next = l.sent - l.marks[0].start - 1
		}
		wake = max(wake, next)
	}
	return false, min(wake, buffered-1)
}

func (l *screenLink) observe(buffered, pasting uint64, lowest time.Duration, now time.Time) {
	confirmed, delivered := l.sent-min(l.sent, buffered), l.delivered(buffered, pasting)
	accurate := now.Sub(l.observed) <= screenLinkGap
	l.observed = now
	for i := range l.marks {
		m := &l.marks[i]
		if m.started || confirmed <= m.start {
			continue
		}
		m.started = true
		if !accurate {
			continue
		}
		if now.Sub(l.delayAt) >= screenLinkDelay {
			l.delays, l.delayAt = [2]time.Duration{l.delays[1], 0}, now
		}
		// 還沒有往返時間時，已經在排隊的不算，否則會把自己造成的排隊當成往返時間；在此之前先用最短的往返時間，
		// 很快就會等到沒有排隊的時候。
		if elapsed := now.Sub(m.at); l.delays[1] != 0 && elapsed < l.delays[1] || l.delays[1] == 0 && (m.clear || l.delays[0] != 0) {
			l.delays[1] = elapsed
		}
		// 受限時每個往返只送出這麼多，量到的速度也就只有這麼多；線路恢復後要多送才看得出來。開頭很快獲得確認，
		// 表示前面沒有排隊，每個往返就多放一些；開始排隊就逐步收回，不會使佇列短的線路溢出。還在本機等待
		// 傳輸層視窗的不算：真正的限制是視窗，多放看不出影響，會累積到視窗放大時才一次溢出。定期排空也會
		// 短暫受限，因此多放的量不超過這一片送出後實際在途的量，否則線路一直很快時會無止境增加。
		if waited, ok := m.waited(now); ok && waited <= l.delay(lowest)+screenLinkMargin && l.limited.After(m.at) && m.entered.Equal(m.at) &&
			now.Sub(l.queued) >= screenLinkRate && now.Sub(l.probedAt) >= l.delay(lowest) && l.extra < float64(l.sent-m.start) {
			l.extra, l.probedAt = l.extra+screenLinkProbe, now
		} else if ok && waited > l.delay(lowest)+2*screenLinkMargin {
			l.extra = max(0, l.extra-screenLinkProbe)
		}
	}
	n := 0
	for ; n < len(l.marks) && l.marks[n].end <= confirmed; n++ {
		m := l.marks[n]
		elapsed := now.Sub(m.at)
		if elapsed <= 0 {
			continue
		}
		waited, ok := m.waited(now)
		slow := waited > l.delay(lowest)+screenBurstDelay
		if ok && !slow {
			l.queuing = time.Time{}
		}
		// 沒有用滿線路時量到的速度偏低，不能取代先前的值。線路變慢後，依舊速度推算的上限可能高到不會受限，
		// 因此持續排隊也視為用滿；偶爾一次可能只是抖動，不算。
		queuing := !l.queuing.IsZero() && now.Sub(l.queuing) >= screenLinkRate
		// 受限卻一直沒有排隊，量到的只是自己放出的量，不是線路的速度。
		spare := l.extra > 0 && now.Sub(l.queued) >= screenLinkDelay
		if (queuing || !spare && l.limited.After(m.at)) && now.Sub(l.rateAt) >= screenLinkRate {
			if queuing && l.rates[1] < l.rates[0]/2 { // 依過高的速度送出時一直在排隊，那段期間的往返時間也不可信。
				l.delays = [2]time.Duration{}
				for i := range l.marks {
					l.marks[i].clear = false
				}
			}
			l.rates, l.rateAt = [2]float64{l.rates[1], 0}, now
		}
		l.rates[1] = max(l.rates[1], float64(delivered-min(delivered, m.delivered))/elapsed.Seconds())
		if accurate && ok {
			// 較快的線路受到限制後，每一片很快就獲得確認；從送出到確認都沒有受限，才表示線路有餘裕。
			if slow || !l.limited.After(m.at) {
				l.full, l.extra = slow, 0
			}
			if slow {
				l.queued = now
			}
		}
	}
	l.marks = l.marks[:copy(l.marks, l.marks[n:])]
	// 沒有等待時不會頻繁檢查，改由仍未確認的分片判斷。
	for _, m := range l.marks {
		if waited, ok := m.waited(now); ok {
			if waited > l.delay(lowest)+screenBurstDelay {
				l.full, l.queued = true, now
				if l.queuing.IsZero() {
					l.queuing = now
				}
			}
			break
		}
	}
}

// pasteLimit 回報影像用滿線路時，剪貼簿最多可以有多少資料在途；沒有用滿時為 0，不需要限制。
func (l *screenLink) pasteLimit(now time.Time) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.full || now.Sub(l.limited) >= screenLinkRate {
		return 0
	}
	return max(1, int(l.limit*screenLinkPaste))
}

// waited 是在線路上等待確認的時間；小影格很快就送完，看不出線路是否已滿，因此不計。
func (m linkMark) waited(now time.Time) (elapsed time.Duration, ok bool) {
	return now.Sub(m.entered), m.end-m.start >= screenBurstPiece/2 && !m.entered.IsZero()
}

func (l *screenLink) delay(lowest time.Duration) time.Duration {
	shortest := l.delays[1]
	if shortest == 0 || l.delays[0] != 0 && l.delays[0] < shortest {
		shortest = l.delays[0]
	}
	return max(lowest, shortest)
}

// measured 以量測到的往返時間更新基準，0 表示沒有。基準過低時誤以為線路已滿，量到的只是自己放出的速度，
// 因此一併捨棄；否則要再過十幾秒才會放寬。
func (p *Peer) measured(roundTrip time.Duration) {
	if p.pathDelay.raise(roundTrip) {
		p.screenLink.reset()
	}
}

// screenLinkWritable 回報線路能否再容納一片；不能時，screenWake 會在需要再次檢查時收到通知。
func (p *Peer) screenLinkWritable(dc *webrtc.DataChannel) bool {
	for {
		now := time.Now()
		window := uint64(p.rtc().SCTP().Stats().CongestionWindow)
		ok, wake := p.screenLink.allows(dc.BufferedAmount(), p.pasting(), window, p.networkDelay(now), now)
		if ok {
			return true
		}
		p.screenWakeOnce.Do(func() {
			p.screenWake = make(chan struct{}, 1)
			dc.OnBufferedAmountLow(func() {
				select {
				case p.screenWake <- struct{}{}:
				default:
				}
			})
		})
		dc.SetBufferedAmountLowThreshold(wake)
		if dc.BufferedAmount() > wake {
			return false
		}
		// 設定之前就已確認，不會再有通知。
	}
}

// pasting 是剪貼簿通道尚未獲得確認的位元組。
func (p *Peer) pasting() uint64 {
	p.mu.RLock()
	dc := p.clipboard
	p.mu.RUnlock()
	return unacked(dc)
}
