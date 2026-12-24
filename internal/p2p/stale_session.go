package p2p

import (
	"log/slog"

	"github.com/pion/webrtc/v4"

	"yourdesk/internal/authlog"
)

// yieldWhenStale 在有新連線等候時，讓出已失去對端的工作階段。IP 直連一次只服務一個工作階段；
// 檢視端當掉或換網路後，ICE 約 5 秒判定中斷、再 25 秒才判定失效，而新連線只等待 10 秒。
//
// 中斷表示這段期間沒有收到任何封包，網路緩慢但仍連著的對端不會進入此狀態。
// 沒有等候者時不介入，短暫斷網仍保留原本的 ICE 恢復時間。
func (p *Peer) yieldWhenStale(contended <-chan struct{}) {
	if waitStale(p.Done(), contended, func() bool {
		return p.pc.ICEConnectionState() == webrtc.ICEConnectionStateDisconnected
	}) {
		slog.Warn("原連線已中斷，讓出名額給等候中的新連線")
		authlog.Event("stale-session-yielded", nil)
		p.markClosedReason(disconnectedMessage)
		_ = p.Close()
	}
}

// waitStale 在有等候者且對端已中斷時返回 true，連線自行結束時返回 false。
// 等候者每 200 ms 重試並再次通知，不需要另外計時。
func waitStale(done, contended <-chan struct{}, disconnected func() bool) bool {
	for {
		select {
		case <-done:
			return false
		case <-contended:
			if disconnected() {
				return true
			}
		}
	}
}
