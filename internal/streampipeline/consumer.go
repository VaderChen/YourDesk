package streampipeline

import (
	"context"
	"sync/atomic"
	"time"
)

// Consumer 將回呼來源與單一處理 worker 分離，預設以兩個槽位交接所有權。
// 槽位包含正在處理的項目；來源自行組裝中的資料不計入交接槽位。
// 不覆寫或丟棄已排隊的相依資料，滿載時由 Submit 反壓來源。
type Consumer[T any] struct {
	ctx    context.Context
	cancel context.CancelFunc
	free   chan *slot[T]
	ready  chan *slot[T]
	done   chan struct{}
	// 0 表示閒置；否則為處理中項目的交接時間，也就是佇列中最舊的項目。
	oldest   atomic.Int64
	started  time.Time
	maxDelay time.Duration
}

type slot[T any] struct {
	value T
	at    time.Duration
}

const baseSlots = 2

func NewConsumer[T any](parent context.Context, consume func(T)) *Consumer[T] {
	return NewBurstConsumer(parent, baseSlots, 0, consume)
}

// NewBurstConsumer 容許來源成批抵達，最多 capacity 個槽位。最舊項目等待超過
// maxDelay 時 TrySubmit 只保留原本兩個槽位，處理過慢不會累積成長延遲。
func NewBurstConsumer[T any](parent context.Context, capacity int, maxDelay time.Duration, consume func(T)) *Consumer[T] {
	capacity = max(baseSlots, capacity)
	ctx, cancel := context.WithCancel(parent)
	c := &Consumer[T]{ctx: ctx, cancel: cancel, free: make(chan *slot[T], capacity), ready: make(chan *slot[T], capacity), done: make(chan struct{}), started: time.Now(), maxDelay: maxDelay}
	for i := 0; i < capacity; i++ {
		c.free <- new(slot[T])
	}
	go func() {
		defer close(c.done)
		for {
			select {
			case <-ctx.Done():
				return
			case item := <-c.ready:
				if ctx.Err() == nil {
					c.oldest.Store(int64(item.at) + 1)
					consume(item.value)
					c.oldest.Store(0)
				}
				*item = slot[T]{}
				c.free <- item
			}
		}
	}()
	return c
}

// Submit 成功後呼叫端不得修改 value 引用的記憶體。
// 同一來源須依序呼叫，以維持資料順序；取消時解除反壓。
func (c *Consumer[T]) Submit(value T) bool {
	if c.ctx.Err() != nil {
		return false
	}
	select {
	case <-c.ctx.Done():
		return false
	case item := <-c.free:
		return c.hand(item, value)
	}
}

// TrySubmit 以非阻塞方式交接工作。來源位於網路／事件回呼時，佇列滿載
// 應丟棄目前項目而返回，避免把處理階段的延遲反壓到來源讀取迴圈。
func (c *Consumer[T]) TrySubmit(value T) bool {
	if c.ctx.Err() != nil || c.lagging() {
		return false
	}
	select {
	case item := <-c.free:
		return c.hand(item, value)
	default:
		return false
	}
}

func (c *Consumer[T]) lagging() bool {
	at := c.oldest.Load()
	return at != 0 && cap(c.free)-len(c.free) >= baseSlots && time.Since(c.started)-time.Duration(at) > c.maxDelay
}

// ready 與 free 容量相同，取得槽位後交接不會阻塞。
func (c *Consumer[T]) hand(item *slot[T], value T) bool {
	*item = slot[T]{value, time.Since(c.started)}
	select {
	case <-c.ctx.Done():
		*item = slot[T]{}
		c.free <- item
		return false
	case c.ready <- item:
		return true
	}
}

// Close 停止接收並等待當前處理完成，之後才可釋放原生解碼資源。
// 不關閉輸入 channel，避免與尚未返回的來源回呼競爭。可重複呼叫。
func (c *Consumer[T]) Close() {
	c.cancel()
	<-c.done
}
