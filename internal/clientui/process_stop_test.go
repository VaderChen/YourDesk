package clientui

import (
	"bufio"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yourdesk/internal/security"
)

// 由測試重新執行自身，扮演連線子程序。
func TestProcessStopHelper(t *testing.T) {
	mode := os.Getenv("YOURDESK_STOP_HELPER")
	if mode == "" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var message struct {
			Quit bool `json:"quit"`
		}
		if mode == "cooperative" && json.Unmarshal(scanner.Bytes(), &message) == nil && message.Quit {
			os.Exit(7)
		}
	}
	time.Sleep(time.Minute) // 管道關閉後仍不結束。
}

func startStopHelper(t *testing.T, mode string) *process {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessStopHelper$")
	cmd.Env = append(os.Environ(), "YOURDESK_STOP_HELPER="+mode)
	p := &process{cmd: cmd, done: make(chan struct{})}
	var err error
	if p.stdin, err = cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p.stdin = newProcessInput(p.stdin) // 與 server.start 相同。
	go func() { _ = cmd.Wait(); close(p.done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-p.done })
	return p
}

func TestProcessStopAsksBeforeKilling(t *testing.T) {
	p := startStopHelper(t, "cooperative")
	p.stop()
	p.stop() // 重複要求不得造成錯誤。
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		t.Fatal("子程序沒有結束")
	}
	if code := p.cmd.ProcessState.ExitCode(); code != 7 {
		t.Fatalf("子程序未自行結束：%d", code)
	}
}

func TestProcessStopKillsUnresponsiveProcess(t *testing.T) {
	p := startStopHelper(t, "stuck")
	started := time.Now()
	p.stop()
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Fatalf("stop 阻擋了呼叫端 %v", elapsed)
	}
	select {
	case <-p.done:
	case <-time.After(processStopGrace + 10*time.Second):
		t.Fatal("沒有回應的子程序未被終止")
	}
	if p.cmd.ProcessState.ExitCode() == 0 {
		t.Fatal("子程序不應正常結束")
	}
}

// 子程序不再讀取管道時須終止，否則介面會一直顯示已連線；仍在執行的不受影響。
func TestStalledProcessIsEnded(t *testing.T) {
	p, healthy := startStopHelper(t, "stuck"), startStopHelper(t, "stuck")
	input := p.stdin.(*processInput)
	go p.endWhenStalled(input, 100*time.Millisecond)
	go healthy.endWhenStalled(healthy.stdin.(*processInput), 0)
	close(input.stalled)
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		t.Fatal("沒有回應的子程序未被終止")
	}
	select {
	case <-healthy.done:
		t.Fatal("終止了正常的子程序")
	default:
	}
}

// 回覆代表程序已結束，呼叫端可以立即重新啟動；等待期間不得占住鎖而卡住其他要求。
func TestStopRequestWaitsWithoutHoldingLock(t *testing.T) {
	p := startStopHelper(t, "stuck")
	s := &server{token: "stop", children: map[string]*process{"viewer:one": p}}
	answered := make(chan int, 1)
	go func() {
		r := httptest.NewRequest("POST", "/api/stop", strings.NewReader(`{"key":"viewer:one"}`))
		r.Header.Set("X-YourDesk-Token", "stop")
		w := httptest.NewRecorder()
		s.api(w, r)
		answered <- w.Code
	}()
	time.Sleep(200 * time.Millisecond)
	locked := make(chan struct{})
	go func() { s.mu.Lock(); s.mu.Unlock(); close(locked) }() //nolint:staticcheck // 只確認鎖可以取得。
	select {
	case <-locked:
	case <-time.After(time.Second):
		t.Fatal("等待程序結束時占住鎖")
	}
	select {
	case <-answered:
		t.Fatal("程序仍在執行就回覆")
	default:
	}
	select {
	case code := <-answered:
		if code != 200 {
			t.Fatalf("HTTP %d", code)
		}
	case <-time.After(processStopGrace + 10*time.Second):
		t.Fatal("程序結束後沒有回覆")
	}
	select {
	case <-p.done:
	default:
		t.Fatal("回覆時程序尚未結束")
	}
}

// 關閉視窗後馬上再開同一站台時，舊程序仍在收尾；新的要求應等它結束，不得回報已在執行。
func TestStartWaitsForStoppingProcess(t *testing.T) {
	secret, err := security.NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	for path, key := range map[string]string{"viewer/start": "viewer:one", "quick/start": "quick"} {
		target := map[string]string{"viewer:one": `"id":"one"`, "quick": `"room":"room"`}[key]
		t.Run(path, func(t *testing.T) {
			p := startStopHelper(t, "cooperative")
			s := &server{token: "start", children: map[string]*process{key: p}, library: Library{Sites: []Site{{ID: "one", Name: "One", Room: "room"}}}, executable: filepath.Join(t.TempDir(), "missing", "app")}
			go func() { <-p.done; s.mu.Lock(); delete(s.children, key); s.mu.Unlock() }()
			start := func() string {
				r := httptest.NewRequest("POST", "/api/"+path, strings.NewReader(`{`+target+`,"secret":"`+secret+`"}`))
				r.Header.Set("X-YourDesk-Token", "start")
				w := httptest.NewRecorder()
				s.api(w, r)
				return w.Body.String()
			}
			if reply := start(); !strings.Contains(reply, "已在執行") {
				t.Fatalf("執行中的站台被重複啟動：%s", reply)
			}
			p.stop()
			if reply := start(); strings.Contains(reply, "已在執行") || !strings.Contains(reply, "找不到執行檔") {
				t.Fatalf("未等待舊程序結束：%s", reply)
			}
		})
	}
}

// 檔案區塊的額度不得大於控制佇列，否則管道短暫停頓就會讓傳輸中斷。
func TestProcessInputHoldsEveryPendingFileRequest(t *testing.T) {
	pipe := newStalledProcessPipe()
	input := newProcessInput(pipe)
	defer input.Close()
	for i := range 2*fileBlockLimit + fileOtherLimit {
		if _, err := input.Write([]byte("{}\n")); err != nil {
			t.Fatalf("第 %d 個要求被拒絕：%v", i+1, err)
		}
	}
}
