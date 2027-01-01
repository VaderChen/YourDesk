//go:build !windows

package main

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

// 收到系統的結束訊號後必須離開程式；只關閉連線會留下斷線的視窗，自動重新連線時則永遠停在重連中。
func TestViewerExitsOnTermination(t *testing.T) {
	if os.Getenv("YOURDESK_EXIT_CHILD") != "" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
		defer stop()
		go new(game).exitWhenAsked(ctx, make(chan struct{}))
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		time.Sleep(5 * time.Second)
		os.Exit(3)
	}
	child := exec.Command(os.Args[0], "-test.run=^TestViewerExitsOnTermination$")
	child.Env = append(os.Environ(), "YOURDESK_EXIT_CHILD=1")
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("程式沒有結束：%v %s", err, out)
	}
}
