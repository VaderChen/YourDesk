package p2p

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"
)

const (
	livenessInterval = 5 * time.Second
	// 被控端每 livenessInterval 詢問一次，檢視端超過這段時間沒有收到任何控制訊息才自行詢問。
	peerQuiet = 7 * time.Second
)

// peerHeard 記錄最近收到控制訊息的時間。被控端會確認兩個方向都能往返，失敗時由它結束；檢視端只需確定
// 被控端仍在詢問，平時不必另外往返一次。被控端為 nil，一律自行詢問。
type peerHeard struct{ at atomic.Int64 }

func (h *peerHeard) note(now time.Time) {
	if h != nil {
		h.at.Store(now.UnixNano())
	}
}

func (h *peerHeard) recent(now time.Time) bool {
	return h != nil && now.UnixNano()-h.at.Load() < int64(peerQuiet)
}

// SendControl 的底層 Send 不接受 context。以單一工作者隔離呼叫，
// 讓監視器仍能逾時；若 Send 卡住，不再堆出新的送出 goroutine。
func boundedLivenessPing(parent context.Context, ping func(context.Context) error) func(context.Context) error {
	type request struct {
		ctx    context.Context
		result chan error
	}
	requests := make(chan request)
	go func() {
		for {
			select {
			case <-parent.Done():
				return
			case r := <-requests:
				err := r.ctx.Err()
				if err == nil {
					err = ping(r.ctx)
				}
				r.result <- err
			}
		}
	}()
	return func(ctx context.Context) error {
		r := request{ctx, make(chan error, 1)}
		select {
		case <-parent.Done():
			return parent.Err()
		case <-ctx.Done():
			return ctx.Err()
		case requests <- r:
		}
		select {
		case <-parent.Done():
			return parent.Err()
		case <-ctx.Done():
			return ctx.Err()
		case err := <-r.result:
			return err
		}
	}
}

func monitorLiveness(ctx context.Context, ready func() bool, ping func(context.Context) error, failed func(), progress ...func() bool) {
	ctx, cancelMonitor := context.WithCancel(ctx)
	defer cancelMonitor()
	ping = boundedLivenessPing(ctx, ping)
	ticker := time.NewTicker(livenessInterval)
	defer ticker.Stop()
	misses := 0
	var firstFailure, lastProgress time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if !ready() {
			misses = 0
			firstFailure = time.Time{}
			lastProgress = time.Time{}
			continue
		}
		requestCtx, cancel := context.WithTimeout(ctx, livenessInterval)
		err := ping(requestCtx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			misses = 0
			firstFailure = time.Time{}
			lastProgress = time.Time{}
			continue
		}
		misses++
		now := time.Now()
		if firstFailure.IsZero() {
			firstFailure = now
			lastProgress = now
		}
		if len(progress) > 0 && progress[0]() {
			lastProgress = now
		}
		slog.Warn("P2P 存活確認失敗", "consecutive", misses, "error", err)
		// 零星資料不能永遠掩蓋無法往返的控制通道。
		if now.Sub(firstFailure) >= 90*time.Second || (now.Sub(firstFailure) >= 30*time.Second && now.Sub(lastProgress) >= 30*time.Second) {
			failed()
			return
		}
	}
}

// 命令結果與通道往返是不同判定；一般指令仍保留原本的錯誤回報。
func livenessResult(response CommandResponse, err error) error {
	// CallCommand 只會回傳已驗證版本且 ID 對應本次請求的回覆。
	// busy／expired（含雙端時鐘誤差）等結果仍證明控制通道可以往返。
	if response.Version == CommandVersion && response.ID != 0 {
		return nil
	}
	return err
}
