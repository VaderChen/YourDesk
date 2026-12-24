// Package reconnect 提供有上限且可取消的背景重連。
package reconnect

import (
	"context"
	"time"
)

const Attempts = 3
const AttemptTimeout = 30 * time.Second
const dialInterval = 2 * time.Second

// Dial 在同一次重連的期限內重試建立連線。本機尚無網路時撥號會立即失敗，
// 若每次都算一次重連，三次機會約 15 秒就用完，無法等到 Wi-Fi 或休眠恢復。
func Dial[T any](ctx context.Context, dial func(context.Context) (T, error)) (T, error) {
	for {
		value, err := dial(ctx)
		if err == nil || ctx.Err() != nil {
			return value, err
		}
		timer := time.NewTimer(dialInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			// 保留實際的連線錯誤，不以期限錯誤掩蓋。
			return value, err
		case <-timer.C:
		}
	}
}

// Run 的 attempt 必須遵守 context；回傳 nil 代表已收到新連線的畫面。
func Run(ctx context.Context, attempt func(context.Context) error) error {
	var last error
	for i := 0; i < Attempts; i++ {
		delay := time.Duration(2+i*3) * time.Second
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		request, cancel := context.WithTimeout(ctx, AttemptTimeout)
		last = attempt(request)
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if last == nil {
			return nil
		}
	}
	return last
}
