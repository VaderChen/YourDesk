//go:build darwin && cgo

package clipboard

import (
	"io"
	"time"
)

const (
	aheadBlock = 32 * 1024
	aheadLimit = 3
	// 一次讀取的兩個分塊抵達間隔反映網路餘裕；16 KiB 在 8 ms 內約為 16 Mbps。
	aheadGap = 8 * time.Millisecond
	// 單獨讀取一塊已短於此值，代表幾乎沒有網路往返；同時要求多塊只會互相爭用處理器。
	aheadWorth = 900 * time.Microsecond
	// 提前讀取後，整輪回覆都比單獨讀取慢這麼多，代表資料已在途中排隊。
	aheadQueue = 20 * time.Millisecond
)

// aheadPace 決定同時要求幾塊。單獨讀取時與舊行為完全相同；只有實測網路夠快
// 才增加，影像與貼上共用的網路一出現排隊就回到單獨讀取，並逐次延長觀察期。
// 以整輪的最小值判斷，避免把穿插的關鍵影格誤認為持續排隊。
type aheadPace struct {
	extra                  int
	base, fastest, closest time.Duration
	seen, hold, pause      int
}

func (p *aheadPace) window() int { return 1 + p.extra }

func (p *aheadPace) observe(elapsed, gap time.Duration) {
	if p.base == 0 || elapsed < p.base {
		p.base = elapsed
	} else if p.extra == 0 {
		// 單獨讀取沒有自己造成的排隊；仍然偏慢表示路徑已改變，逐步上調基準。
		p.base += (elapsed - p.base) / 16
	}
	if p.seen++; p.seen == 1 {
		p.fastest, p.closest = elapsed, gap
	} else {
		p.fastest, p.closest = min(p.fastest, elapsed), min(p.closest, gap)
	}
	if p.seen < p.window()+2 {
		return
	}
	p.hold = max(0, p.hold-p.seen)
	p.seen = 0
	switch {
	case p.extra == 0:
		if p.hold == 0 && p.closest <= aheadGap && p.fastest >= aheadWorth {
			p.extra = 1
		}
	case p.fastest > p.base+aheadQueue:
		p.pause = min(96, max(12, p.pause*2))
		p.extra, p.hold = 0, p.pause
	case p.window() < aheadLimit:
		p.extra++
	default:
		p.pause = p.pause * 7 / 8
	}
}

type aheadResult struct {
	data    []byte
	err     error
	elapsed time.Duration
}

// aheadReader 供單一連續讀取使用；移動位置時建立新的 aheadReader，尚未返回的要求自行結束。
type aheadReader struct {
	read     func(offset int64, p []byte) (int, time.Duration, error)
	size     int64
	position int64 // 下一個交付給呼叫端的位置
	next     int64 // 下一個要求的位置
	pending  []chan aheadResult
	rest     []byte
	pace     aheadPace
}

func (r *aheadReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.position >= r.size {
		return 0, io.EOF
	}
	if len(r.rest) == 0 && len(r.pending) == 0 && r.pace.window() == 1 {
		p = p[:min(len(p), aheadBlock)]
		started := time.Now()
		n, gap, err := r.read(r.position, p)
		if err == nil && n == aheadBlock {
			r.pace.observe(time.Since(started), gap)
		}
		r.position += int64(n)
		r.next = r.position
		return n, err
	}
	if len(r.rest) == 0 {
		for len(r.pending) < r.pace.window() && r.next < r.size {
			offset, data, result := r.next, make([]byte, min(aheadBlock, r.size-r.next)), make(chan aheadResult, 1)
			r.next += int64(len(data))
			r.pending = append(r.pending, result)
			go func() {
				started := time.Now()
				n, _, err := r.read(offset, data)
				if err == nil && n != len(data) {
					err = io.ErrUnexpectedEOF
				}
				result <- aheadResult{data[:n], err, time.Since(started)}
			}()
		}
		result := <-r.pending[0]
		r.pending = r.pending[1:]
		if result.err != nil {
			// 後面的區塊已不連續；重新讀取時從目前位置開始。
			r.pending, r.next, r.pace = nil, r.position, aheadPace{}
			return 0, result.err
		}
		if len(result.data) == aheadBlock && r.pace.window() > 1 {
			r.pace.observe(result.elapsed, 0)
		}
		r.rest = result.data
	}
	n := copy(p, r.rest)
	r.rest = r.rest[n:]
	r.position += int64(n)
	return n, nil
}
