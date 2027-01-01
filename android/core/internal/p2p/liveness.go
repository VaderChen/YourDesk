package p2p

import (
	"context"
	"log/slog"
	"time"
)

// startLiveness 在控制通道開啟後確認被控端仍有回應。ICE 仍存活不代表資料可以往返：被封住的連線每秒仍會
// 通過一個封包，手機會一直顯示已連線。被控端平時就會定期詢問，因此只在沒有收到時才送出。
func (p *Peer) startLiveness() {
	p.livenessOnce.Do(func() {
		go func() {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go func() {
				select {
				case <-p.Done():
					cancel()
				case <-ctx.Done():
				}
			}()
			_, previous := p.TrafficBytes()
			monitorLiveness(ctx, func() bool { return p.Connected() && p.SupportsCommand("ping") }, func(ctx context.Context) error {
				if p.heard.recent(time.Now()) {
					return nil
				}
				return livenessResult(p.CallCommand(ctx, "ping"))
			}, func() {
				slog.Error("P2P 控制通道超過恢復寬限仍無回應，結束失效連線")
				p.markClosedReason(pingFailureMessage)
				_ = p.Close()
			}, func() bool {
				_, received := p.TrafficBytes()
				progress := received > previous
				previous = received
				return progress
			})
		}()
	})
}
