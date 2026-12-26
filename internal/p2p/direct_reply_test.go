package p2p

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"yourdesk/internal/peertransport"
	"yourdesk/internal/signaling"
)

// IP 直連的對端在交換途中不再回覆時，兩端都須在期限內放棄；被控端隨即可接受下一個連線。
func TestDirectExchangeDoesNotWaitForSilentPeer(t *testing.T) {
	previous := directReplyLimit
	directReplyLimit = 400 * time.Millisecond
	t.Cleanup(func() { directReplyLimit = previous })
	reserved, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	_ = reserved.Close()
	directory := t.TempDir()
	t.Setenv("HOME", directory)
	t.Setenv("XDG_CONFIG_HOME", directory)
	t.Setenv("AppData", directory)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	secret := []byte("isolated-direct-reply-test-secret")
	type outcome struct {
		err  error
		took time.Duration
	}
	hosts := make(chan outcome, 1)
	silent := make(chan struct{}, 1)
	listening, stop := context.WithCancel(ctx)
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		_ = signaling.ListenDirect(listening, address, secret, func(session context.Context, signal *signaling.Client) {
			select {
			case <-silent: // 被控端接受連線後不送出任何資料。
				<-session.Done()
				return
			default:
			}
			started := time.Now()
			host, err := NewHostWithTransport(session, signal, peertransport.Native, func(Control) {})
			if err == nil {
				_ = host.Close()
			}
			hosts <- outcome{err, time.Since(started)}
		})
	}()
	defer func() { stop(); <-returned }()
	dial := func() *signaling.Client {
		t.Helper()
		for {
			signal, err := signaling.DialDirect(ctx, address, secret)
			if err == nil {
				return signal
			}
			if ctx.Err() != nil {
				t.Fatal(err)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	first := dial() // 連線端收到描述後不回覆，也不關閉。
	defer first.Close()
	if result := <-hosts; !errors.Is(result.err, context.DeadlineExceeded) || result.took > 5*time.Second {
		t.Fatalf("被控端等待 %v 後返回 %v", result.took, result.err)
	}
	silent <- struct{}{}
	second := dial() // 前一個連線端仍未關閉，被控端須已可接受新的連線。
	defer second.Close()
	started := time.Now()
	if _, err := NewViewerWithTransport(ctx, second, peertransport.Native, func(Frame) {}); !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 5*time.Second {
		t.Fatalf("連線端等待 %v 後返回 %v", time.Since(started), err)
	}
}
