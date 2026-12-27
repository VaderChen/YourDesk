package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type handlerPeer struct {
	done     chan struct{}
	handlers map[string]func(context.Context, json.RawMessage) (any, error)
}

func (p *handlerPeer) Done() <-chan struct{} { return p.done }
func (p *handlerPeer) RegisterCommandParams(name string, handler func(context.Context, json.RawMessage) (any, error)) error {
	p.handlers[name] = handler
	return nil
}
func (p *handlerPeer) RegisterCommandWindow(name string, _ int, handler func(context.Context, json.RawMessage) (any, error)) error {
	return p.RegisterCommandParams(name, handler)
}

// 被控端停住過久時操作只是逾期，連線仍在；回報為連線結束會使連線端停用命令列而不重試。
func TestExpiredCommandIsNotReportedAsDisconnected(t *testing.T) {
	if !Available() {
		t.Skip("目前身分不允許遠端 Shell")
	}
	for _, action := range []string{"read", "write", "resize", "open"} {
		for name, expireAt := range map[string]int{"執行前": 1, "等待期間": 2} {
			peer := &handlerPeer{done: make(chan struct{}), handlers: map[string]func(context.Context, json.RawMessage) (any, error){}}
			ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(time.Hour))
			checks := 0
			register(peer, func() bool {
				if checks++; checks == expireAt {
					cancel()
				}
				return true
			}, func(bool) { t.Error("逾期的操作開啟了命令列") })
			if _, err := peer.handlers["terminal."+action](ctx, nil); !errors.Is(err, context.Canceled) {
				t.Errorf("%s %s：%v", action, name, err)
			}
			close(peer.done)
		}
	}
	peer := &handlerPeer{done: make(chan struct{}), handlers: map[string]func(context.Context, json.RawMessage) (any, error){}}
	register(peer, func() bool { return false }, func(bool) {})
	if _, err := peer.handlers["terminal.read"](context.Background(), nil); err == nil || err.Error() != "遠端連線已結束" {
		t.Error("未授權時沒有回報連線結束", err)
	}
	close(peer.done)
}
