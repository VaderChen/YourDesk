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
	// 停滯約一秒時傳輸層已全部重送過一次，之後對端的回報不再觸發重送。中斷前一刻送達的聲音又會使
	// 它把整段中斷算進往返時間，逾時從恢復時重新起算數秒；播放聲音時因此只在這段時間內補送。
	stallProbeAudioLimit = 900 * time.Millisecond
	// 停滯時較常檢查，網路一恢復就能開始補齊。
	stallWatchInterval = 10 * time.Millisecond
	// 恢復後，傳輸層每次被喚醒只重送約兩個封包，再等對端回應；遺失 100 KB 就要數十個往返。
	// 送出極小的訊息也會喚醒它，因此在補齊之前持續送出，速度約為每秒 4 Mbit。
	stallRefillInterval = 5 * time.Millisecond
	// 每次至少重送一個封包。次數足夠後就停止，否則會使傳輸層的尾端探測一直重新計時。
	stallRefillPiece = 1200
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
}

// add 在每次送出需要送達的資料後呼叫。
func (s *stallProbe) add(size int, now time.Time, check func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent += uint64(size)
	if !s.armed {
		s.progressed, s.stalled, s.refills = now, false, 0
		s.arm(stallProbeInterval, check)
	}
}

func (s *stallProbe) arm(after time.Duration, check func()) {
	s.armed = true
	if s.timer == nil {
		s.timer = time.AfterFunc(after, check)
	} else {
		s.timer.Reset(after)
	}
}

// due 由計時器呼叫，決定是否送出；全部確認後停止計時。limit 不為零時，停滯超過此時間就不再補送。
func (s *stallProbe) due(buffered func() uint64, now time.Time, interval, limit time.Duration, check func()) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	// 送出端先增加未確認量再呼叫 add，並在那裡等待鎖，因此不會在停止計時之後漏掉新的資料。
	outstanding := buffered()
	if acked := s.sent - min(s.sent, outstanding); acked != s.acked {
		s.acked, s.progressed = acked, now
		if s.stalled {
			s.stalled, s.refills = false, int(outstanding/stallRefillPiece)+1
		}
	}
	if s.armed = outstanding > 0; !s.armed {
		return false
	}
	stalled := now.Sub(s.progressed)
	if stalled < interval {
		if s.refills == 0 {
			s.arm(stallProbeInterval, check)
			return false
		}
		s.refills--
		s.arm(stallRefillInterval, check)
		return true
	}
	s.stalled, s.refills = true, 0
	s.arm(stallWatchInterval, check)
	if now.Sub(s.probed) < interval || limit > 0 && stalled >= limit {
		return false
	}
	s.probed = now
	return true
}

func (p *Peer) checkStall() {
	select {
	case <-p.done:
		return
	default:
	}
	now, limit := time.Now(), time.Duration(0)
	if p.audioPlaying(now) {
		limit = stallProbeAudioLimit
	}
	// 不用傳輸層的平滑往返時間：它把中斷也算進去，而點擊與按鍵的樣本很少，之後很久仍有數秒，等於沒有補送。
	interval := max(stallProbeInterval, 3*p.networkDelay(now)+stallProbeMargin)
	if p.stall.due(p.reliableBuffered, now, interval, limit, p.checkStall) {
		p.exposeLoss()
	}
}

// reliableBuffered 是需要送達而尚未確認的資料量，不含聲音。
func (p *Peer) reliableBuffered() (total uint64) {
	p.mu.RLock()
	channels := [...]*webrtc.DataChannel{p.screen, p.control, p.clipboard}
	p.mu.RUnlock()
	for _, dc := range channels {
		if dc != nil {
			total += dc.BufferedAmount()
		}
	}
	return total
}
