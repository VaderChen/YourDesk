package p2p

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"
)

func TestCommandWindowIsSeparateFromSharedLimit(t *testing.T) {
	a, b := clipboardTestPeers(t, nil)
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	hold := func(ctx context.Context, _ json.RawMessage) (any, error) {
		select {
		case <-release:
			return map[string]bool{"ok": true}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if b.RegisterCommandWindow("test.bad", 0, hold) == nil || b.RegisterCommandWindow("test.bad", maxCommandWindow+1, hold) == nil {
		t.Fatal("接受了無效額度")
	}
	if err := b.RegisterCommandWindow("test.block", 6, hold); err != nil {
		t.Fatal(err)
	}
	if err := b.RegisterCommandParams("test.shared", hold); err != nil {
		t.Fatal(err)
	}
	clipboardEventually(t, func() bool { return a.SupportsCommand("test.shared") && a.CommandWindow("test.block") == 6 })
	if a.CommandWindow("test.shared") != 0 {
		t.Fatal("未公告額度的指令應沿用共用額度")
	}
	results := make(chan error, 10)
	start := func(method string, n int) {
		for range n {
			go func() { _, err := a.CallCommand(context.Background(), method); results <- err }()
		}
	}
	running := func() (int, int) {
		b.commands.mu.Lock()
		defer b.commands.mu.Unlock()
		return b.commands.running["test.block"], b.commands.active
	}
	start("test.block", 6)
	start("test.shared", maxActiveCommands)
	clipboardEventually(t, func() bool { own, shared := running(); return own == 6 && shared == maxActiveCommands })
	for _, method := range []string{"test.block", "test.shared"} {
		if out, err := a.CallCommand(context.Background(), method); err == nil || out.Code != "busy" {
			t.Fatalf("%s 超出額度仍被接受：%+v %v", method, out, err)
		}
	}
	once.Do(func() { close(release) })
	for range 6 + maxActiveCommands {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("指令沒有完成")
		}
	}
	if own, shared := running(); own != 0 || shared != 0 {
		t.Fatalf("名額沒有歸還：%d %d", own, shared)
	}
}

func TestCommandWindowBoundsRemoteValue(t *testing.T) {
	var p Peer
	p.handleCommand(Control{Type: "command-capabilities", CommandCapabilities: &CommandCapabilities{Version: CommandVersion, Windows: map[string]int{"huge": 1 << 20, "negative": -3}}})
	if p.CommandWindow("huge") != maxCommandWindow || p.CommandWindow("negative") != 0 || p.CommandWindow("missing") != 0 {
		t.Fatal("對端公告的額度沒有限制範圍")
	}
}
