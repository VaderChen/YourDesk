package p2p

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"

	"yourdeskandroid/core/internal/signaling"
)

const (
	// offerGrace 是路徑無法接通時，再等候新 offer 的時間。被控端要 30 秒才會放棄前一次連線並重新註冊，
	// 檢視端若同時開始，兩者只差一兩秒。
	offerGrace = 5 * time.Second
	// offerLimit 限制更換次數。被控端若每次接受後立即結束，每 3 秒就會重新註冊，不可無止盡地跟隨。
	offerLimit = 3
)

// Refusal 是被控端收到有效的回覆，卻無法提供連線的原因。
type Refusal string

const (
	RefusedBusy       Refusal = "busy"
	RefusedPermission Refusal = "permission"
)

var refusalMessages = map[Refusal]string{
	RefusedBusy:       "遠端電腦正由另一台裝置連線中，請稍後再試。",
	RefusedPermission: "遠端電腦尚未允許 YourDesk 控制滑鼠與鍵盤，請先在遠端電腦開啟「輔助使用」權限。",
}

type refusalNotice struct {
	Refused Refusal `json:"refused"`
}

// Refused 回報被控端是否說明了無法連線的原因；立即重試沒有意義。
func (p *Peer) Refused() bool {
	reason := p.DisconnectReason()
	for _, message := range refusalMessages {
		if reason == message {
			return true
		}
	}
	return false
}

// negotiation 保護接通前可能更換的 Peer.pc。
type negotiation struct {
	mu        sync.RWMutex
	reached   bool   // 路徑已接通，不再更換。
	waiting   bool   // 仍可能收到新的 offer。
	switching bool   // 正在依新的 offer 建立連線。
	release   func() // 接通時呼叫，結束與中央服務的連線。
}

// rtc 返回目前使用的連線。
func (p *Peer) rtc() *webrtc.PeerConnection {
	p.negotiation.mu.RLock()
	defer p.negotiation.mu.RUnlock()
	return p.pc
}

// reach 在路徑接通時呼叫；已被取代的連線返回 false。
func (p *Peer) reach(pc *webrtc.PeerConnection) bool {
	p.negotiation.mu.Lock()
	defer p.negotiation.mu.Unlock()
	if p.pc != pc {
		return false
	}
	if !p.negotiation.reached && p.negotiation.release != nil {
		p.negotiation.release()
	}
	p.negotiation.reached = true
	return true
}

// reachedWith 判斷是否已由 pc 接通。
func (p *Peer) reachedWith(pc *webrtc.PeerConnection) bool {
	p.negotiation.mu.RLock()
	defer p.negotiation.mu.RUnlock()
	return p.negotiation.reached && p.pc == pc
}

// unreachable 在 pc 的路徑檢查失敗時呼叫；仍可能收到新的 offer 時延後結束。
func (p *Peer) unreachable(pc *webrtc.PeerConnection) {
	if p.awaitingOffer() {
		time.AfterFunc(offerGrace, func() { p.giveUp(pc) })
		return
	}
	p.giveUp(pc)
}

// giveUp 結束無法接通的 pc；正在換用新的連線時，等到有結果再決定。
func (p *Peer) giveUp(pc *webrtc.PeerConnection) {
	p.negotiation.mu.RLock()
	switching, current := p.negotiation.switching, p.pc == pc
	p.negotiation.mu.RUnlock()
	switch {
	case !current:
	case switching:
		time.AfterFunc(offerGrace/20, func() { p.giveUp(pc) })
	default:
		p.markClosedReason(iceFailureMessage)
		_ = pc.Close()
	}
}

func (p *Peer) awaitingOffer() bool {
	p.negotiation.mu.RLock()
	defer p.negotiation.mu.RUnlock()
	return p.negotiation.waiting && !p.negotiation.reached
}

// replace 改用新的連線並關閉原本的；路徑已接通或工作階段已結束時返回 false。
func (p *Peer) replace(next *webrtc.PeerConnection) bool {
	p.negotiation.mu.Lock()
	defer p.negotiation.mu.Unlock()
	select {
	case <-p.Done():
		return false
	default:
	}
	if p.negotiation.reached {
		return false
	}
	go p.pc.Close() // 關閉會等候尚未完成的 DNS 查詢，不可拖延回覆。
	p.pc = next
	return true
}

// followOffers 在路徑接通前留意中央服務的訊息：被控端重新註冊後的 offer 以 renegotiate 改用它，
// 被控端無法提供連線時立即結束並說明原因。renegotiate 為 nil 時不更換。
//
// 被控端剛斷線或仍在收尾前一次連線時，中央服務保存的 offer 已失效；依它連線要等滿 30 秒才會失敗，
// 期間被控端早已重新註冊。內容相同的 offer 只是定期重新簽署，不必處理。
//
// 接通後關閉 signal。中央服務對每個角色只接受一個登記；留著的話，檢視端換網路或當掉後重新連線會被
// 自己先前的登記擋住，WSS 最長約 70 秒，HTTPS 約 180 秒。
func (p *Peer) followOffers(ctx context.Context, signal *signaling.Client, used string, renegotiate func(transportDescription) error) {
	watching, stop := context.WithCancel(ctx)
	release := func() { stop(); go signal.Close() }
	p.negotiation.mu.Lock()
	p.negotiation.release = release // ctx 結束後才接通時也要釋放。
	reached := p.negotiation.reached
	p.negotiation.waiting = !reached && renegotiate != nil
	p.negotiation.mu.Unlock()
	if reached {
		release()
		return
	}
	go func() {
		defer stop()
		select {
		case <-p.Done():
		case <-watching.Done():
		}
	}()
	go func() {
		set := func(field *bool, value bool) {
			p.negotiation.mu.Lock()
			*field = value
			p.negotiation.mu.Unlock()
		}
		defer set(&p.negotiation.waiting, false)
		replaced := 0
		for {
			e, err := signal.Watch(watching)
			if err != nil || watching.Err() != nil {
				return
			}
			var notice refusalNotice
			if e.Kind == signaling.KindError && e.DecodePayload(&notice) == nil && refusalMessages[notice.Refused] != "" {
				slog.Info("被控端無法提供連線", "reason", notice.Refused)
				if pc := p.rtc(); !p.reachedWith(pc) {
					p.markClosedReason(refusalMessages[notice.Refused])
					_ = pc.Close()
				}
				return
			}
			var next transportDescription
			if renegotiate == nil || replaced == offerLimit || e.Kind != signaling.KindOffer || e.DecodePayload(&next) != nil || next.Transport != nil || next.SDP == used {
				continue
			}
			slog.Info("被控端已重新註冊，改用新的連線資料")
			used = next.SDP
			replaced++
			set(&p.negotiation.switching, true)
			err = renegotiate(next)
			set(&p.negotiation.switching, false)
			if err != nil {
				slog.Warn("無法改用新的連線資料", "error", err)
			}
		}
	}()
}
