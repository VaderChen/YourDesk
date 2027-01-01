// Package reconnect 提供有上限且可取消的背景重連。
package reconnect

import (
	"context"
	"time"
)

const Attempts = 3

// AttemptTimeout 分別限制一次重連的撥號與建立連線。兩者若共用，網路在期限將盡時恢復，
// 剛接上的連線會被取消，須等下一次重連；發生在最後一次時視窗會直接關閉。
const AttemptTimeout = 30 * time.Second
const dialInterval = 2 * time.Second

// Run 重連到 connect 成功為止；connect 回傳 nil 代表已收到新連線的畫面。兩者都必須遵守 context。
func Run[T any](ctx context.Context, dial func(context.Context) (T, error), connect func(context.Context, T) error) error {
	var last error
	offline := false
	for i := range Attempts {
		delay, limit := time.Duration(2+i*3)*time.Second, AttemptTimeout
		if offline { // 撥號到期限仍不通時不空等，間隔也用來撥號，網路恢復後才能立即接上。
			delay, limit = 0, limit+delay
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		request, cancel := context.WithTimeout(ctx, limit)
		value, err := redial(request, dial)
		cancel()
		if offline = err != nil; !offline {
			request, cancel = context.WithTimeout(ctx, AttemptTimeout)
			err = connect(request, value)
			cancel()
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			return nil
		}
		last = err
	}
	return last
}

// redial 在同一次重連的期限內重試撥號。本機尚無網路時撥號會立即失敗，
// 若每次都算一次重連，三次機會約 15 秒就用完，無法等到 Wi-Fi 或休眠恢復。
func redial[T any](ctx context.Context, dial func(context.Context) (T, error)) (T, error) {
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
