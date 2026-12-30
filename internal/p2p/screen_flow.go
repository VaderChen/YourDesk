package p2p

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

// 影像採有序、有限時間重傳：後續影格依賴前一張，遺失單一封包就作廢整張
// 只會迫使來源重送更大的關鍵影格。超過期限仍由 SCTP 放棄，再走關鍵影格恢復。
const screenRetransmitLimit = 1000 // 毫秒

const (
	// 最舊的未確認分片超過此時間就先暫停，不讓延遲累積在 SCTP 佇列。
	screenQueueDelay = 250 * time.Millisecond
	// 往返時間較長時，尚在途中的資料不算排隊；門檻至少比往返時間多這麼久。
	screenQueueMargin = 150 * time.Millisecond
	// 持續這段時間沒有任何進展才放棄本張並重建參考影格；頻寬不足但仍在排空時繼續等待。
	screenStallLimit   = 2 * time.Second
	screenPollInterval = 5 * time.Millisecond
)

// 影像改為重傳後，SCTP 預設會因零星丟包把速率壓到單一封包重新成長。
// 最小視窗只保留 64 KiB 在途資料，實際排隊仍由 screenQueueDelay 限制。
const (
	sctpMinWindow        = 64 * 1024
	sctpFastRetransmit   = 16 * 1024
	sctpWindowGrowthStep = 4 * 1200
)

func tuneSCTP(settings *webrtc.SettingEngine) {
	settings.SetSCTPRTOMax(retransmitTimeoutLimit)
	settings.SetSCTPMinCwnd(sctpMinWindow)
	settings.SetSCTPFastRtxWnd(sctpFastRetransmit)
	settings.SetSCTPCwndCAStep(sctpWindowGrowthStep)
}

func screenChannelOptions() *webrtc.DataChannelInit {
	return &webrtc.DataChannelInit{Ordered: boolPtr(true), MaxPacketLifeTime: uint16Ptr(screenRetransmitLimit)}
}

type screenMark struct {
	end uint64 // 送出此分片後的累計位元組。
	at  time.Time
}

// screenQueue 以累計送出量與 SCTP 未確認量推算最舊分片的等待時間。
type screenQueue struct {
	mu    sync.Mutex
	sent  uint64
	start uint64 // 最近一個完整確認的分片，在累計位元組中的起點與終點。
	acked uint64
	marks []screenMark
}

func (q *screenQueue) add(size int, buffered uint64, now time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.sent += uint64(size)
	q.marks = append(q.marks, screenMark{q.sent, now})
	q.prune(buffered)
}

func (q *screenQueue) delay(buffered uint64, now time.Time) time.Duration {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.prune(buffered)
	if len(q.marks) == 0 {
		return 0
	}
	return now.Sub(q.marks[0].at)
}

// partial 是最近獲得確認的分片已送達的部分。分片收齊並取走之前暫存在接收端，
// 而確認在取走之前就送出，所以剛收齊的分片也包括在內。
func (q *screenQueue) partial(buffered uint64) uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.prune(buffered)
	if acknowledged := q.sent - min(q.sent, buffered); acknowledged > q.acked {
		return acknowledged - q.acked
	}
	return q.acked - q.start
}

func (q *screenQueue) prune(buffered uint64) {
	acknowledged := q.sent - min(q.sent, buffered)
	n := 0
	for n < len(q.marks) && q.marks[n].end <= acknowledged {
		n++
	}
	if n > 0 {
		q.start, q.acked = q.acked, q.marks[n-1].end
		if n > 1 {
			q.start = q.marks[n-2].end
		}
	}
	// 往前搬移而非切片前移，讓底層陣列維持有界並可重用。
	q.marks = q.marks[:copy(q.marks, q.marks[n:])]
}

func (p *Peer) screenWritable(dc *webrtc.DataChannel) bool {
	buffered, now := dc.BufferedAmount(), time.Now()
	limit := max(screenQueueDelay, p.networkDelay(now)+screenQueueMargin)
	return !p.controlBackpressure() && buffered <= maxScreenBuffer && p.screenQueue.delay(buffered, now) < limit
}

// WaitScreen 等到影像通道可以傳送；連線先結束時回傳 io.EOF。通道要經過數次網路來回才會開啟，
// 在那之前編碼的影格只會被捨棄。它比 Opened 早約一次來回，因為不必等對端確認。
func (p *Peer) WaitScreen(ctx context.Context) error {
	ticker := time.NewTicker(10 * time.Millisecond) // 使用者正在等待，且只在連線建立期間執行。
	defer ticker.Stop()
	for {
		p.mu.RLock()
		dc := p.screen
		p.mu.RUnlock()
		if dc != nil && dc.ReadyState() == webrtc.DataChannelStateOpen {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.Done():
			return io.EOF
		case <-ticker.C:
		}
	}
}

// waitScreenWritable 在分片之間等待佇列排空。影格一旦編碼就會成為後續影格的
// 參考，短暫壅塞時等待比捨棄便宜；上游因此反壓，改為略過尚未編碼的畫面。
func (p *Peer) waitScreenWritable(ctx context.Context, dc *webrtc.DataChannel) error {
	var ticker *time.Ticker
	stalled := false
	lowest, progressed := dc.BufferedAmount(), time.Now()
	for {
		if dc.ReadyState() != webrtc.DataChannelStateOpen {
			return ErrFrameDropped
		}
		if p.screenWritable(dc) {
			if p.screenLinkWritable(dc) {
				return nil
			}
		} else if !stalled {
			stalled = true
			p.screenPacer.lost(time.Now()) // 尾端整段遺失時沒有缺口可以判斷，只會看到佇列停滯。
		}
		if buffered := dc.BufferedAmount(); buffered < lowest {
			lowest, progressed = buffered, time.Now()
		} else if time.Since(progressed) >= screenStallLimit {
			return ErrFrameDropped
		}
		if ticker == nil {
			ticker = time.NewTicker(screenPollInterval)
			defer ticker.Stop()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.Done():
			return errors.New("連線已結束")
		case <-p.screenWake:
		case <-ticker.C:
		}
	}
}
