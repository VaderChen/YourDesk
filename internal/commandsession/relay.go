package commandsession

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"yourdesk/internal/agentremote"
	"yourdesk/internal/p2p"
	"yourdesk/internal/textpack"
)

// 舊版對端所有指令共用 4 個名額；讀取最多用 3 個，保留一個給其他操作。
const legacyReadWindow = 3

const terminalRead = "terminal.read"

// 對端暫時停住（例如系統忙碌或剛喚醒）時，操作可能在執行前就逾期。
// 這些操作只讀取，或以輸入序號、檔案位置與傳輸憑證確認，重試不會重複執行。
var repeatable = map[string]bool{
	terminalRead: true, "terminal.open": true, "terminal.write": true, "terminal.resize": true,
	"xfer.location": true, "xfer.list": true, "xfer.stat": true, "xfer.read": true,
	"xfer.begin": true, "xfer.resume": true, "xfer.write": true, "xfer.commit": true, "xfer.cancel": true,
}

// 對端連續停住時需要多試幾次；舊版對端因時鐘不符而立即回覆逾期時，不可一直重試。
const expiredAttempts = 4

// expired 判斷對端是否在執行前就逾期。build 0945 以前的命令列把逾期說成連線已結束；
// 連線真的結束時由連線本身得知，不會收到這個回覆。
func expired(res p2p.CommandResponse) bool {
	return res.Code == "expired" || res.Code == "failed" && res.Error == "遠端連線已結束"
}

type commandPeer interface {
	CallCommandPatient(context.Context, string, json.RawMessage) (p2p.CommandResponse, error)
	CommandWindow(string) int
}

// commandRelay 將父程序的操作轉為 P2P 指令。未另外指定的操作逐一執行，維持送出順序；
// 檔案區塊依對端公告的額度同時執行，傳輸速度不受單次往返時間限制。
type commandRelay struct {
	ctx    context.Context
	peer   commandPeer
	prefix string
	reply  func(agentremote.Request, agentremote.Response)
	lanes  map[string]chan agentremote.Request
	serial chan agentremote.Request
}

func newCommandRelay(ctx context.Context, peer commandPeer, prefix string, files bool, reply func(agentremote.Request, agentremote.Response)) *commandRelay {
	r := &commandRelay{ctx: ctx, peer: peer, prefix: prefix, reply: reply, lanes: map[string]chan agentremote.Request{}, serial: make(chan agentremote.Request, 32)}
	go r.run(r.serial)
	if files {
		r.open("xfer.read", max(legacyReadWindow, peer.CommandWindow("xfer.read")))
		// 舊版被控端不保證同時抵達的寫入順序，只能留在逐一執行的佇列。
		if window := peer.CommandWindow("xfer.write"); window > 0 {
			r.open("xfer.write", window)
		}
	} else if peer.CommandWindow(terminalRead) > 0 {
		// 被控端會等到有輸出才回覆；另走一條佇列，等待期間仍可輸入。舊版立即回覆，沿用原本順序。
		r.open(terminalRead, 1)
	}
	return r
}

func (r *commandRelay) open(action string, workers int) {
	lane := make(chan agentremote.Request, 32)
	r.lanes[action] = lane
	for range workers {
		go r.run(lane)
	}
}

func (r *commandRelay) run(lane <-chan agentremote.Request) {
	for {
		select {
		case <-r.ctx.Done():
			return
		case req := <-lane:
			r.reply(req, r.call(req))
		}
	}
}

func (r *commandRelay) dispatch(req agentremote.Request) {
	lane := r.lanes[req.Action]
	if lane == nil {
		lane = r.serial
	}
	select {
	case lane <- req:
	case <-r.ctx.Done():
	}
}

func (r *commandRelay) call(req agentremote.Request) agentremote.Response {
	if !strings.HasPrefix(req.Action, r.prefix) {
		return agentremote.Response{ID: req.ID, Error: "此連線不接受其他模式的操作"}
	}
	ctx, stop := context.WithDeadline(r.ctx, time.UnixMilli(req.Expires))
	defer stop()
	params, packed := req.Params, false
	if req.Action == terminalRead {
		params, packed = requestPacked(params)
	}
	for attempt := 1; ; {
		res, err := r.peer.CallCommandPatient(ctx, req.Action, params)
		if err == nil && packed {
			res.Result, err = textpack.UnpackResult(res.Result)
		}
		if err != nil && ctx.Err() == nil {
			// 舊版對端只等待固定時間；輸出以序號確認，重讀不會遺失或重複，在期限內再試，不結束命令列。
			if req.Action == terminalRead && errors.Is(err, context.DeadlineExceeded) {
				continue
			}
			if attempt < expiredAttempts && expired(res) && repeatable[req.Action] {
				attempt++
				continue
			}
		}
		out := commandAgentResponse(req.ID, res, err)
		// 命令列視窗直接顯示對端的說明；去掉前面的代碼才找得到翻譯。
		if r.prefix == "terminal." && res.Error != "" && out.Code == res.Code {
			out.Error = res.Error
		}
		return out
	}
}

// requestPacked 告知對端可以壓縮輸出。沒有指定上限的讀取（MCP）刻意只取少量，維持原樣；
// 舊版對端會忽略這個欄位。
func requestPacked(params json.RawMessage) (json.RawMessage, bool) {
	var in map[string]json.RawMessage
	if json.Unmarshal(params, &in) != nil || in["limit"] == nil {
		return params, false
	}
	in["packed"] = json.RawMessage("true")
	out, err := json.Marshal(in)
	return out, err == nil
}
