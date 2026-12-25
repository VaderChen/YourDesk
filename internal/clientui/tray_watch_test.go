package clientui

import (
	"bufio"
	"fmt"
	"os"
	"testing"
	"time"
)

// 由測試重新執行自身，把標準輸入逐行轉成 Host／Viewer 的事件輸出。
func TestTrayEventHelper(t *testing.T) {
	if os.Getenv("YOURDESK_TRAY_HELPER") == "" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		fmt.Println(scanner.Text())
	}
	os.Exit(0)
}

// 圖示不再定時輪詢；每一種狀態變動都必須自行通知，否則畫面會停在舊狀態。
func TestTrayStateChangesAreNotified(t *testing.T) {
	t.Setenv("YOURDESK_TRAY_HELPER", "1")
	s := &server{children: map[string]*process{}, trayChanged: make(chan struct{}, 1)}
	if _, managed := s.incomingConnected(); managed {
		t.Skip("這台電腦已安裝系統服務，連線狀態由服務提供")
	}
	expect := func(step string, want func(trayState) bool) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case <-s.trayChanged:
				if state, _ := s.readTrayState(); want(state) {
					return
				}
			case <-deadline:
				state, _ := s.readTrayState()
				t.Fatalf("%s 後沒有收到通知：%+v", step, state)
			}
		}
	}
	start := func(kind, site string, args ...string) *process {
		t.Helper()
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := s.start(kind, site, os.Args[0], append([]string{"-test.run=^TestTrayEventHelper$", "--"}, args...)); err != nil {
			t.Fatal(err)
		}
		p := s.children[kind]
		if site != "" {
			p = s.children[kind+":"+site]
		}
		t.Cleanup(func() { _ = p.cmd.Process.Kill(); <-p.done })
		return p
	}
	say := func(p *process, line string) {
		t.Helper()
		if _, err := fmt.Fprintln(p.stdin, line); err != nil {
			t.Fatal(err)
		}
	}

	host := start("host", "")
	expect("Host 啟動", func(v trayState) bool { return v.host == host && !v.incoming })
	say(host, `YOURDESK_UI_EVENT {"event":"host-connected","session":1}`)
	expect("遠端連入", func(v trayState) bool { return v.incoming && v.generation == 1 })
	say(host, `YOURDESK_UI_EVENT {"event":"host-connected","session":2}`)
	expect("換成另一個連線", func(v trayState) bool { return v.incoming && v.generation == 2 })
	say(host, `YOURDESK_UI_EVENT {"event":"host-disconnected","session":2}`)
	expect("遠端離開", func(v trayState) bool { return !v.incoming })

	viewer := start("viewer", "one", "-mcp-managed")
	expect("MCP 連線", func(v trayState) bool { return v.mcp == 1 && !v.mcpVisible })
	say(viewer, `YOURDESK_AGENT_EVENT {"id":"tray-visibility","visible":true}`)
	expect("顯示 MCP 視窗", func(v trayState) bool { return v.mcp == 1 && v.mcpVisible })
	viewer.stdin.Close()
	expect("MCP 連線結束", func(v trayState) bool { return v.mcp == 0 })

	say(host, `YOURDESK_UI_EVENT {"event":"host-connected","session":3}`)
	expect("再次連入", func(v trayState) bool { return v.incoming })
	host.stdin.Close()
	expect("Host 結束", func(v trayState) bool { return v.host == nil && !v.incoming })
}

func TestTrayPollsOnlyForSystemService(t *testing.T) {
	s := &server{children: map[string]*process{}}
	_, managed := s.incomingConnected()
	want := serviceCheckInterval
	if managed {
		want = trayServiceInterval
	}
	if _, wait := s.readTrayState(); wait != want {
		t.Fatalf("補查間隔 %v，預期 %v", wait, want)
	}
	s.trayChange() // 視窗建立前沒有接收端，不得阻擋。
}
