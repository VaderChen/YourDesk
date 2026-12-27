//go:build darwin || linux

package clientui

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"testing"
	"time"

	"yourdesk/internal/commandsession"
	"yourdesk/internal/hostsession"
	"yourdesk/internal/security"
	"yourdesk/internal/signaling"
)

// 介面結束連線程序時，被控端必須立即得知，不能等存活偵測逾時才釋放舊連線。
func TestStoppedViewerNotifiesHost(t *testing.T) {
	binary := os.Getenv("YOURDESK_TERMINAL_SMOKE_BINARY")
	if binary == "" {
		t.Skip("需指定 Client binary")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("YOURDESK_AUTH_LOG_DIR", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	l.Close()
	secretText, _ := security.NewSecret()
	secret, _ := security.DecodeSecret(secretText)
	states := make(chan string, 8)
	go signaling.ListenDirect(ctx, address, secret, func(c context.Context, s *signaling.Client) {
		_ = hostsession.Stream(c, s, hostsession.Options{Headless: true, OnState: func(state string) { states <- state }})
	})
	time.Sleep(300 * time.Millisecond)
	app := &server{children: map[string]*process{}, viewerClosed: make(chan struct{}, 8), connected: make(chan struct{}, 8)}
	for _, mode := range []string{"-file-transfer", "-terminal"} {
		app.mu.Lock()
		if err := app.start("viewer", "one", binary, []string{commandsession.Argument, "-room", address, "-secret-stdin", mode}); err != nil {
			app.mu.Unlock()
			t.Fatal(err)
		}
		p := app.children["viewer:one"]
		p.fileConnection = true
		err = json.NewEncoder(p.stdin).Encode(map[string]string{"secret": secretText})
		app.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if state := <-states; state != "connected" {
			t.Fatal(state)
		}
		time.Sleep(500 * time.Millisecond)
		started := time.Now()
		p.stop()
		<-p.done
		exited := time.Since(started)
		app.mu.Lock()
		if code := p.cmd.ProcessState.ExitCode(); code != 0 || app.notice != "" {
			t.Errorf("%s：主動結束被當成連線失敗：代碼 %d，提示 %q", mode, code, app.notice)
		}
		app.mu.Unlock()
		select {
		case state := <-states:
			t.Logf("%s：程序 %v 結束，被控端 %v 得知（%s）", mode, exited.Round(time.Millisecond), time.Since(started).Round(time.Millisecond), state)
			if elapsed := time.Since(started); elapsed > 3*time.Second {
				t.Errorf("%s：被控端 %v 後才得知連線結束", mode, elapsed)
			}
		case <-time.After(45 * time.Second):
			t.Fatal("被控端未得知連線結束")
		}
	}
}
