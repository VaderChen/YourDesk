package parentlink

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
	"yourdesk/internal/security"
)

func TestPasswordPipeSmoke(t *testing.T) {
	for _, ending := range []string{"\n", "\r\n"} {
		t.Run("line-ending", func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			previous := os.Stdin
			os.Stdin = r
			defer func() { os.Stdin = previous; r.Close() }()
			password := "test-密碼-123456 "
			payload, _ := json.Marshal(map[string]string{"secret": password})
			if _, err = w.Write(append(payload, []byte(ending)...)); err != nil {
				t.Fatal(err)
			}
			w.Close()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			input := NewInput()
			got, err := input.Read(ctx, false)
			if err != nil {
				t.Fatal(err)
			}
			expected, _ := security.DecodeSecret(password)
			if !bytes.Equal(got, expected) {
				t.Fatal("password changed while passing through stdin")
			}
			// Wait for the scanner to exit before restoring global stdin.
			select {
			case _, open := <-input.values:
				if open {
					t.Fatal("unexpected second input")
				}
			case <-ctx.Done():
				t.Fatal("scanner did not finish")
			}
		})
	}
}

// 定時檢查佇列的一方可能正在等待；通知須在操作放入佇列之後，否則醒來時看不到。
func TestQueuedRunsAfterRequestIsAvailable(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = previous; r.Close() }()
	input := NewInput()
	queued := make(chan int, 1)
	input.Queued = func() { queued <- len(input.Requests) }
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := w.WriteString(`{"secret":"test-123456"}` + "\n" + `{"agent":{"id":"1","action":"status"}}` + "\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := input.Read(ctx, false); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-queued:
		if n != 1 {
			t.Fatalf("收到通知時佇列中有 %d 項操作，應為 1", n)
		}
	case <-ctx.Done():
		t.Fatal("操作放入佇列後沒有通知")
	}
	w.Close()
	<-input.Done // 還原 os.Stdin 前，讀取的 goroutine 必須已經結束。
}
