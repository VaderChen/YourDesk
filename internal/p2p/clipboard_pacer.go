package p2p

import "time"

const (
	// pull 回覆與完成確認的在途上限。
	clipboardPriorityWindow = 64*1024 + MaxClipboardMessage
	// pull 回覆的起始量，足以一次送出一塊 32 KB 的檔案內容。
	clipboardPriorityStart = 2 * MaxClipboardMessage
	// 自己造成的排隊延遲目標；鍵鼠、影像與剪貼簿共用同一條傳輸，延遲會一起增加。
	clipboardExtraDelay = 10 * time.Millisecond
	clipboardChunk      = 16 * 1024
	// 對應 32 筆接收額度。
	clipboardMaxWindow = clipboardReceiveWindow * clipboardChunk
	// 觀察間隔超過此時間時，確認時間不準確，不列入計算。
	clipboardObserveGap = 10 * time.Millisecond
)

type clipboardMark struct {
	end        uint64 // 送出此筆後的累計位元組。
	size, lane int
	at         time.Time
}

// clipboardPacer 依確認時間決定普通資料與 pull 回覆各可同時在途多少。貼上的檔案內容
// 就是 pull 回覆，固定上限會使低頻寬網路的佇列溢出，影像也跟著停頓。未確認量不為零只代表
// 尚在往返途中，不代表壅塞。每輪往返取最短的確認時間：接連送出或單張大影格只會
// 使部分資料變慢，整輪都比最低值慢才是持續排隊，此時減量，最少仍保留一筆。
// 由 clipboardWriteMu 保護。
type clipboardPacer struct {
	sent     uint64
	inFlight [2]int
	waiting  [2]int // 等待送出的長度；0 表示沒有。取消的傳送會留下舊值，只可能多喚醒一次。
	marks    []clipboardMark
	windows  [2]clipboardWindow
	observed time.Time
	shared   int // 影像已用滿線路時的在途上限，最少仍可送一筆；0 表示不限制。
}

type clipboardWindow struct {
	size, limit int
	base        time.Duration
	fastest     time.Duration // 本輪最短的確認時間；0 表示尚無資料。
	round       time.Time     // 本輪開始時間，此後送出的資料獲得確認即結束。
	probed      bool          // 緩慢增加；一般資料遇過排隊後才開始。
}

func (c *clipboardPacer) add(lane, size int, now time.Time) {
	c.sent += uint64(size)
	c.inFlight[lane] += size
	c.waiting[lane] = 0
	c.marks = append(c.marks, clipboardMark{c.sent, size, lane, now})
}

func (c *clipboardPacer) observe(buffered uint64, now time.Time) {
	if c.windows[0].size == 0 {
		c.windows = [2]clipboardWindow{
			{size: MaxClipboardMessage, limit: clipboardMaxWindow},
			// 起始量已接近上限，加倍增加會在察覺排隊之前就使慢速網路的佇列溢出。
			{size: clipboardPriorityStart, limit: clipboardPriorityWindow, probed: true},
		}
	}
	accurate := now.Sub(c.observed) <= clipboardObserveGap
	c.observed = now
	acknowledged := c.sent - min(c.sent, buffered)
	n := 0
	for ; n < len(c.marks) && c.marks[n].end <= acknowledged; n++ {
		mark := c.marks[n]
		c.inFlight[mark.lane] -= mark.size
		// 小訊息的傳送時間較短，列入會拉低基準，使慢速網路上的資料一直被當成排隊。
		if accurate && mark.size >= clipboardChunk {
			c.windows[mark.lane].sample(mark, now)
		}
	}
	c.marks = c.marks[:copy(c.marks, c.marks[n:])]
}

func (c *clipboardWindow) sample(mark clipboardMark, now time.Time) {
	elapsed := now.Sub(mark.at)
	if c.base == 0 || elapsed < c.base {
		c.base = elapsed
	}
	if c.fastest == 0 || elapsed < c.fastest {
		c.fastest = elapsed
	}
	if mark.at.Before(c.round) {
		return
	}
	switch {
	case c.fastest <= c.base+clipboardExtraDelay:
		grow := clipboardChunk
		if !c.probed {
			grow = max(grow, c.size/2)
		}
		c.size = min(c.limit, c.size+grow)
	case c.size <= MaxClipboardMessage:
		// 只剩一筆仍偏慢，可能是換到延遲較高的網路；逐步上調基準，避免永遠停在一筆。
		c.base += (c.fastest - c.base) / 8
	default:
		c.size = max(MaxClipboardMessage, c.size/2)
		c.probed = true
	}
	c.round, c.fastest = now, 0
}

// waitFor 回報通道的未確認量降到多少時，這一筆就不再受在途上限限制；兩類都在等待時以較早達到的為準。
func (c *clipboardPacer) waitFor(lane, size int) (remaining uint64, wait bool) {
	c.waiting[lane] = size
	for lane, size := range c.waiting {
		excess := c.inFlight[lane] + size - c.limit(lane, size)
		if size == 0 || excess <= 0 {
			continue
		}
		for _, mark := range c.marks {
			if mark.lane != lane {
				continue
			}
			if excess -= mark.size; excess <= 0 {
				remaining, wait = max(remaining, c.sent-mark.end), true
				break
			}
		}
	}
	return remaining, wait
}

func (c *clipboardPacer) writable(lane, size int, control, screen uint64, waited time.Duration) bool {
	if lane == 1 {
		return c.inFlight[1]+size <= c.limit(1, size)
	}
	// 控制或影像已大量積壓時，每次仍只放行一筆，避免完全停住。
	if control > controlHighWater || screen >= 256*1024 {
		return waited >= 50*time.Millisecond && c.inFlight[0]+c.inFlight[1]+size <= MaxClipboardMessage
	}
	return c.inFlight[0]+size <= c.limit(0, size)
}

// limit 是這一筆適用的在途上限；確認與讀取請求很小，不受 pull 回覆減量的影響。
func (c *clipboardPacer) limit(lane, size int) int {
	if lane == 1 && size < clipboardChunk {
		return clipboardPriorityWindow
	}
	if c.shared > 0 {
		return min(c.windows[lane].size, max(size, c.shared))
	}
	return c.windows[lane].size
}
