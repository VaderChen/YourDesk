package signaling

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// 啟動時連接埠暫時被占用，釋放後須自動恢復直連入口，且只回報一次。
func TestDirectListenerRecoversWhenPortIsFreed(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("HOME", directory)
	t.Setenv("XDG_CONFIG_HOME", directory)
	t.Setenv("AppData", directory)
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	address := occupied.Addr().String()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	serving, stop := context.WithCancel(ctx)
	defer stop()
	secret := []byte("isolated-direct-listen-retry-key")
	var attempts, reports atomic.Int32
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		serveDirect(serving, 20*time.Millisecond, func(error) { reports.Add(1) }, func(listening func()) error {
			attempts.Add(1)
			return listenDirect(serving, address, secret, newDirectAttemptLimiter(), func(session context.Context, _ *Client) { <-session.Done() }, listening)
		})
	}()
	for attempts.Load() < 4 {
		if ctx.Err() != nil {
			t.Fatal("連接埠被占用後沒有繼續嘗試")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if n := reports.Load(); n != 1 {
		t.Fatalf("同一次失敗回報了 %d 次", n)
	}
	occupied.Close()
	for {
		client, err := DialDirect(ctx, address, secret)
		if err == nil {
			defer client.Close()
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("連接埠釋放後仍無法直連：%v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	stop()
	select {
	case <-returned:
	case <-ctx.Done():
		t.Fatal("結束後沒有返回")
	}
}
