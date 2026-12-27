package p2p

import (
	"bytes"
	"context"
	"log/slog"
	"time"

	"github.com/pion/webrtc/v4"

	"yourdesk/internal/authlog"
	"yourdesk/internal/peertransport"
	"yourdesk/internal/signaling"
)

const (
	// 檢視端每次嘗試最多等 30 秒，之後便不再視為等候中。
	contenderWait  = 30 * time.Second
	contenderCheck = 200 * time.Millisecond
	// 一般數秒內就能接通；檢視端送出回覆後離開時，不可讓等候者陪著等滿 30 秒。
	setupPatience = 10 * time.Second
	// 對端當掉後約 5 秒才會判定中斷，之後仍連著才是真的有人使用。
	busyAfter = 7 * time.Second
)

// yieldWhenStale 在有新連線等候時，讓出已失去對端的工作階段。被控端一次只服務一個工作階段；
// 檢視端當掉或換網路後，ICE 約 5 秒判定中斷、再 25 秒才判定失效，而新連線只等待 10 秒（直連）或 30 秒。
//
// 中斷表示這段期間沒有收到任何封包，網路緩慢但仍連著的對端不會進入此狀態。
// 沒有等候者時不介入，短暫斷網仍保留原本的 ICE 恢復時間。
func (p *Peer) yieldWhenStale(contended <-chan struct{}) {
	started := time.Now()
	if waitStale(p.Done(), contended, func() bool {
		pc := p.rtc()
		return abandoned(pc.ICEConnectionState(), p.reachedWith(pc) || p.transportMode != peertransport.Native, time.Since(started))
	}) {
		slog.Warn("原連線已中斷，讓出名額給等候中的新連線")
		authlog.Event("stale-session-yielded", nil)
		p.markClosedReason(disconnectedMessage)
		_ = p.Close()
	}
}

// abandoned 判斷是否應讓給等候者。虛擬傳輸接通較久，另有期限，呼叫端視為已接通。
func abandoned(state webrtc.ICEConnectionState, reached bool, age time.Duration) bool {
	return state == webrtc.ICEConnectionStateDisconnected || !reached && age >= setupPatience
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

// watchContenders 經中央服務連線時，新的檢視端會依服務保存的 offer 回覆，不會被拒絕；
// 收到通過密碼驗證的另一份回覆即代表有人等候，並在其等待期間持續通知。原連線仍正常時告知對方忙碌中。
func (p *Peer) watchContenders(signal *signaling.Client, accepted signaling.Envelope) <-chan struct{} {
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-p.Done(); cancel() }()
	contended := make(chan struct{}, 1)
	go func() {
		for {
			e, err := signal.Watch(ctx)
			if err != nil {
				return
			}
			if bytes.Equal(e.Payload, accepted.Payload) {
				continue
			}
			ticker := time.NewTicker(contenderCheck)
			arrived := time.Now()
			for ; time.Since(arrived) < contenderWait && ctx.Err() == nil; <-ticker.C {
				if time.Since(arrived) >= busyAfter && p.rtc().ICEConnectionState() == webrtc.ICEConnectionStateConnected {
					refuse(signal, RefusedBusy)
					break
				}
				select {
				case contended <- struct{}{}:
				default:
				}
			}
			ticker.Stop()
		}
	}()
	return contended
}

// refuse 告知等候中的檢視端無法連線的原因；須在接通之前，之後檢視端不再接收訊息。舊版會略過，等到逾時。
func refuse(signal *signaling.Client, reason Refusal) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = signal.Send(ctx, signaling.KindError, refusalNotice{reason})
}
