// 本檔與 conn.go 中標示 YourDesk 的各處，是 YourDesk 對 pion/dtls v3.1.8 的修改；
// 原因與量測見 docs/CPU-USAGE-2026-12-29.md（加密層的 goroutine）。加密、交握與封包格式都沒有變動。

package dtls

import (
	"context"
	"errors"
	"net"
	"os"
	"sync"
	"time"

	"github.com/pion/transport/v4/netctx"
)

var past = time.Unix(0, 1)

// directConn 取代 netctx.NewPacketConn，行為相同。原本每收、送一個封包都建立一個 goroutine 等待取消，
// 每次都要喚醒別的執行緒；現在只在真的取消時才執行。
type directConn struct {
	net.PacketConn
	readMu, writeMu sync.Mutex
	closed          chan struct{}
	closeOnce       sync.Once
}

func newDirectConn(next net.PacketConn) netctx.PacketConn {
	return &directConn{PacketConn: next, closed: make(chan struct{})}
}

func (p *directConn) Conn() net.PacketConn { return p.PacketConn }

// Close 先關閉底層連線，讓進行中的讀寫結束，再等它們離開。
func (p *directConn) Close() error {
	err := p.PacketConn.Close()
	p.closeOnce.Do(func() {
		p.writeMu.Lock()
		p.readMu.Lock()
		close(p.closed)
		p.readMu.Unlock()
		p.writeMu.Unlock()
	})

	return err
}

func (p *directConn) isClosed() bool {
	select {
	case <-p.closed:
		return true
	default:
		return false
	}
}

func (p *directConn) ReadFromContext(ctx context.Context, b []byte) (int, net.Addr, error) {
	p.readMu.Lock()
	defer p.readMu.Unlock()
	if p.isClosed() {
		return 0, nil, net.ErrClosed
	}
	finish := interruptOnDone(ctx, p.SetReadDeadline)
	n, addr, err := p.ReadFrom(b)

	return n, addr, outcome(ctx, n, err, finish())
}

func (p *directConn) WriteToContext(ctx context.Context, b []byte, addr net.Addr) (int, error) {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if p.isClosed() {
		return 0, netctx.ErrClosing
	}
	if data, ok := ctx.(*dataWrite); ok {
		return data.write(p.PacketConn, b, addr)
	}
	finish := interruptOnDone(ctx, p.SetWriteDeadline)
	n, err := p.WriteTo(b, addr)

	return n, outcome(ctx, n, err, finish())
}

// interruptOnDone 在 ctx 取消時以過去的期限中斷讀寫；finish 等中斷完成並還原期限。
// 標準的 context 由 AfterFunc 直接登記，不需要 goroutine。
func interruptOnDone(ctx context.Context, setDeadline func(time.Time) error) (finish func() error) {
	var failed error
	fired := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		failed = setDeadline(past)
		close(fired)
	})

	return func() error {
		if stop() {
			return nil
		}
		if <-fired; failed != nil {
			return failed
		}

		return setDeadline(time.Time{})
	}
}

func outcome(ctx context.Context, n int, err, failed error) error {
	if e := ctx.Err(); e != nil && n == 0 {
		return e
	}
	if err == nil {
		return failed
	}

	return err
}

// dataWrite 供一般資料的寫入使用，整條連線共用一個，取代逐封包的 contextWithClose。
// 連線關閉或改變期限時直接作用在進行中的寫入。只有 directConn 會使用這個 context。
type dataWrite struct {
	context.Context //nolint:containedctx // writeDeadline
	conn            *Conn

	mu       sync.Mutex
	next     net.PacketConn // 只在寫入期間不為 nil。
	deadline bool           // 寫入期間設定過底層的期限，結束時須還原。
}

func (d *dataWrite) Err() error {
	if err := d.conn.closed.Err(); err != nil {
		return err
	}

	return d.Context.Err()
}

func (d *dataWrite) write(next net.PacketConn, b []byte, addr net.Addr) (int, error) {
	d.mu.Lock()
	// 與 interrupt 使用同一個鎖：關閉或改變期限若發生在此之前，這裡就會看到。
	if err := d.Err(); err != nil {
		d.mu.Unlock()

		return 0, err
	}
	d.next = next
	if limit, ok := d.Deadline(); ok {
		d.limitLocked(limit)
	}
	d.mu.Unlock()

	n, err := next.WriteTo(b, addr)

	d.mu.Lock()
	defer d.mu.Unlock()
	d.next = nil
	if d.deadline {
		d.deadline = false
		if e := next.SetWriteDeadline(time.Time{}); err == nil {
			err = e
		}
	}
	if n == 0 {
		if e := d.Err(); e != nil {
			return 0, e
		}
		if errors.Is(err, os.ErrDeadlineExceeded) { // 底層的期限可能略早於 writeDeadline 的計時器。
			return 0, context.DeadlineExceeded
		}
	}

	return n, err
}

// interrupt 讓進行中的寫入改用新的期限；連線已關閉時立即中斷。
func (d *dataWrite) interrupt(limit time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.next != nil {
		d.limitLocked(limit)
	}
}

func (d *dataWrite) limitLocked(limit time.Time) {
	if d.conn.closed.Err() != nil {
		limit = past
	}
	d.deadline = true
	_ = d.next.SetWriteDeadline(limit)
}
