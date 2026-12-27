package commandsession

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"yourdesk/internal/agentremote"
	"yourdesk/internal/p2p"
	"yourdesk/internal/textpack"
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
func (p *relayPeer) CallCommandPatient(_ context.Context, method string, params json.RawMessage) (p2p.CommandResponse, error) {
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

type waitingPeer struct {
	arrived chan struct{}
	writes  chan string
	reads   int
}

func (p *waitingPeer) CommandWindow(method string) int {
	return map[string]int{terminalRead: 2}[method]
}
func (p *waitingPeer) CallCommandPatient(ctx context.Context, method string, params json.RawMessage) (p2p.CommandResponse, error) {
	if method != terminalRead {
		p.writes <- string(params)
		return p2p.CommandResponse{Result: params}, nil
	}
	if p.reads++; p.reads == 1 {
		return p2p.CommandResponse{}, fmt.Errorf("%w：%w", p2p.ErrCommandInterrupted, context.DeadlineExceeded)
	}
	select {
	case <-p.arrived:
		return p2p.CommandResponse{Result: params}, nil
	case <-ctx.Done():
		return p2p.CommandResponse{}, ctx.Err()
	}
}

// 被控端等待輸出時，輸入仍須立即送達；短暫逾時的讀取重試一次，不視為命令列中斷。
func TestCommandRelayTypesWhileReadWaits(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	peer := &waitingPeer{arrived: make(chan struct{}), writes: make(chan string, 2)}
	replies := make(chan agentremote.Response, 3)
	relay := newCommandRelay(ctx, peer, "terminal.", false, func(_ agentremote.Request, out agentremote.Response) { replies <- out })
	for _, request := range relayRequests(terminalRead, "terminal.write", "terminal.write") {
		relay.dispatch(request)
	}
	for _, want := range []string{"1", "2"} {
		select {
		case got := <-peer.writes:
			if got != want {
				t.Fatalf("輸入順序：%s，應為 %s", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("等待輸出的讀取阻擋了輸入")
		}
	}
	close(peer.arrived)
	for range 3 {
		select {
		case out := <-replies:
			if out.Error != "" {
				t.Fatalf("%+v", out)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("沒有回覆")
		}
	}
	if peer.reads != 2 {
		t.Fatalf("讀取 %d 次", peer.reads)
	}
}

type expiringPeer struct {
	calls  map[string]int
	expire int
	legacy bool // build 0945 以前的命令列把逾期說成連線已結束。
}

func (p *expiringPeer) CommandWindow(string) int { return 0 }
func (p *expiringPeer) CallCommandPatient(_ context.Context, method string, params json.RawMessage) (p2p.CommandResponse, error) {
	if p.calls[method]++; p.calls[method] <= p.expire {
		if p.legacy {
			return p2p.CommandResponse{Code: "failed", Error: "遠端連線已結束"}, errors.New("failed：遠端連線已結束")
		}
		return p2p.CommandResponse{Code: "expired"}, fmt.Errorf("%w：expired", p2p.ErrCommandInterrupted)
	}
	return p2p.CommandResponse{Result: params}, nil
}

// 被控端回報逾期時尚未執行；可重複的操作重試數次，刪除等操作不重試。
func TestCommandRelayRetriesExpiredRequests(t *testing.T) {
	for _, test := range []struct {
		action        string
		expire, calls int
		fails         bool
	}{
		{"xfer.read", 1, 2, false}, {"xfer.write", 3, 4, false}, {"xfer.commit", 2, 3, false}, {"xfer.begin", 1, 2, false},
		{"xfer.read", 99, 4, true}, // 舊版被控端的時鐘不符時立即回覆逾期，不可一直重試。
		{"xfer.mkdir", 1, 1, true}, {"xfer.remove", 1, 1, true}, {"terminal.close", 1, 1, true},
		{"terminal.write", 2, 3, false}, {"terminal.resize", 1, 2, false},
	} {
		peer := &expiringPeer{calls: map[string]int{}, expire: test.expire}
		relay := &commandRelay{ctx: t.Context(), peer: peer, prefix: strings.SplitAfter(test.action, ".")[0]}
		out := relay.call(relayRequests(test.action)[0])
		if peer.calls[test.action] != test.calls || (out.Error != "") != test.fails {
			t.Errorf("%s 逾期 %d 次：呼叫 %d 次，回覆 %+v", test.action, test.expire, peer.calls[test.action], out)
		}
	}
}

func TestCommandRelayRecognizesLegacyExpiry(t *testing.T) {
	for _, action := range []string{terminalRead, "terminal.write", "terminal.close"} {
		peer := &expiringPeer{calls: map[string]int{}, expire: 1, legacy: true}
		relay := &commandRelay{ctx: t.Context(), peer: peer, prefix: "terminal."}
		out := relay.call(relayRequests(action)[0])
		if retried := peer.calls[action] == 2; retried != repeatable[action] || (out.Error == "") != retried {
			t.Errorf("%s：呼叫 %d 次，回覆 %+v", action, peer.calls[action], out)
		}
	}
}

type refusingPeer struct{ code string }

func (p refusingPeer) CommandWindow(string) int { return 0 }
func (p refusingPeer) CallCommandPatient(context.Context, string, json.RawMessage) (p2p.CommandResponse, error) {
	return p2p.CommandResponse{Code: p.code, Error: "輸入過快，請重新連線。"}, fmt.Errorf("%s：輸入過快，請重新連線。", p.code)
}

// 命令列視窗以整句文字查詢翻譯並直接顯示，不可帶有內部代碼。
func TestTerminalErrorIsShownWithoutInternalCode(t *testing.T) {
	relay := &commandRelay{ctx: t.Context(), peer: refusingPeer{"failed"}, prefix: "terminal."}
	out := relay.call(agentremote.Request{ID: "1", Action: "terminal.write", Expires: time.Now().Add(time.Minute).UnixMilli()})
	if out.Error != "輸入過快，請重新連線。" || out.Code != "failed" {
		t.Fatalf("%+v", out)
	}
}

// 只有命令列頁面的讀取才要求壓縮；MCP 刻意只取少量，且舊版被控端會忽略這個欄位。
func TestTerminalReadsAreUnpacked(t *testing.T) {
	text := bytes.Repeat([]byte("compile package ok\r\n"), 2000)
	_, packed := textpack.Pack(text, 11<<10)
	for _, tc := range []struct {
		name, params string
		result       map[string]any
		wantPacked   bool
		wantError    bool
	}{
		{"window", `{"ack":3,"wait":2000,"limit":11264}`, map[string]any{"data": nil, "packed": packed, "sequence": 4}, true, false},
		{"older host", `{"ack":3,"wait":2000,"limit":11264}`, map[string]any{"data": text, "sequence": 4}, true, false},
		{"MCP", `{"ack":3}`, map[string]any{"data": text, "sequence": 4}, false, false},
		{"damaged", `{"limit":11264}`, map[string]any{"packed": packed[:100], "sequence": 4}, true, true},
	} {
		peer := &scriptedPeer{result: tc.result}
		out := relayOne(t, peer, "terminal.", agentremote.Request{ID: "1", Action: terminalRead, Params: json.RawMessage(tc.params), Expires: time.Now().Add(time.Minute).UnixMilli()})
		var sent struct {
			Ack    int
			Packed bool
		}
		if json.Unmarshal(peer.params, &sent) != nil || sent.Packed != tc.wantPacked {
			t.Errorf("%s: sent %s", tc.name, peer.params)
		}
		if tc.wantError {
			if out.Error == "" {
				t.Errorf("%s: %s", tc.name, out.Result)
			}
			continue
		}
		var got struct {
			Data     []byte
			Packed   []byte
			Sequence int
		}
		if out.Error != "" || json.Unmarshal(out.Result, &got) != nil || !bytes.Equal(got.Data, text) || got.Packed != nil || got.Sequence != 4 {
			t.Errorf("%s: %q, %d bytes, sequence %d", tc.name, out.Error, len(got.Data), got.Sequence)
		}
	}
}

type scriptedPeer struct {
	result map[string]any
	params json.RawMessage
}

func (p *scriptedPeer) CommandWindow(string) int { return 2 }
func (p *scriptedPeer) CallCommandPatient(_ context.Context, _ string, params json.RawMessage) (p2p.CommandResponse, error) {
	p.params = params
	result, err := json.Marshal(p.result)
	return p2p.CommandResponse{Result: result}, err
}

func relayOne(t *testing.T, peer commandPeer, prefix string, request agentremote.Request) agentremote.Response {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	return newCommandRelay(ctx, peer, prefix, false, func(agentremote.Request, agentremote.Response) {}).call(request)
}
