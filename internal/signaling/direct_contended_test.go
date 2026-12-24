package signaling

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestDirectListenerReportsWaitingViewer(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("HOME", directory)
	t.Setenv("XDG_CONFIG_HOME", directory)
	t.Setenv("AppData", directory)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	secret := []byte("isolated-direct-contention-fixture")
	sessions := make(chan *Client, 2)
	release := make(chan struct{})
	go ListenDirect(ctx, address, secret, func(session context.Context, client *Client) {
		sessions <- client
		select {
		case <-release:
		case <-session.Done():
		}
	})
	dial := func() (*Client, error) {
		for {
			client, err := DialDirect(ctx, address, secret)
			if err == nil || ctx.Err() != nil {
				return client, err
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	first, err := dial()
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	host := <-sessions
	select {
	case <-host.Contended():
		t.Fatal("沒有等候者卻收到通知")
	case <-time.After(100 * time.Millisecond):
	}
	connected := make(chan error, 1)
	go func() {
		second, err := dial()
		if err == nil {
			second.Close()
		}
		connected <- err
	}()
	select {
	case <-host.Contended():
	case <-ctx.Done():
		t.Fatal("等候中的連線沒有通知")
	}
	// 讓出名額後，等候者在同一次撥號內接手。
	release <- struct{}{}
	if err := <-connected; err != nil {
		t.Fatal(err)
	}
	if first.Contended() != nil {
		t.Fatal("檢視端不應有等候通知")
	}
}
