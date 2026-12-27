package p2p

import (
	"log/slog"
	"time"
	"yourdesk/internal/authlog"
	"yourdesk/internal/eventqueue"
)

// 控制事件仍依接收順序執行，確保舊版文字剪貼簿寫入完成後才貼上。
// 命令回覆、ping 與剪貼簿額度由接收回呼先處理，不等原生剪貼簿或輸入 API。
func (p *Peer) dispatchControl(c Control, handler func(Control)) {
	if handler == nil {
		return
	}
	p.controlDispatchOnce.Do(func() {
		p.mu.Lock()
		p.controlInbox = eventqueue.New(512, CanCoalesceMoves)
		p.mu.Unlock()
		go p.runControlWorker(p.Done(), p.controlInbox, handler, func() {
			slog.Error("控制事件處理超過 30 秒，結束停滯連線")
			authlog.Event("control-worker-stalled", nil)
			authlog.Stacks()
			p.markClosedReason("遠端控制事件處理逾時，連線已結束。")
			go p.rtc().Close()
		})
	})
	select {
	case <-p.Done():
		return
	default:
	}
	// 合併尾端移動，保留空間給短時間累積的按鍵和按鈕。
	limit := 0
	if c.Type == "move" {
		limit = 64
	}
	if !p.controlInbox.Push(c, limit) && c.Type != "move" {
		// 不默默遺失按鍵釋放或執行順序；接收回呼不等待失效程序清理。
		p.controlOverflowOnce.Do(func() {
			slog.Error("控制事件工作者佇列已滿，結束連線以釋放輸入狀態")
			p.markClosedReason("遠端控制事件佇列已滿，連線已結束。")
			go p.rtc().Close()
		})
	}
}

// 只有應用層實際積壓，或控制通道已壅塞，才降低擷取頻率。
func (p *Peer) ControlBusy() bool {
	// 連續滑鼠移動會合併為一筆，單看排隊筆數會漏掉原生輸入停滯。
	if start := p.controlStarted.Load(); start != nil && time.Since(*start) >= 50*time.Millisecond {
		return true
	}
	p.mu.RLock()
	inbox := p.controlInbox
	p.mu.RUnlock()
	return inbox != nil && inbox.Len() >= 8 || p.controlBackpressure()
}
