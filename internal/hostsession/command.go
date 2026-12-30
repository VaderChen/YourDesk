package hostsession

import (
	"context"
	"fmt"
	"sync/atomic"
	"yourdesk/internal/cpulimit"
	"yourdesk/internal/filetransfer"
	"yourdesk/internal/framepool"
	"yourdesk/internal/p2p"
	"yourdesk/internal/remotedata"
	"yourdesk/internal/signaling"
	"yourdesk/internal/terminal"
)

// 同一個 Host 的無桌面分支，在建立任何圖像資源之前選用。
func commandSession(ctx context.Context, sig *signaling.Client, options Options) error {
	peer, err := p2p.NewHostWithTransport(ctx, sig, options.Transport, func(p2p.Control) {}, p2p.HostOptions{FilesOnly: !options.DisableRemoteData, Admit: func(bool) (p2p.Refusal, error) { return admit(true) }})
	if err != nil {
		return err
	}
	defer peer.Close()
	if !activeSession.CompareAndSwap(false, true) {
		return errBusy
	}
	defer activeSession.Store(false)
	defer cpulimit.Limit()() // 取得使用權後才限制，不影響同一程序中仍有畫面的連線。
	defer framepool.SpaceGarbage()()
	incomingPeer.Store(peer)
	defer incomingPeer.CompareAndSwap(peer, nil)
	var authorized atomic.Bool
	authorized.Store(true)
	defer authorized.Store(false)
	if !options.DisableRemoteData {
		filetransfer.Register(peer, authorized.Load)
		if !peer.FilesOnly() {
			terminal.Register(peer, authorized.Load, func(bool) {})
			remotedata.Register(peer, authorized.Load)
		}
	}
	_ = peer.RegisterCommand("session.capabilities", func(context.Context) (any, error) {
		return map[string]any{"schema": 1, "desktop": false, "terminal": !peer.FilesOnly() && terminal.Available(), "clipboard": false, "files": !options.DisableRemoteData}, nil
	})
	generation := incomingGeneration.Add(1)
	connected := false
	defer func() {
		if connected {
			if options.OnState != nil {
				options.OnState("disconnected")
			}
			fmt.Printf("YOURDESK_UI_EVENT {\"event\":\"host-disconnected\",\"session\":%d}\n", generation)
		}
	}()
	select {
	case <-ctx.Done():
		return nil
	case <-peer.Done():
		return nil
	case <-peer.Opened():
	}
	connected = true
	if options.OnState != nil {
		options.OnState("connected")
	}
	fmt.Printf("YOURDESK_UI_EVENT {\"event\":\"host-connected\",\"session\":%d}\n", generation)
	// 桌面 Viewer 即使跳過 Server 查詢，仍會從已驗證的 P2P 通道收到能力限制。
	// 控制通道可靠且依序；尚未開啟時會先排隊，因此只需送出一次。
	if !peer.FilesOnly() {
		_ = peer.SendControl(p2p.Control{Type: "desktop-unavailable"})
	}
	select {
	case <-ctx.Done():
	case <-peer.Done():
	}
	return nil
}
