// Package commandsession 建立命令列或檔案傳輸連線，將主介面的操作轉給遠端；沒有視窗、解碼器與剪貼簿同步。
package commandsession

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
	"yourdesk/internal/agentremote"
	"yourdesk/internal/cpulimit"
	"yourdesk/internal/framepool"
	"yourdesk/internal/p2p"
	"yourdesk/internal/parentlink"
	"yourdesk/internal/peertransport"
	"yourdesk/internal/signaling"
)

// setupError 說明連線為何沒有建立完成；沒有記錄原因時請使用者確認網路。
func setupError(reason string) error {
	if reason == "" {
		reason = "遠端連線已結束，請確認網路與遠端裝置後重試。"
	}
	return parentlink.Error(reason)
}

// Run 執行到連線結束；files 為真時只傳檔，不開 Shell。
func Run(address, room string, mode peertransport.Mode, files bool) error {
	defer cpulimit.Limit()()
	defer framepool.SpaceGarbage()()
	method, prefix := "terminal.open", "terminal."
	unsupported := "對方尚未支援命令列，請更新對方的 YourDesk 後再試。"
	if files {
		method, prefix = "xfer.list", "xfer."
		unsupported = "對方尚未支援檔案傳輸，請更新對方的 YourDesk 後再試。"
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	passwords := parentlink.NewInput()
	go func() {
		select {
		case <-passwords.Done:
			cancel()
		case <-ctx.Done():
		}
	}()
	secret, e := passwords.Read(ctx, false)
	if e != nil {
		return e
	}
	var sig *signaling.Client
	if direct, ok := signaling.DirectAddress(room); ok {
		sig, e = signaling.DialDirect(ctx, direct, secret)
	} else {
		sig, e = signaling.Dial(ctx, address, room, signaling.RoleViewer, secret)
	}
	if e != nil {
		return e
	}
	defer sig.Close()
	sig.ResolveSecret = passwords.Resolver()
	setup, end := context.WithTimeout(ctx, 90*time.Second)
	defer end()
	var peer *p2p.Peer
	if files {
		peer, e = p2p.NewFilesViewerWithTransport(setup, sig, mode)
	} else {
		peer, e = p2p.NewViewerWithTransport(setup, sig, mode, func(p2p.Frame) {}, func(p2p.Control) {})
	}
	if e != nil {
		return e
	}
	defer peer.Close()
	parentlink.Emit("authenticated", "")
	tick := time.NewTicker(10 * time.Millisecond) // 使用者正在等待，且只在連線建立期間執行。
	defer tick.Stop()
	// 收到對端的資料後才開始等能力公告；封包被擋或嚴重遺失時，不可誤報為對方版本過舊。
	var answeredAt time.Time
	for !peer.SupportsCommand(method) {
		if answeredAt.IsZero() {
			if peer.Answered() {
				answeredAt = time.Now()
			}
		} else if time.Since(answeredAt) > 8*time.Second {
			return parentlink.Error(unsupported)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-peer.Done():
			return setupError(peer.DisconnectReason())
		case <-setup.Done():
			if answeredAt.IsZero() {
				return setupError("")
			}
			return parentlink.Error(unsupported)
		case <-tick.C:
		}
	}
	parentlink.Emit("frame", "")
	closed := make(chan struct{})
	var closeOnce sync.Once
	relay := newCommandRelay(ctx, peer, prefix, files, func(req agentremote.Request, out agentremote.Response) {
		parentlink.Reply(out)
		if req.Action == "terminal.close" {
			closeOnce.Do(func() { close(closed) })
		}
	})
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-peer.Done():
			return nil
		case <-closed:
			return nil
		case req := <-passwords.Requests:
			relay.dispatch(req)
		}
	}
}

func commandAgentResponse(id string, res p2p.CommandResponse, err error) agentremote.Response {
	out := agentremote.Response{ID: id}
	if err == nil {
		out.Result = res.Result
		return out
	}
	out.Error, out.Code = err.Error(), res.Code
	if errors.Is(err, p2p.ErrCommandInterrupted) {
		out.Code = agentremote.CodeRequestInterrupted
	}
	return out
}
