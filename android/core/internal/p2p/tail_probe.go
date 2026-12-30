package p2p

import (
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

// 至少大於每秒 60 次的滑鼠移動間隔，連續操作期間不另外送出。
const (
	tailProbeDelay   = 20 * time.Millisecond
	tailProbeSpacing = 5 * time.Millisecond

	// 串流每隔固定時間送出一張影格，下一張就能使接收端發現缺口。逐張補送使封包數增加約
	// 一成至一倍，只讓小影格的單一掉包早約 12 毫秒恢復，明顯的延遲並未減少。
	steadyMinGap = 5 * time.Millisecond  // 更短的間隔屬於同一批資料。
	steadyMaxGap = 70 * time.Millisecond // 約每秒 15 次；更慢時補送仍可明顯縮短等待。
	steadyCount  = 4                     // 按鍵的按下與放開不會連續這麼多次。
)

// tailProbe 縮短最後一包遺失時的等待。後面沒有其他資料時，接收端無從發現缺口，
// 傳輸層要等逾時才重送；稍後補送一個極小的訊息，接收端會立即回報缺口。
//
// 訊息走聲音通道：不重傳、不保證順序，不會延誤其他資料；各版本都會略過
// 過短的聲音。只影響重送時機，本身遺失時仍由傳輸層的逾時處理。
type tailProbe struct {
	mu    sync.Mutex
	timer *time.Timer
	armed bool
	last  time.Time // 最近一次送出需要送達的資料。

	steady int           // 連續幾次以相近的間隔送出。
	gap    time.Duration // 這段期間較長的間隔。
}

// observe 記錄送出間隔，辨識規律的連續傳送。
func (t *tailProbe) observe(gap time.Duration) {
	switch {
	case gap < steadyMinGap:
	case gap > steadyMaxGap:
		t.steady, t.gap = 0, 0
	default:
		t.steady = min(t.steady+1, steadyCount)
		t.gap = max(gap, t.gap*7/8)
	}
}

// quiet 是視為沒有後續資料的時間。連續傳送期間須超過平常的間隔，停下來才補送。
func (t *tailProbe) quiet(delay time.Duration) time.Duration {
	if t.steady < steadyCount {
		return delay
	}
	return max(delay, t.gap*3/2)
}

// sent 在每次送出後呼叫。聲音本身也能使接收端發現缺口，但間隔太短時不一定
// 足以判定遺失，因此只在已超過等待時間時取代補送。
func (t *tailProbe) sent(audio bool, now time.Time, delay time.Duration, fire func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if audio {
		if t.armed && now.Sub(t.last) >= t.quiet(delay) {
			t.armed = false
			t.timer.Stop()
		}
		return
	}
	t.observe(now.Sub(t.last))
	t.last = now
	if t.armed {
		return
	}
	t.armed = true
	delay = t.quiet(delay)
	if t.timer == nil {
		t.timer = time.AfterFunc(delay, fire)
	} else {
		t.timer.Reset(delay)
	}
}

// due 回報現在是否應補送；期間又有新資料時改為重新計時。
func (t *tailProbe) due(now time.Time, delay time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.armed {
		return false
	}
	if wait := t.quiet(delay) - now.Sub(t.last); wait > 0 {
		t.timer.Reset(wait)
		return false
	}
	t.armed = false
	return true
}

func (p *Peer) tailProbeDelay(now time.Time) time.Duration {
	// 傳輸層容許約四分之一往返時間的亂序，收到重複資料後還會放寬；補送太早不會被視為遺失。
	return max(tailProbeDelay, p.networkDelay(now)/2+5*time.Millisecond)
}

func (p *Peer) sendTailProbe() {
	if p.tail.due(time.Now(), p.tailProbeDelay(time.Now())) {
		p.exposeLoss()
	}
}

// exposeLoss 送出極小的訊息，使對端立即回報先前遺失的資料。
func (p *Peer) exposeLoss() {
	p.mu.RLock()
	dc, closed := p.audio, p.closed
	p.mu.RUnlock()
	if closed || dc == nil || dc.ReadyState() != webrtc.DataChannelStateOpen {
		return
	}
	for i := range tailProbes {
		if i > 0 {
			time.Sleep(tailProbeSpacing) // 避免併入同一個封包，只算一次缺口回報。
		}
		if dc.Send([]byte{0}) != nil {
			return
		}
	}
}
