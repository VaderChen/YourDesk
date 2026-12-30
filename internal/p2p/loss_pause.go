package p2p

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

// 傳輸層只會提早重送一次；重送的封包再遺失就要等至少一秒的逾時，期間依序送達的後續影格全部卡住。
// 它另有尾端探測：安靜約兩個往返後就重送最後一筆未確認的資料，不限次數；但串流每隔數十毫秒就送出
// 新資料，一直重新計時而輪不到。發現這種缺口時暫停影像，讓探測補上；後續影格本來就要等待缺口。
const (
	// 發現缺口後，第一次重送約在一又四分之一個往返內獲得確認；再加此值仍未補上，就視為重送也遺失。
	lossGrace  = 20 * time.Millisecond
	lossMargin = 10 * time.Millisecond
	// 往返時間更長時，偵測與探測合計已接近傳輸層的逾時，暫停沒有好處。
	lossMaxDelay = 130 * time.Millisecond
	// 探測本身需要兩個往返，加上送達與確認；再久沒有進展就恢復傳送，稍後再試。
	lossWaitMargin   = 30 * time.Millisecond
	lossPollInterval = 2 * time.Millisecond
	// 聲音封包也會使探測重新計時，暫停期間先保留，缺口補上後再一起送。接收端的播放佇列約 160 毫秒，
	// 往返時間更長時會明顯斷音，因此有聲音時不暫停。
	lossAudioDelay = 30 * time.Millisecond
	lossAudioHeld  = 8
	// 超過此時間沒有新訊息的通道，不會再有剛送達而尚未取走的資料。
	arrivalRecent = 500 * time.Millisecond
)

// arrivals 記錄影像以外各通道最近送出的訊息大小。接收端在程式取走資料之前就送出確認，
// 剛收齊的訊息當時仍占用接收視窗；貼上檔案時幾乎每次確認都是如此，沒有扣除就會誤判為缺口。
type arrivals struct {
	mu       sync.Mutex
	channels map[string]arrival
}

type arrival struct {
	size int // 這段時間內最大的一筆。
	at   time.Time
}

func (a *arrivals) add(channel string, size int, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.channels == nil {
		a.channels = make(map[string]arrival, 3)
	}
	if last := a.channels[channel]; now.Sub(last.at) < arrivalRecent {
		size = max(size, last.size)
	}
	a.channels[channel] = arrival{size, now}
}

func (a *arrivals) total(now time.Time) (total uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, last := range a.channels {
		if now.Sub(last.at) < arrivalRecent {
			total += uint64(last.size)
		}
	}
	return total
}

// lossPause 找出重送後仍未補上的缺口。接收端會從接收視窗扣除已收到但因缺口而無法依序交付的資料，
// 所以視窗減少的量就是在途與卡住的資料；只有依序交付才會使它回升。只由影像的傳送工作者使用。
type lossPause struct {
	window uint64    // 沒有資料占用時的接收視窗。
	used   uint64    // 上次檢查時減少的量。
	since  time.Time // 開始有資料卡住的時間；其後 used 未曾減少。
	last   time.Time // 上次送出影像的時間。
	// overdue 表示上次檢查時，缺口在第一次重送後仍未補上。
	overdue bool
}

// stuck 在送出前呼叫。window 是目前的接收視窗，buffered 是影像的未確認量，others 是其他通道在途與剛送達的量，
// partial 是接收端尚未取走的分片，沒有缺口也會占用視窗。
func (l *lossPause) stuck(window, buffered, partial, others uint64, now time.Time, delay time.Duration) bool {
	l.window = max(l.window, window)
	used := l.window - window
	used -= min(used, others)
	progressed := used < l.used
	l.used = used
	blocked := used > buffered+partial // 未確認量涵蓋所有在途資料，超出的部分必定是卡住的。
	if progressed {
		l.since = time.Time{}
	}
	if blocked && l.since.IsZero() {
		l.since = now
	}
	l.overdue = blocked && delay > 0 && now.Sub(l.since) >= delay*5/4+lossGrace
	// 最後一次確認約在送出後一個往返收到，探測再晚兩個往返；若已經過這麼久，探測早已送出，
	// 需要新的資料才會再次探測，不可暫停。
	return l.overdue && delay <= lossMaxDelay && now.Sub(l.last) < 3*delay+lossMargin
}

// waitLossRecovery 在缺口補上之前不送出新的影像。
func (p *Peer) waitLossRecovery(ctx context.Context, dc *webrtc.DataChannel) error {
	defer func() { p.lossPause.last = time.Now() }()
	p.mu.RLock()
	channels := []*webrtc.DataChannel{p.audio, p.control, p.clipboard}
	p.mu.RUnlock()
	// 先讀未確認量再讀視窗；其間收到的確認只會使卡住的量偏低，不會誤判。
	lowest, others := dc.BufferedAmount(), uint64(0)
	for _, other := range channels {
		if other != nil {
			others += other.BufferedAmount()
		}
	}
	stats, now := p.rtc().SCTP().Stats(), time.Now()
	others += p.arrivals.total(now)
	delay := time.Duration(stats.SmoothedRoundTripTime * float64(time.Second))
	stuck := p.lossPause.stuck(uint64(stats.ReceiverWindow), lowest, p.screenQueue.partial(lowest), others, now, delay)
	if p.lossPause.overdue {
		p.screenPacer.lost(now)
	}
	if !stuck {
		return nil
	}
	if delay > lossAudioDelay && p.audioPlaying(now) {
		return nil
	}
	p.holdAudio(now.Add(3*delay + lossWaitMargin))
	defer p.holdAudio(time.Time{})
	ticker := time.NewTicker(lossPollInterval)
	defer ticker.Stop()
	for progressed := now; lowest > 0 && now.Sub(progressed) < 3*delay+lossWaitMargin; {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.Done():
			return errors.New("連線已結束")
		case now = <-ticker.C:
		}
		if buffered := dc.BufferedAmount(); buffered < lowest {
			lowest, progressed = buffered, now
		}
	}
	return nil
}
