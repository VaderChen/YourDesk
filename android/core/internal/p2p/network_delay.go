package p2p

import (
	"sync"
	"time"
)

const (
	networkDelayRefresh = time.Second
	// 往返時間增加不到這麼多時不調整。影響很小，而很慢的線路光是傳送一兩個封包也會慢這麼多。
	networkDelayRise = 100 * time.Millisecond
)

// networkDelay 保留目前路徑最短的往返時間。未確認的資料至少會在途一個往返，
// 判斷是否排隊時必須扣除；只取最低值，自己造成的排隊不會使門檻愈放愈寬。
type networkDelay struct {
	mu      sync.Mutex
	lowest  time.Duration
	current time.Duration // 最近一次量測，可能包含排隊。
	checked time.Time
}

// raise 的 elapsed 是一段資料從送出到獲得確認的時間，0 表示沒有；傳回基準是否改變。連線途中路徑本身可能變長，例如行動網路
// 換手或 VPN 改道；繼續使用原本的最低值，會把還在路上的資料當成排隊，每個往返只送出一片，畫面因此落後數秒。
//
// 送出時前面幾乎沒有未確認的資料，因此不含自己造成的排隊，但可能包含重送；最近一次量測則相反。
// 兩者都變長才是路徑變長，取較短的一個。
func (d *networkDelay) raise(elapsed time.Duration) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	longer := min(elapsed, d.current)
	if d.lowest == 0 || longer < d.lowest+networkDelayRise {
		return false
	}
	d.lowest = longer
	return true
}

// get 至多每秒查詢一次；尚無量測時返回 0。
func (d *networkDelay) get(now time.Time, measure func() time.Duration) time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.checked.IsZero() || now.Sub(d.checked) >= networkDelayRefresh {
		d.checked = now
		if d.current = measure(); d.current > 0 && (d.lowest == 0 || d.current < d.lowest) {
			d.lowest = d.current
		}
	}
	return d.lowest
}

// reset 在改走另一條路徑後呼叫，原本的最低值不再適用。
func (d *networkDelay) reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lowest, d.current, d.checked = 0, 0, time.Time{}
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
