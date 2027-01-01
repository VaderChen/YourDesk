package p2p

import (
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	stallProbeInterval = 100 * time.Millisecond
	// 傳輸層的尾端探測在安靜兩個往返後送出，而任何新資料都會使它重新計時；補送必須更晚，
	// 否則只是單一封包遺失時，反而壓住能補上缺口的探測。
	stallProbeMargin = 20 * time.Millisecond
	// 停滯時較常檢查，網路一恢復就能開始補齊。
	stallWatchInterval = 10 * time.Millisecond
	// 恢復後的最初一個往返，傳輸層每次被喚醒只重送數個封包，再等對端回應。
	// 送出極小的訊息也會喚醒它，因此在補齊之前持續送出，速度約為每秒 4 Mbit。
	stallRefillInterval = 5 * time.Millisecond
	// 每次至少重送一個封包。次數足夠後就停止，否則會使傳輸層的尾端探測一直重新計時。
	stallRefillPiece = 1200
	// 前面未確認的資料不超過此量時，不足以造成明顯的排隊，可用來量測往返時間。往返時間長時，
	// 定期的小訊息會彼此重疊，等不到完全沒有未確認資料的時候。
	stallQuietBytes = 2048
)

// stallProbe 縮短網路短暫中斷後的等待。中斷期間送出的資料全部遺失，傳送也隨之停止，
// 傳輸層只在中斷後第 1、3、7 秒重送；網路提早恢復時，兩端都無從得知。
// 有資料未確認又沒有進展時，定期送出極小的訊息：網路一恢復，對端就會立即回報缺口並開始重送；
// 之後再以同樣的訊息催促傳輸層補齊遺失的資料。
type stallProbe struct {
	mu         sync.Mutex
	timer      *time.Timer
	armed      bool
	sent       uint64 // 需要送達的累計資料量。
	acked      uint64 // 上次檢查時已確認的量。
	progressed time.Time
	probed     time.Time
	stalled    bool // 上次檢查時沒有進展。
	refills    int  // 還要喚醒傳輸層幾次。

	// 停滯時呼叫，stalled 是多久沒有進展；nil 表示不需要。連線建立前設定，之後不變。
	notify func(stalled time.Duration, now time.Time)

	// 量測中的資料，送出時前面幾乎沒有未確認的資料；timed 為零值表示沒有。
	timed   time.Time
	start   uint64
	pending time.Time // 最後一次看到它仍未確認的時間。
}

// add 在每次送出需要送達的資料後呼叫，outstanding 是包括這次在內的未確認量。
func (s *stallProbe) add(size int, outstanding uint64, now time.Time, check func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timed.IsZero() && outstanding <= uint64(size)+stallQuietBytes {
		s.timed, s.pending, s.start = now, now, s.sent
	}
	s.sent += uint64(size)
	if !s.armed {
		s.progressed, s.stalled, s.refills = now, false, 0
		s.arm(stallProbeInterval, check)
	}
}

// confirmed 在量測中的資料開始獲得確認後，傳回往返時間的下限；尚未確認或沒有量測時為 0。
// 兩次檢查可能相隔 0.1 秒，以前一次仍未確認的時間計算，才不會把線路高估得更遠。
func (s *stallProbe) confirmed(acked uint64, now time.Time) time.Duration {
	if s.timed.IsZero() {
		return 0
	}
	if acked <= s.start {
		s.pending = now
		return 0
	}
	elapsed := s.pending.Sub(s.timed)
	s.timed = time.Time{}
	return elapsed
}

func (s *stallProbe) arm(after time.Duration, check func()) {
	s.armed = true
	if s.timer == nil {
		s.timer = time.AfterFunc(after, check)
	} else {
		s.timer.Reset(after)
	}
}

// due 由計時器呼叫，決定是否送出；全部確認後停止計時。量測到往返時間時一併傳回，否則為 0。
func (s *stallProbe) due(buffered func() uint64, now time.Time, interval time.Duration, check func()) (probe bool, roundTrip time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// 送出端先增加未確認量再呼叫 add，並在那裡等待鎖，因此不會在停止計時之後漏掉新的資料。
	outstanding := buffered()
	acked := s.sent - min(s.sent, outstanding)
	roundTrip = s.confirmed(acked, now)
	if acked > s.acked { // 檢查落在送出與 add 之間時會暫時算少，不是進展。
		s.acked, s.progressed = acked, now
		if s.stalled {
			s.stalled, s.refills = false, int(outstanding/stallRefillPiece)+1
		}
	}
	if s.armed = outstanding > 0; !s.armed {
		return false, roundTrip
	}
	stalled := now.Sub(s.progressed)
	if stalled < interval {
		if s.refills == 0 {
			s.arm(stallProbeInterval, check)
			return false, roundTrip
		}
		s.refills--
		s.arm(stallRefillInterval, check)
		return true, roundTrip
	}
	s.stalled, s.refills = true, 0
	s.arm(stallWatchInterval, check)
	if now.Sub(s.probed) < interval {
		return false, roundTrip
	}
	s.probed = now
	return true, roundTrip
}

// idle 傳回多久沒有進展；沒有未確認的資料時為 0。
func (s *stallProbe) idle(now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.armed {
		return 0
	}
	return now.Sub(s.progressed)
}

func (p *Peer) checkStall() {
	select {
	case <-p.done:
		return
	default:
	}
	now := time.Now()
	// 不用傳輸層的平滑往返時間：它把中斷也算進去，而點擊與按鍵的樣本很少，之後很久仍有數秒，等於沒有補送。
	interval := max(stallProbeInterval, 3*p.networkDelay(now)+stallProbeMargin)
	probe, roundTrip := p.stall.due(p.reliableBuffered, now, interval, p.checkStall)
	p.measured(roundTrip)
	if probe {
		p.exposeLoss()
	}
	if p.stall.notify != nil {
		if stalled := p.stall.idle(now); stalled > stallProbeInterval {
			p.stall.notify(stalled, now)
		}
	}
}

// reliableBuffered 是需要送達而尚未確認的資料量，不含聲音。
func (p *Peer) reliableBuffered() (total uint64) {
	p.mu.RLock()
	channels := [...]*webrtc.DataChannel{p.screen, p.control, p.clipboard}
	p.mu.RUnlock()
	for _, dc := range channels {
		total += unacked(dc)
	}
	return total
}

// unacked 是通道尚未獲得確認的位元組。通道關閉後傳輸層不再更新數量，當時的餘額會一直留著，因此不計入。
func unacked(dc *webrtc.DataChannel) uint64 {
	if dc == nil || dc.ReadyState() != webrtc.DataChannelStateOpen {
		return 0
	}
	return dc.BufferedAmount()
}
