package clipboard

import (
	"context"
	"time"
)

const pasteIdleTimeout = 5 * time.Second

type pasteTransferJob struct {
	done chan struct{}
	err  error // close(done) 後才讀取。
}

// 同一份等待工作共用背景傳輸，不因失焦取消按鍵而中止資料或重複排入傳輸。
func (s *Sync) waitPasteTransfer(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.pasting.Add(1)
	defer s.pasting.Add(-1)
	s.mu.Lock()
	job := s.pasteTransfer
	joined := job != nil
	if job == nil {
		job = &pasteTransferJob{done: make(chan struct{})}
		s.pasteTransfer = job
		parent := s.ctx
		go func() {
			transferCtx, cancel := context.WithTimeout(parent, TransferTimeout)
			job.err = s.transferForPaste(transferCtx)
			cancel()
			s.mu.Lock()
			if s.pasteTransfer == job {
				s.pasteTransfer = nil
			}
			close(job.done)
			s.mu.Unlock()
		}()
	}
	s.mu.Unlock()
	// 只限制無進度的貼上屏障。背景傳輸繼續，遲到的確認不能補送貼上鍵。
	progress := s.sendProgress.Load()
	timer := time.NewTimer(pasteIdleTimeout)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-job.done:
			if joined {
				// 先前的貼上因失焦取消後，傳輸仍在背景繼續，之後本機可能已複製其他內容。
				// 以目前的內容再確認一次；內容沒有改變時立即完成。
				return s.waitPasteTransfer(ctx)
			}
			return job.err
		case <-timer.C:
			next := s.sendProgress.Load()
			if next == progress {
				return context.DeadlineExceeded
			}
			progress = next
			timer.Reset(pasteIdleTimeout)
		}
	}
}
