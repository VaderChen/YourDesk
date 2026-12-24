package signaling

import (
	"context"
	"errors"
	"time"

	"yourdesk/internal/authlog"
)

// ErrUnresponsive 代表待機中的訊號連線曾正常往返，之後持續沒有回應。
var ErrUnresponsive = errors.New("訊號連線持續無回應")

const (
	probeInterval = 20 * time.Second
	probeTimeout  = 10 * time.Second
	probeMisses   = 2
)

type probeSettings struct {
	Interval, Timeout time.Duration
	Misses            int
}

var defaultProbe = probeSettings{probeInterval, probeTimeout, probeMisses}

// WebSocket 才需要主動確認；HTTPS 長輪詢本身就有請求期限。
type pinger interface {
	Ping(context.Context) error
	CloseNow() error
}

// 切換網路、休眠或路由器重啟後，TCP 可能維持半開：寫入仍進入系統緩衝而
// 成功，讀取則永遠等待，Host 看似待機卻無法被連線。主動 Ping 以往返判定。
// 首次成功前不判定失效，未回應 Pong 的舊 Server 維持原本行為。
func probeSignal(ctx context.Context, conn pinger, s probeSettings) error {
	ticker := time.NewTicker(s.Interval)
	defer ticker.Stop()
	confirmed, misses := false, 0
	for {
		request, cancel := context.WithTimeout(ctx, s.Timeout)
		err := conn.Ping(request)
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			confirmed, misses = true, 0
		} else if confirmed {
			misses++
			authlog.Event("signaling-ping-missed", map[string]any{"consecutive": misses, "class": authlog.ErrorClass(err)})
			if misses >= s.Misses {
				return ErrUnresponsive
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
