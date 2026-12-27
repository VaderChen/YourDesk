package signaling

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"yourdesk/internal/authlog"
)

type fakePinger func(context.Context) error

func (f fakePinger) Ping(ctx context.Context) error { return f(ctx) }
func (f fakePinger) CloseNow() error                { return nil }

func TestProbeSignal(t *testing.T) {
	authlog.IsEnabled() // 紀錄工作者須在虛擬時間範圍外啟動。
	hang := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	t.Run("half-open", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			err := probeSignal(context.Background(), fakePinger(func(ctx context.Context) error {
				if time.Since(start) == 0 {
					return nil
				}
				return hang(ctx)
			}), defaultProbe)
			if !errors.Is(err, ErrUnresponsive) || time.Since(start) > 50*time.Second {
				t.Fatalf("elapsed=%v err=%v", time.Since(start), err)
			}
		})
	})
	t.Run("server-without-pong", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
			defer cancel()
			if err := probeSignal(ctx, fakePinger(hang), defaultProbe); errors.Is(err, ErrUnresponsive) {
				t.Fatal("從未回應 Pong 的舊 Server 被誤判失效")
			}
			time.Sleep(defaultProbe.Timeout) // 停止待機後，最後一次確認自行逾時。
		})
	})
	t.Run("single-miss", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
			defer cancel()
			calls := 0
			if err := probeSignal(ctx, fakePinger(func(ctx context.Context) error {
				if calls++; calls%2 == 0 {
					return hang(ctx)
				}
				return nil
			}), defaultProbe); errors.Is(err, ErrUnresponsive) {
				t.Fatal("單次遺失被誤判失效")
			}
			time.Sleep(defaultProbe.Timeout)
		})
	})
}

// 停止轉送但不關閉 TCP，等同切換網路或休眠後留下的半開連線。
func stallingProxy(t *testing.T, target string, stalled *atomic.Bool) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	forward := func(dst, src net.Conn) {
		buffer := make([]byte, 4096)
		for {
			n, err := src.Read(buffer)
			if err != nil {
				dst.Close()
				return
			}
			if !stalled.Load() {
				dst.Write(buffer[:n])
			}
		}
	}
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", target)
			if err != nil {
				client.Close()
				return
			}
			go forward(server, client)
			go forward(client, server)
		}
	}()
	return listener.Addr().String()
}

func TestWaitingHostDetectsHalfOpenSignal(t *testing.T) {
	secret := []byte("test-only")
	for _, tc := range []struct {
		name        string
		v2, stalled bool
	}{{"v1-healthy", false, false}, {"v1-stalled", false, true}, {"v2-healthy", true, false}, {"v2-stalled", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			var stalled atomic.Bool
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.v2 {
					w.Header().Set(heartbeatProtocolHeader, heartbeatV2)
					w.Header().Set("YourDesk-Heartbeat-Interval", "60")
					w.Header().Set("YourDesk-Heartbeat-Timeout", "10")
				}
				c, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{"yourdesk.local"}})
				if err != nil {
					return
				}
				defer c.CloseNow()
				// 健康往返數次後，依情境中斷轉送或送出 answer。
				time.AfterFunc(700*time.Millisecond, func() {
					stalled.Store(tc.stalled)
					answer, _ := NewEnvelope("room", RoleViewer, KindAnswer, map[string]string{"sdp": "answer"}, secret)
					raw, _ := json.Marshal(answer)
					c.Write(context.Background(), websocket.MessageText, raw)
				})
				for {
					if _, _, err := c.Read(context.Background()); err != nil {
						return
					}
				}
			}))
			defer srv.Close()
			ca := filepath.Join(t.TempDir(), "ca.pem")
			if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("YOURDESK_TLS_CA", ca)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			address := stallingProxy(t, strings.TrimPrefix(srv.URL, "https://"), &stalled)
			c, err := Dial(ctx, "wss://"+address+"/ws", "room", RoleHost, secret)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if c.probe != defaultProbe {
				t.Fatal("正式連線未啟用待機確認")
			}
			c.probe = probeSettings{100 * time.Millisecond, 200 * time.Millisecond, 2}
			e, err := c.OfferAndReceive(ctx, map[string]string{"sdp": "offer"})
			if tc.stalled {
				if !errors.Is(err, ErrUnresponsive) {
					t.Fatalf("半開連線未被察覺：%v", err)
				}
				closing := time.Now()
				c.Close()
				if elapsed := time.Since(closing); elapsed > time.Second {
					t.Fatalf("關閉失效連線拖延重新註冊：%v", elapsed)
				}
			}
			if !tc.stalled && (err != nil || e.Kind != KindAnswer) {
				t.Fatalf("正常待機被中斷：%v %v", e.Kind, err)
			}
		})
	}
}

// 回覆可能在待機開始時就已送達，此時第一次確認還在寫入。被控端之後仍需要這條連線。
func TestSignalSurvivesImmediateAnswer(t *testing.T) {
	secret := []byte("test-only")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(heartbeatProtocolHeader, heartbeatV2)
		w.Header().Set("YourDesk-Heartbeat-Interval", "60")
		w.Header().Set("YourDesk-Heartbeat-Timeout", "10")
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{"yourdesk.local"}})
		if err != nil {
			return
		}
		defer c.CloseNow()
		for range 12 {
			answer, _ := NewEnvelope("room", RoleViewer, KindAnswer, map[string]string{"sdp": "answer"}, secret)
			raw, _ := json.Marshal(answer)
			_ = c.Write(context.Background(), websocket.MessageText, raw)
		}
		for {
			if _, _, err := c.Read(context.Background()); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YOURDESK_TLS_CA", ca)
	c, err := Dial(t.Context(), "wss"+strings.TrimPrefix(srv.URL, "https"), "room", RoleHost, secret)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	time.Sleep(50 * time.Millisecond) // 讓回覆先排入佇列。
	for i := range 12 {
		if _, err := c.OfferAndReceive(t.Context(), map[string]string{"sdp": "offer"}); err != nil {
			t.Fatalf("第 %d 次：%v", i+1, err)
		}
	}
}
