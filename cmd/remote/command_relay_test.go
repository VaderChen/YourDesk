package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"yourdesk/internal/agentremote"
	"yourdesk/internal/p2p"
)

// relayPeer 模擬被控端的名額限制：共用名額用盡時拒絕，與 p2p 的行為相同。
type relayPeer struct {
	windows map[string]int
	delay   time.Duration

	mu     sync.Mutex
	active map[string]int
	peak   map[string]int
	order  []string
	busy   int
}

func (p *relayPeer) CommandWindow(method string) int { return p.windows[method] }
func (p *relayPeer) CallCommandParams(_ context.Context, method string, params json.RawMessage) (p2p.CommandResponse, error) {
	lane, limit := "shared", 4
	if window := p.windows[method]; window > 0 {
		lane, limit = method, window
	}
	p.mu.Lock()
	if p.active == nil {
		p.active, p.peak = map[string]int{}, map[string]int{}
	}
	if p.active[lane] >= limit {
		p.busy++
		p.mu.Unlock()
		return p2p.CommandResponse{}, errors.New("對端忙碌")
	}
	p.active[lane]++
	p.active[method+"#"]++
	p.peak[method] = max(p.peak[method], p.active[method+"#"])
	p.order = append(p.order, method+string(params))
	p.mu.Unlock()
	time.Sleep(p.delay)
	p.mu.Lock()
	p.active[lane]--
	p.active[method+"#"]--
	p.mu.Unlock()
	return p2p.CommandResponse{Result: params}, nil
}

func relayAll(t *testing.T, peer *relayPeer, prefix string, files bool, requests []agentremote.Request) map[string]agentremote.Response {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	replies := make(chan agentremote.Response, len(requests))
	relay := newCommandRelay(ctx, peer, prefix, files, func(_ agentremote.Request, out agentremote.Response) { replies <- out })
	go func() {
		for _, request := range requests {
			relay.dispatch(request)
		}
	}()
	out := map[string]agentremote.Response{}
	for range requests {
		select {
		case reply := <-replies:
			out[reply.ID] = reply
		case <-time.After(5 * time.Second):
			t.Fatal("轉送沒有完成")
		}
	}
	return out
}

func relayRequests(actions ...string) []agentremote.Request {
	var out []agentremote.Request
	for i, action := range actions {
		id := strconv.Itoa(i)
		out = append(out, agentremote.Request{ID: id, Action: action, Params: json.RawMessage(id), Expires: time.Now().Add(time.Minute).UnixMilli()})
	}
	return out
}

func TestCommandRelayStaysWithinLegacyHostLimit(t *testing.T) {
	peer := &relayPeer{delay: 2 * time.Millisecond}
	var actions []string
	for range 20 {
		actions = append(actions, "xfer.read", "xfer.write", "xfer.read")
	}
	requests := relayRequests(actions...)
	for id, reply := range relayAll(t, peer, "xfer.", true, requests) {
		if reply.Error != "" || string(reply.Result) != id {
			t.Fatalf("回覆對應錯誤：%s %+v", id, reply)
		}
	}
	if peer.busy != 0 || peer.peak["xfer.read"] != legacyReadWindow || peer.peak["xfer.write"] != 1 {
		t.Fatalf("舊版名額：busy=%d peak=%v", peer.busy, peer.peak)
	}
	// 舊版被控端的寫入必須依送出順序逐一執行。
	var writes, want []string
	for _, item := range peer.order {
		if item[:10] == "xfer.write" {
			writes = append(writes, item)
		}
	}
	for _, request := range requests {
		if request.Action == "xfer.write" {
			want = append(want, request.Action+string(request.Params))
		}
	}
	if !slices.Equal(writes, want) {
		t.Fatalf("寫入順序改變：%v", writes)
	}
}

func TestCommandRelayUsesAdvertisedWindows(t *testing.T) {
	peer := &relayPeer{delay: 5 * time.Millisecond, windows: map[string]int{"xfer.read": 8, "xfer.write": 8}}
	var actions []string
	for range 40 {
		actions = append(actions, "xfer.read", "xfer.write", "xfer.list")
	}
	relayAll(t, peer, "xfer.", true, relayRequests(actions...))
	if peer.busy != 0 || peer.peak["xfer.read"] < 5 || peer.peak["xfer.read"] > 8 || peer.peak["xfer.write"] < 5 || peer.peak["xfer.write"] > 8 || peer.peak["xfer.list"] != 1 {
		t.Fatalf("busy=%d peak=%v", peer.busy, peer.peak)
	}
}

// 終端機輸入有先後意義，即使對端公告額度也必須逐一執行。
func TestCommandRelayKeepsTerminalSerial(t *testing.T) {
	peer := &relayPeer{delay: time.Millisecond, windows: map[string]int{"terminal.write": 8}}
	requests := relayRequests("terminal.write", "terminal.read", "terminal.write", "terminal.resize", "terminal.write", "xfer.read")
	replies := relayAll(t, peer, "terminal.", false, requests)
	if want := []string{"terminal.write0", "terminal.read1", "terminal.write2", "terminal.resize3", "terminal.write4"}; !slices.Equal(peer.order, want) {
		t.Fatalf("順序：%v", peer.order)
	}
	if replies["5"].Error == "" {
		t.Fatal("終端機連線接受了檔案操作")
	}
}
