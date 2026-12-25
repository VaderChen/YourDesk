package main

import (
	"bufio"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"yourdesk/internal/agentremote"
	"yourdesk/internal/agentvideo"
	"yourdesk/internal/p2p"
)

// 背景連線在操作抵達時處理：保留最短間隔，並先套用已完成的視野切換。
func TestHiddenAgentHandlesRequestsInOrder(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = write
	defer func() { os.Stdout = stdout; write.Close(); read.Close() }()
	type reply struct {
		line string
		at   time.Time
	}
	replies := make(chan reply, 8)
	go func() {
		for lines := bufio.NewScanner(read); lines.Scan(); {
			if strings.HasPrefix(lines.Text(), agentremote.Prefix) {
				replies <- reply{lines.Text(), time.Now()}
			}
		}
	}()
	requests := make(chan agentremote.Request, 8)
	g := &game{peer: &p2p.Peer{}, agentHeadless: true, agentRequests: requests, agentVideoResults: make(chan agentVideoResult, 1)}
	send := func(id, action string) {
		requests <- agentremote.Request{ID: id, Action: action, Expires: time.Now().Add(time.Minute).UnixMilli()}
	}
	for _, id := range []string{"a", "b", "c"} {
		send(id, "hide")
	}
	shown := make(chan bool, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go func() { shown <- g.runAgentHidden(ctx) }()
	var first, last time.Time
	for i, id := range []string{"a", "b", "c"} {
		select {
		case out := <-replies:
			if !strings.Contains(out.line, `"id":"`+id+`"`) {
				t.Fatalf("回覆順序：%s，應為 %s", out.line, id)
			}
			if i == 0 {
				first = out.at
			}
			last = out.at
		case <-ctx.Done():
			t.Fatal("沒有回覆")
		}
	}
	if gap := last.Sub(first); gap < agentActionGap*3/2 {
		t.Fatalf("三個操作只相隔 %s", gap)
	}
	time.Sleep(2 * agentActionGap)
	send("d", "show")
	select {
	case ok := <-shown:
		if !ok || g.agentHeadless {
			t.Fatal("沒有切換為顯示視窗")
		}
	case <-ctx.Done():
		t.Fatal("顯示要求沒有處理")
	}
	// 結果與操作同時抵達時，操作須看到切換後的視野。
	for view := uint64(1); view <= 20; view++ {
		g.agentHeadless, g.agentShow = true, false
		g.agentVideoResults <- agentVideoResult{state: agentvideo.State{ViewID: view}}
		send("e", "show")
		if !g.runAgentHidden(ctx) || g.agentViewID != view {
			t.Fatalf("操作早於視野切換：%d，應為 %d", g.agentViewID, view)
		}
		for range 2 {
			<-replies
		}
	}
}
