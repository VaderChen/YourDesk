package p2p

import (
	"sync"
	"time"
)

const networkDelayRefresh = time.Second

// networkDelay 保留連線期間最短的往返時間。未確認的資料至少會在途一個往返，
// 判斷是否排隊時必須扣除；只取最低值，自己造成的排隊不會使門檻愈放愈寬。
type networkDelay struct {
	mu      sync.Mutex
	lowest  time.Duration
	checked time.Time
}

// get 至多每秒查詢一次；尚無量測時返回 0。
func (d *networkDelay) get(now time.Time, measure func() time.Duration) time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.checked.IsZero() || now.Sub(d.checked) >= networkDelayRefresh {
		d.checked = now
		if current := measure(); current > 0 && (d.lowest == 0 || current < d.lowest) {
			d.lowest = current
		}
	}
	return d.lowest
}

// reset 在改走另一條路徑後呼叫，原本的最低值不再適用。
func (d *networkDelay) reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lowest, d.checked = 0, time.Time{}
}

func (p *Peer) networkDelay(now time.Time) time.Duration {
	return p.pathDelay.get(now, func() time.Duration {
		pc := p.rtc()
		if pc == nil || pc.SCTP() == nil {
			return 0
		}
		stats, ok := pc.SCTP().Transport().ICETransport().GetSelectedCandidatePairStats()
		if !ok {
			return 0
		}
		return time.Duration(stats.CurrentRoundTripTime * float64(time.Second))
	})
}
