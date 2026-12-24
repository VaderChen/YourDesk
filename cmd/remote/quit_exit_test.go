package main

import (
	"bytes"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"yourdesk/internal/peertransport"
	"yourdesk/internal/security"
)

// 由測試重新執行自身，扮演連線中的檢視端；結束方式與 main 相同。
func TestQuitExitHelper(t *testing.T) {
	address := os.Getenv("YOURDESK_QUIT_HELPER")
	if address == "" {
		return
	}
	if err := runCommandSession("", address, peertransport.Native, true); err != nil {
		fatal(err)
	}
	os.Exit(0)
}

// 介面要求結束不是連線失敗：不得送出錯誤事件，也不得以失敗代碼結束。
func TestQuitIsNotReportedAsFailure(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0") // 接受連線但不回應，讓檢視端停在連線階段。
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	reached := make(chan struct{}, 8)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			reached <- struct{}{}
		}
	}()
	secret, err := security.NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestQuitExitHelper$")
	cmd.Env = append(os.Environ(), "YOURDESK_QUIT_HELPER="+l.Addr().String())
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	_, _ = io.WriteString(stdin, `{"secret":"`+secret+`"}`+"\n")
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("檢視端沒有開始連線")
	}
	_, _ = io.WriteString(stdin, "{\"quit\":true}\n")
	if err := cmd.Wait(); err != nil {
		t.Errorf("主動結束回報失敗：%v", err)
	}
	if strings.Contains(output.String(), `"event":"error"`) {
		t.Errorf("主動結束送出錯誤事件：\n%s", output.String())
	}
}
