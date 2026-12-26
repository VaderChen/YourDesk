package p2p

import (
	"context"
	"errors"
	"time"

	"github.com/pion/webrtc/v4"
)

const MaxClipboardMessage = 20 * 1024

// 舊版對端沒有接收額度，維持固定上限；其餘由 clipboardPacer 決定。
// 影像和控制共用 SCTP。保留一個訊息的空間給 ack／pull，
// 普通資料在持續壅塞時每次僅放行一個片段，避免等待通道完全清空。
func clipboardWritable(lane, size int, buffered, control, screen uint64, waited time.Duration) bool {
	total := buffered + uint64(size)
	if lane == 1 {
		return total <= 64*1024+MaxClipboardMessage
	}
	if control != 0 || screen >= 256*1024 {
		return waited >= 50*time.Millisecond && total <= MaxClipboardMessage
	}
	if screen != 0 {
		return total <= MaxClipboardMessage
	}
	return total <= 64*1024
}

func (p *Peer) bindClipboard(dc *webrtc.DataChannel) {
	p.mu.Lock()
	if p.clipboard != nil {
		p.mu.Unlock()
		_ = dc.Close()
		return
	}
	p.clipboard = dc
	p.mu.Unlock()
	dc.OnClose(func() { p.clipboardOnce.Do(func() { close(p.clipboardDone) }) })
	p.onMessage(dc, func(m webrtc.DataChannelMessage) {
		if p.FilesOnly() {
			return
		}
		if len(m.Data) > MaxClipboardMessage {
			_ = dc.Close()
			return
		}
		// 回呼只排入有界佇列，檔案 I/O 與圖片轉換由剪貼簿工作者處理。
		select {
		case p.clipboardInbox <- append([]byte(nil), m.Data...):
		default:
			_ = dc.Close()
		}
	})
}

func (p *Peer) ClipboardMessages() <-chan []byte { return p.clipboardInbox }
func (p *Peer) ClipboardDone() <-chan struct{}   { return p.clipboardDone }
func (p *Peer) ClipboardReady() bool {
	if p.FilesOnly() {
		return false
	}
	p.mu.RLock()
	dc, closed := p.clipboard, p.closed
	p.mu.RUnlock()
	return !closed && dc != nil && dc.ReadyState() == webrtc.DataChannelStateOpen
}

// 多個檔案讀取工作者共用送出門檻，檢查與送出須序列化。
func (p *Peer) SendClipboard(ctx context.Context, data []byte) error {
	if p.FilesOnly() {
		return errors.New("檔案工作階段不傳送剪貼簿")
	}
	if len(data) > MaxClipboardMessage {
		return errors.New("剪貼簿訊息過大")
	}
	lane := clipboardLane(data)
	if err := p.acquireClipboardSend(ctx, lane); err != nil {
		return err
	}
	defer func() { <-p.clipboardSendGate[lane] }()
	started := time.Now()
	ticker := time.NewTicker(2 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		p.mu.RLock()
		dc, control, screen, closed := p.clipboard, p.control, p.screen, p.closed
		p.mu.RUnlock()
		if closed {
			return errors.New("連線已結束")
		}
		p.clipboardWriteMu.Lock()
		screenBuffered := uint64(0)
		if screen != nil {
			screenBuffered = screen.BufferedAmount()
		}
		var controlBuffered uint64
		if control != nil {
			controlBuffered = control.BufferedAmount()
		}
		if dc != nil && dc.ReadyState() == webrtc.DataChannelStateOpen {
			now, buffered := time.Now(), dc.BufferedAmount()
			p.clipboardPacer.observe(buffered, now)
			writable := false
			if p.ClipboardFlowControlled() {
				writable = p.clipboardPacer.writable(lane, len(data), controlBuffered, screenBuffered, now.Sub(started))
			} else {
				writable = clipboardWritable(lane, len(data), buffered, controlBuffered, screenBuffered, now.Sub(started))
			}
			// 額度僅限制傳送工作者，接收回呼不等磁碟或系統剪貼簿。
			if writable && p.reserveClipboardSlot(lane) {
				err := p.sendData(dc, data)
				if err != nil {
					p.rollbackClipboardSlot(lane)
				} else {
					p.clipboardPacer.add(lane, len(data), now)
				}
				p.clipboardWriteMu.Unlock()
				return err
			}
		}
		p.clipboardWriteMu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.done:
			return errors.New("連線已結束")
		case <-p.clipboardDone:
			return errors.New("剪貼簿通道已結束")
		case <-ticker.C:
		}
	}
}

// 等待送出資格也必須能被取消，不能在 mutex 上無限等待。
func (p *Peer) acquireClipboardSend(ctx context.Context, lane int) error {
	p.clipboardSendOnce.Do(func() {
		for i := range p.clipboardSendGate {
			p.clipboardSendGate[i] = make(chan struct{}, 1)
		}
	})
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case p.clipboardSendGate[lane] <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-p.done:
		return errors.New("連線已結束")
	case <-p.clipboardDone:
		return errors.New("剪貼簿通道已結束")
	}
}
