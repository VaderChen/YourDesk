package p2p

import "time"

const (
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

// clipboardPacer 依確認時間決定普通資料可同時在途多少。未確認量不為零只代表
// 尚在往返途中，不代表壅塞。每輪往返取最短的確認時間：接連送出或單張大影格只會
// 使部分資料變慢，整輪都比最低值慢才是持續排隊，此時減量，最少仍保留一筆。
// 由 clipboardWriteMu 保護。
type clipboardPacer struct {
	sent     uint64
	inFlight [2]int
	marks    []clipboardMark
	window   int
	base     time.Duration
	fastest  time.Duration // 本輪最短的確認時間；0 表示尚無資料。
	round    time.Time     // 本輪開始時間，此後送出的資料獲得確認即結束。
	probed   bool          // 已遇過排隊，之後改為緩慢增加。
	observed time.Time
}

func (c *clipboardPacer) add(lane, size int, now time.Time) {
	c.sent += uint64(size)
	c.inFlight[lane] += size
	c.marks = append(c.marks, clipboardMark{c.sent, size, lane, now})
}

func (c *clipboardPacer) observe(buffered uint64, now time.Time) {
	c.window = max(c.window, MaxClipboardMessage)
	accurate := now.Sub(c.observed) <= clipboardObserveGap
	c.observed = now
	acknowledged := c.sent - min(c.sent, buffered)
	n := 0
	for ; n < len(c.marks) && c.marks[n].end <= acknowledged; n++ {
		mark := c.marks[n]
		c.inFlight[mark.lane] -= mark.size
		// 小訊息的傳送時間較短，列入會拉低基準，使慢速網路上的資料一直被當成排隊。
		if accurate && mark.lane == 0 && mark.size >= clipboardChunk {
			c.sample(mark, now)
		}
	}
	c.marks = c.marks[:copy(c.marks, c.marks[n:])]
}

func (c *clipboardPacer) sample(mark clipboardMark, now time.Time) {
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
			grow = max(grow, c.window/2)
		}
		c.window = min(clipboardMaxWindow, c.window+grow)
	case c.window <= MaxClipboardMessage:
		// 只剩一筆仍偏慢，可能是換到延遲較高的網路；逐步上調基準，避免永遠停在一筆。
		c.base += (c.fastest - c.base) / 8
	default:
		c.window = max(MaxClipboardMessage, c.window/2)
		c.probed = true
	}
	c.round, c.fastest = now, 0
}

func (c *clipboardPacer) writable(lane, size int, control, screen uint64, waited time.Duration) bool {
	if lane == 1 {
		return c.inFlight[1]+size <= 64*1024+MaxClipboardMessage
	}
	// 控制或影像已大量積壓時，每次仍只放行一筆，避免完全停住。
	if control > controlHighWater || screen >= 256*1024 {
		return waited >= 50*time.Millisecond && c.inFlight[0]+c.inFlight[1]+size <= MaxClipboardMessage
	}
	return c.inFlight[0]+size <= c.window
}
