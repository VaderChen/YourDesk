package p2p

import (
	"log/slog"
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	// 路徑接通後，加密交握與資料通道也須在期限內完成。函式庫對這兩步沒有期限：有些防火牆放行路徑檢查、
	// 卻擋下其後的封包，兩端會一直停在連線中，IP 直連的被控端也無法接受其他連線。
	setupLimit          = 30 * time.Second
	setupFailureMessage = "已找到遠端裝置，但加密連線未能建立。請確認防火牆設定後重試。"
)

// limitSetup 在路徑接通時呼叫；中斷後恢復不重新計算。
func (p *Peer) limitSetup() {
	p.setupOnce.Do(func() { p.endUnlessAnswered(setupLimit) })
}

// endUnlessAnswered 於期限到時仍未收到對端的回應就結束連線。
func (p *Peer) endUnlessAnswered(limit time.Duration) {
	go func() {
		timer := time.NewTimer(limit)
		defer timer.Stop()
		select {
		case <-p.done:
			return
		case <-timer.C:
		}
		if p.Answered() {
			return
		}
		slog.Warn("網路路徑已接通，但加密連線未在期限內完成", "limit", limit)
		p.markClosedReason(setupFailureMessage)
		_ = p.Close()
	}()
}

// Answered 回報資料通道是否真的收到過對端的封包。初始參數隨連線描述交換時，
// 建立通道的一端不必等對端回應就會顯示通道已開啟，因此不能只看通道狀態。
func (p *Peer) Answered() bool {
	p.mu.RLock()
	control := p.control
	p.mu.RUnlock()
	if control == nil || control.ReadyState() != webrtc.DataChannelStateOpen {
		return false
	}
	for _, stat := range p.rtc().GetStats() {
		if s, ok := stat.(webrtc.SCTPTransportStats); ok {
			return s.BytesReceived > 0
		}
	}
	return false
}
