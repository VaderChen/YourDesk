package clipboard

import (
	"sync"
	"time"
)

const (
	// 一次讀取即可取得整個內容的檔案；再大的檔案由各平台自行分段讀取。
	smallFile = 32 * 1024
	// 讀過這麼多個小檔案才視為整批複製；預覽或開啟單一檔案不會多讀其他檔案。
	smallTrigger = 3
	smallMost    = 32
	// 提前要求的總長度；確認網路夠快後才使用後者。
	smallProbe = 16 * 1024
	smallBytes = 96 * 1024
	// 整輪回覆都比最快的一次慢這麼多，表示要求的內容已在途中排隊。
	smallQueue = 10 * time.Millisecond
	// 連續 8 KiB 在 4 ms 內送達（約 16 Mbps）才視為夠快；再慢的網路多要求只會拖慢畫面。
	smallBurst = 8 * 1024
	smallGap   = 4 * time.Millisecond
	// 最快的一次已短於此值，代表幾乎沒有網路往返，提前要求只會增加處理工作。
	smallWorth = 900 * time.Microsecond
	// 檔案清單很長且後面都不適用時，每次讀取最多檢查這麼多項。
	smallScan = 256
)

// smallFiles 在貼上許多小檔案時提前要求後面的檔案；逐一讀取的話，每個檔案都要等一次往返。
// 每個檔案最多提前要求一次，讀取順序與清單不同時也不會重複傳輸。
type smallFiles struct {
	mu    sync.Mutex
	asked map[int]bool // 已讀取或已提前要求。
	ready map[int]*smallRead
	bytes int64 // ready 的總長度。
	seen  int
	pace  smallPace
}

type smallRead struct {
	done chan struct{}
	data []byte
	err  error
}

// smallPace 決定同時要求幾個檔案。畫面與貼上共用網路，一出現排隊就減半，並逐次延長再增加前的觀察期；
// 以整輪的最小值判斷，避免把穿插的影格誤認為持續排隊。
type smallPace struct {
	window        int
	base, fastest time.Duration
	samples       int
	round         time.Time // 此後送出的要求才反映目前的數量。
	hold, pause   int
	fast          bool
	arrivals      []smallArrival // 最近約 8 KiB 的回覆。
}

type smallArrival struct {
	at   time.Time
	size int
}

// arrive 以連續回覆的送達時間估計網路餘裕；檔案大於一個分塊（16 KiB）時，gap 是同一回覆內的間隔。
func (p *smallPace) arrive(size int, now time.Time, gap time.Duration) {
	p.fast = p.fast || gap > 0 && gap <= 2*smallGap
	p.arrivals = append(p.arrivals, smallArrival{now, size})
	total := 0
	for i := len(p.arrivals) - 1; i > 0; i-- {
		if total += p.arrivals[i].size; total >= smallBurst {
			p.fast = p.fast || now.Sub(p.arrivals[i-1].at) <= smallGap
			p.arrivals = p.arrivals[:copy(p.arrivals, p.arrivals[i:])]
			return
		}
	}
	if len(p.arrivals) > smallMost {
		p.arrivals = p.arrivals[:copy(p.arrivals, p.arrivals[1:])]
	}
}

func (p *smallPace) limit() int64 {
	if p.fast {
		return smallBytes
	}
	return smallProbe
}

func (p *smallPace) observe(started, now time.Time) {
	elapsed := now.Sub(started)
	if p.base == 0 || elapsed < p.base {
		p.base = elapsed
	}
	p.hold = max(0, p.hold-1)
	if started.Before(p.round) {
		return
	}
	if p.samples++; p.samples == 1 || elapsed < p.fastest {
		p.fastest = elapsed
	}
	if p.samples < p.window+2 {
		return
	}
	switch {
	case p.fastest <= p.base+smallQueue:
		if p.hold == 0 && p.base >= smallWorth {
			if p.pause == 0 {
				p.window *= 2
			} else {
				p.window++
				p.pause = max(12, p.pause*7/8)
			}
			p.window = min(smallMost, p.window)
		}
	case p.window > 1:
		p.pause = min(96, max(12, p.pause*2))
		p.window, p.hold, p.fast = p.window/2, p.pause, false
	default:
		// 逐一讀取仍然偏慢，可能是換到延遲較高的網路；逐步上調基準。
		p.base += (p.fastest - p.base) / 8
	}
	p.round, p.samples = now, 0
}

// readSmall 讀取整個小檔案，並視需要提前要求後面的檔案。
func (o *pullOffer) readSmall(index int, out []byte) (int, time.Duration, error) {
	f := &o.small
	f.mu.Lock()
	if f.asked == nil {
		f.asked, f.ready, f.pace.window = make(map[int]bool), make(map[int]*smallRead), 1
	}
	read := f.ready[index]
	if read != nil {
		delete(f.ready, index)
		f.bytes -= o.entries[index].Size
	} else if f.asked[index] {
		// 再次讀取表示同一份清單又貼上一次，重新計算；尚未取用的內容仍有效。
		clear(f.asked)
		for i := range f.ready {
			f.asked[i] = true
		}
		f.seen = 0
	}
	f.asked[index] = true
	if f.seen++; f.seen >= smallTrigger {
		o.askAhead(index)
	}
	f.mu.Unlock()
	if read != nil {
		select {
		case <-read.done:
			if read.err == nil {
				return copy(out, read.data), 0, nil
			}
		case <-o.s.clipCtx.Done():
		}
	}
	n, gap, err := o.requestSmall(index, out)
	if err != nil {
		// 失敗後再試不是重新貼上，不可使已讀過的檔案重新計算。
		f.mu.Lock()
		if f.ready[index] == nil {
			delete(f.asked, index)
		}
		f.mu.Unlock()
	}
	return n, gap, err
}

func (o *pullOffer) requestSmall(index int, out []byte) (int, time.Duration, error) {
	started := time.Now()
	n, gap, err := o.request(index, 0, out)
	if err == nil {
		now := time.Now()
		o.small.mu.Lock()
		o.small.pace.arrive(n, now, gap)
		o.small.pace.observe(started, now)
		o.small.mu.Unlock()
	}
	return n, gap, err
}

// askAhead 須持有 small.mu；呼叫端正在讀取的檔案也計入同時要求的數量。
func (o *pullOffer) askAhead(index int) {
	f := &o.small
	for next := index + 1; next < min(len(o.entries), index+smallScan) && len(f.ready)+1 < f.pace.window; next++ {
		entry := o.entries[next]
		if entry.Directory || entry.Size == 0 || entry.Size > smallFile || f.asked[next] {
			continue
		}
		if f.bytes+entry.Size > f.pace.limit() {
			return
		}
		read := &smallRead{done: make(chan struct{}), data: make([]byte, entry.Size)}
		f.asked[next], f.ready[next] = true, read
		f.bytes += entry.Size
		go func() {
			defer close(read.done)
			_, _, read.err = o.requestSmall(next, read.data)
		}()
	}
}
