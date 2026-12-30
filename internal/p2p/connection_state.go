package p2p

import (
	"github.com/pion/webrtc/v4"
	"yourdesk/internal/authlog"
)

const (
	disconnectedMessage = "遠端連線已結束，請確認網路與遠端裝置後重試。"
	iceFailureMessage   = "遠端網路連線恢復逾時，請重新連線。"
	networkMovedMessage = "這台電腦的網路已變更，請重新連線。"
	pingFailureMessage  = "遠端控制通道持續無回應，連線已結束。"
)

// bindConnectionStates 只處理 p 目前使用的連線；已被取代的連線結束時不影響工作階段。
func (p *Peer) bindConnectionStates(pc *webrtc.PeerConnection) {
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		authlog.Event("peer-state", map[string]any{"state": state.String()})
		// 路徑檢查失敗由下方處理；這裡的失敗是加密連線中斷。
		if p.rtc() == pc && (state == webrtc.PeerConnectionStateClosed || state == webrtc.PeerConnectionStateFailed && !p.awaitingOffer()) {
			p.markClosedReason(disconnectedMessage)
		}
	})
	pc.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		authlog.Event("ice-state", map[string]any{"state": state.String()})
		// Disconnected 是可恢復狀態；ICE 持續送出檢查並保留恢復寬限。
		// 只有底層確認 Failed，或本機已換到另一個網路才結束，避免數秒的 Wi-Fi／UDP 中斷永久拆線。
		if state == webrtc.ICEConnectionStateDisconnected && p.paths != nil && p.rtc() == pc {
			go p.leaveLostNetwork(pc)
		}
		if state == webrtc.ICEConnectionStateFailed && p.rtc() == pc {
			p.unreachable(pc)
		}
		if state == webrtc.ICEConnectionStateConnected && p.reach(pc) {
			p.limitSetup()
		}
	})
}

func (p *Peer) markClosedReason(reason string) {
	p.mu.Lock()
	if !p.closed {
		p.disconnectReason = reason
		p.closed = true
	}
	p.mu.Unlock()
	p.doneOnce.Do(func() {
		close(p.done)
		p.commandsInit()
		p.commands.end()
	})
}

// DisconnectReason 在 Done 關閉後保留第一個結束原因；主動 Close 不產生錯誤提示。
func (p *Peer) DisconnectReason() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.disconnectReason
}
