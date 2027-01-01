package p2p

import (
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	disconnectedMessage = "遠端連線已結束，請確認網路與遠端裝置後重試。"
	iceFailureMessage   = "遠端網路連線恢復逾時，請重新連線。"
	pingFailureMessage  = "遠端控制通道持續無回應，連線已結束。"
	networkMovedMessage = "這台裝置的網路已變更，請重新連線。"
)

// bindConnectionStates 只處理 p 目前使用的連線；已被取代的連線結束時不影響工作階段。
func (p *Peer) bindConnectionStates(pc *webrtc.PeerConnection) {
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		// 路徑檢查失敗由下方處理；這裡的失敗是加密連線中斷。
		if p.rtc() == pc && (state == webrtc.PeerConnectionStateClosed || state == webrtc.PeerConnectionStateFailed && !p.awaitingOffer()) {
			p.markClosedReason(disconnectedMessage)
		}
	})
	pc.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		// Disconnected 是可恢復狀態；ICE 持續送出檢查並保留恢復寬限。
		// 只有底層確認 Failed，或對外位址已改變才結束，避免數秒的 Wi-Fi／UDP 中斷永久拆線。
		if state == webrtc.ICEConnectionStateDisconnected && p.public != nil && p.rtc() == pc {
			go p.leaveLostNetwork(pc)
		}
		if state == webrtc.ICEConnectionStateFailed && p.rtc() == pc {
			p.unreachable(pc)
		}
		if state == webrtc.ICEConnectionStateConnected && p.reach(pc) {
			p.public.follow()
			p.limitSetup()
		}
	})
}

// leaveLostNetwork 在路徑中斷期間確認對外位址是否已改變。這時原連線無法恢復，提早結束，
// 不必等 ICE 在 30 秒後判定失效。
func (p *Peer) leaveLostNetwork(pc *webrtc.PeerConnection) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	p.public.interrupted()
	for since := (time.Time{}); ; {
		select {
		case <-p.Done():
			return
		case <-ticker.C:
		}
		if pc.ICEConnectionState() != webrtc.ICEConnectionStateDisconnected {
			return
		}
		if !p.public.changed() {
			since = time.Time{}
			continue
		}
		if since.IsZero() {
			since = time.Now()
		}
		if time.Since(since) >= readdressedGrace {
			p.markClosedReason(networkMovedMessage)
			_ = p.Close()
			return
		}
	}
}

func (p *Peer) markClosedReason(reason string) {
	p.mu.Lock()
	if !p.closed {
		p.disconnectReason = reason
		p.closed = true
	}
	p.mu.Unlock()
	p.doneOnce.Do(func() { close(p.done) })
}

// DisconnectReason 在 Done 關閉後保留第一個結束原因；主動 Close 不產生錯誤提示。
func (p *Peer) DisconnectReason() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.disconnectReason
}
