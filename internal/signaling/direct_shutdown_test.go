package signaling

import (
	"context"
	"net"
	"testing"
	"time"
)

// 被控端在 ListenDirect 返回後結束程序；工作階段尚未收尾就返回，對方會收不到斷線通知。
func TestDirectListenerWaitsForActiveSession(t *testing.T) {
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
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	listening, stop := context.WithCancel(ctx)
	defer stop()
	secret := []byte("isolated-direct-shutdown-fixture")
	started, cleaning, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	returned := make(chan error, 1)
	go func() {
		returned <- ListenDirect(listening, address, secret, func(session context.Context, _ *Client) {
			close(started)
			<-session.Done()
			close(cleaning)
			<-release
		})
	}()
	for {
		client, err := DialDirect(ctx, address, secret)
		if err == nil {
			defer client.Close()
			break
		}
		if ctx.Err() != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	<-started
	stop()
	<-cleaning
	select {
	case <-returned:
		t.Fatal("工作階段收尾前就返回")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-returned:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("收尾後沒有返回")
	}
}
