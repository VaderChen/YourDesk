package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"yourdesk/internal/agentremote"
	"yourdesk/internal/p2p"
)

// 舊版對端所有指令共用 4 個名額；讀取最多用 3 個，保留一個給其他操作。
const legacyReadWindow = 3

const terminalRead = "terminal.read"

type commandPeer interface {
	CallCommandParams(context.Context, string, json.RawMessage) (p2p.CommandResponse, error)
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
	for {
		res, err := r.peer.CallCommandParams(ctx, req.Action, req.Params)
		// 輸出以序號確認，重讀不會遺失或重複；網路短暫停頓時在期限內再試，不結束命令列。
		if req.Action == terminalRead && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			continue
		}
		return commandAgentResponse(req.ID, res, err)
	}
}
