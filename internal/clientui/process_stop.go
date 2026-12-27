package clientui

import (
	"context"
	"time"
)

// processStopGrace 內子程序應已通知遠端並結束，逾時才強制終止。
const processStopGrace = 2 * time.Second

// processStallGrace 較長：被控端在管道關閉後自行清理，最多需要 5 秒。
const processStallGrace = 6 * time.Second

// stop 要求連線程序自行結束，不等待。強制終止時遠端無從得知，約 30 秒後才判定斷線：
// 檢視端的畫面在期間凍結，被控端則保留舊連線，也來不及放開按住的按鍵與刪除暫存檔。
func (p *process) stop() {
	p.stopping.Store(true)
	if p.stdin == nil {
		_ = p.cmd.Process.Kill()
		return
	}
	// 不得阻擋呼叫端持有的鎖。訊息確實寫出後才關閉管道，否則仍在佇列中的要求會被捨棄。
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), processStopGrace)
		defer cancel()
		message := []byte("{\"quit\":true}\n")
		if queued, ok := p.stdin.(*processInput); ok {
			_ = queued.Send(ctx, message)
		} else {
			_, _ = p.stdin.Write(message)
		}
		_ = p.stdin.Close()
	}()
	go func() {
		timer := time.NewTimer(processStopGrace)
		defer timer.Stop()
		select {
		case <-p.done:
		case <-timer.C:
			_ = p.cmd.Process.Kill()
		}
	}()
}

// endWhenStalled 終止不再讀取管道、關閉後也不結束的子程序。留著它，介面會一直顯示已連線，
// 每個操作卻都立即失敗，也無法重新連線；終止後即依一般的意外中斷處理。
func (p *process) endWhenStalled(input *processInput, grace time.Duration) {
	select {
	case <-p.done:
		return
	case <-input.stalled:
	}
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-p.done:
	case <-timer.C:
		_ = p.cmd.Process.Kill()
	}
}

// waitStopping 等待正在結束的程序離開 s.children，讓剛關閉的站台可以立即重新開啟。
// 執行中的程序不等待，仍由呼叫端回報已在執行。呼叫時持有 s.mu，等待期間釋放，
// 因此須在讀取站台與偏好等狀態之前呼叫。
func (s *server) waitStopping(ctx context.Context, key string) {
	for {
		p := s.children[key]
		if p == nil || !p.stopping.Load() {
			return
		}
		s.mu.Unlock()
		select {
		case <-p.done:
		case <-ctx.Done():
		}
		s.mu.Lock()
		if ctx.Err() != nil {
			return
		}
	}
}
