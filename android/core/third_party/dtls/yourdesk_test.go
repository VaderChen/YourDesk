package dtls

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os"
	"runtime/metrics"
	"sync"
	"testing"
	"time"

	"github.com/pion/dtls/v3/pkg/crypto/selfsign"
	dtlsnet "github.com/pion/dtls/v3/pkg/net"
	"github.com/pion/transport/v4/dpipe"
)

// blockingConn 可讓寫入停住，直到設定期限或關閉，如同系統緩衝區已滿的 socket。
type blockingConn struct {
	net.Conn
	mu       sync.Mutex
	block    bool
	entered  chan struct{}
	limit    time.Time
	deadline chan struct{} // 期限改變時關閉並更換。
}

func newBlockingConn(c net.Conn) *blockingConn {
	return &blockingConn{Conn: c, entered: make(chan struct{}, 16), deadline: make(chan struct{})}
}

func (c *blockingConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.limit = t
	close(c.deadline)
	c.deadline = make(chan struct{})

	return nil
}

func (c *blockingConn) Write(b []byte) (int, error) {
	for first := true; ; first = false {
		c.mu.Lock()
		block, limit, changed := c.block, c.limit, c.deadline
		c.mu.Unlock()
		if !limit.IsZero() && !time.Now().Before(limit) {
			return 0, os.ErrDeadlineExceeded
		}
		if !block {
			return c.Conn.Write(b)
		}
		if first {
			c.entered <- struct{}{}
		}
		var expired <-chan time.Time
		if !limit.IsZero() {
			expired = time.After(time.Until(limit))
		}
		select {
		case <-changed:
		case <-expired:
		}
	}
}

func (c *blockingConn) setBlock(block bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.block = block
}

func (c *blockingConn) writeLimit() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.limit
}

func connected(t *testing.T) (client *Conn, server *Conn, wire *blockingConn) {
	t.Helper()
	certificate, err := selfsign.GenerateSelfSigned()
	if err != nil {
		t.Fatal(err)
	}
	a, b := dpipe.Pipe()
	wire = newBlockingConn(a)
	config := &Config{Certificates: []tls.Certificate{certificate}, InsecureSkipVerify: true} //nolint:gosec
	if client, err = Client(dtlsnet.PacketConnFromConn(wire), a.RemoteAddr(), config); err != nil {
		t.Fatal(err)
	}
	if server, err = Server(dtlsnet.PacketConnFromConn(b), b.RemoteAddr(), config); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- server.HandshakeContext(ctx) }()
	if err = errors.Join(client.HandshakeContext(ctx), <-done); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		wire.setBlock(false)
		_ = client.Close()
		_ = server.Close()
	})

	return client, server, wire
}

// 每個封包都建立 goroutine 會逐一喚醒別的執行緒，占傳輸 CPU 的兩成以上。
func TestPacketsStartNoGoroutines(t *testing.T) {
	client, server, _ := connected(t)
	created := func() uint64 {
		sample := []metrics.Sample{{Name: "/sched/goroutines-created:goroutines"}}
		metrics.Read(sample)
		if sample[0].Value.Kind() != metrics.KindUint64 {
			t.Skip("這個 Go 版本沒有統計建立過的 goroutine")
		}

		return sample[0].Value.Uint64()
	}
	in, out := make([]byte, 1000), make([]byte, 2000)
	before := created()
	const count = 500
	for range count {
		if _, err := client.Write(in); err != nil {
			t.Fatal(err)
		}
		if n, err := server.Read(out); err != nil || n != len(in) {
			t.Fatal(n, err)
		}
	}
	if started := created() - before; started > count/10 {
		t.Fatalf("收送 %d 個封包建立了 %d 個 goroutine", count, started)
	}
}

func blockedWrite(t *testing.T, client *Conn, wire *blockingConn) <-chan error {
	t.Helper()
	wire.setBlock(true)
	result := make(chan error, 1)
	go func() {
		_, err := client.Write([]byte("資料"))
		result <- err
	}()
	<-wire.entered

	return result
}

func wait(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("寫入沒有中斷")

		return nil
	}
}

// Close 需要送出結束通知；進行中的寫入若不中斷，會一直占住寫入的鎖。
func TestCloseInterruptsBlockedWrite(t *testing.T) {
	client, _, wire := connected(t)
	result := blockedWrite(t, client, wire)
	closed := make(chan error, 1)
	go func() { closed <- client.Close() }()
	if err := wait(t, result); !errors.Is(err, ErrConnClosed) {
		t.Fatal(err)
	}
	wire.setBlock(false)
	_ = wire.SetWriteDeadline(wire.writeLimit()) // 讓停住的結束通知重新檢查。
	if err := wait(t, closed); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write([]byte("資料")); !errors.Is(err, ErrConnClosed) {
		t.Fatal(err)
	}
}

// SCTP 中止連線時，會在寫入期間設定期限；結束後底層的期限必須還原，否則之後的封包全部失敗。
func TestDeadlineAppliesToBlockedWrite(t *testing.T) {
	client, server, wire := connected(t)
	result := blockedWrite(t, client, wire)
	if err := client.SetWriteDeadline(time.Now().Add(30 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if err := wait(t, result); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if limit := wire.writeLimit(); !limit.IsZero() {
		t.Fatal("沒有還原底層的期限", limit)
	}
	wire.setBlock(false)
	if err := client.SetWriteDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write([]byte("過期")); err == nil {
		t.Fatal("期限已過仍然送出")
	}
	if err := client.SetWriteDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write([]byte("之後")); err != nil {
		t.Fatal(err)
	}
	if limit := wire.writeLimit(); !limit.IsZero() {
		t.Fatal("沒有還原底層的期限", limit)
	}
	out := make([]byte, 100)
	if n, err := server.Read(out); err != nil || string(out[:n]) != "之後" {
		t.Fatal(string(out[:n]), err)
	}
}

// 讀取期間取消時須立即返回，並還原底層的期限。
func TestCanceledReadReturns(t *testing.T) {
	a, b := dpipe.Pipe()
	defer b.Close()
	conn := newDirectConn(dtlsnet.PacketConnFromConn(a))
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, _, err := conn.ReadFromContext(ctx, make([]byte, 100))
		result <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := wait(t, result); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := b.Write([]byte("後來")); err != nil {
		t.Fatal(err)
	}
	out := make([]byte, 100)
	if n, _, err := conn.ReadFromContext(context.Background(), out); err != nil || string(out[:n]) != "後來" {
		t.Fatal(string(out[:n]), err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.ReadFromContext(context.Background(), out); !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
}
