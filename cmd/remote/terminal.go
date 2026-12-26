package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
	"yourdesk/internal/agentremote"
	"yourdesk/internal/p2p"
	"yourdesk/internal/peertransport"
	"yourdesk/internal/signaling"
)

// 命令列入口不建立桌面視窗、解碼器或剪貼簿同步。
func runTerminal(address, room string, mode peertransport.Mode) error {
	return runCommandSession(address, room, mode, false)
}

// setupError 說明連線為何沒有建立完成；沒有記錄原因時請使用者確認網路。
func setupError(reason string) error {
	if reason == "" {
		reason = "遠端連線已結束，請確認網路與遠端裝置後重試。"
	}
	return userError(reason)
}

// 傳檔與終端機共用認證與生命週期，但不開 Shell、桌面或剪貼簿。
func runCommandSession(address, room string, mode peertransport.Mode, files bool) error {
	method, prefix := "terminal.open", "terminal."
	unsupported := "對方尚未支援命令列，請更新對方的 YourDesk 後再試。"
	if files {
		method, prefix = "xfer.list", "xfer."
		unsupported = "對方尚未支援檔案傳輸，請更新對方的 YourDesk 後再試。"
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	passwords := newPasswordInput()
	go func() {
		select {
		case <-passwords.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	secret, e := passwords.read(ctx, false)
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
	sig.ResolveSecret = passwords.resolver()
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
	emitUIEvent("authenticated", "")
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
			return userError(unsupported)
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
			return userError(unsupported)
		case <-tick.C:
		}
	}
	emitUIEvent("frame", "")
	closed := make(chan struct{})
	var closeOnce sync.Once
	relay := newCommandRelay(ctx, peer, prefix, files, func(req agentremote.Request, out agentremote.Response) {
		// os.Stdout 的單次寫入由執行階段序列化，同時完成的回覆不會交錯。
		raw, _ := json.Marshal(out)
		fmt.Fprintln(os.Stdout, agentremote.Prefix+string(raw))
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
		case req := <-passwords.agent:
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
