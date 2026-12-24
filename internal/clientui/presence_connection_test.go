package clientui

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type presenceFixture struct {
	*httptest.Server
	connections, requests atomic.Int32
	legacy                atomic.Bool
	deadBefore            atomic.Int32 // 編號不大於此值的連線不再回應，模擬休眠或換網路後的舊連線。
	site                  Site
}

func newPresenceFixture(t *testing.T) *presenceFixture {
	t.Helper()
	f := &presenceFixture{}
	type connectionKey struct{}
	f.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests.Add(1)
		if r.Context().Value(connectionKey{}).(int32) <= f.deadBefore.Load() {
			<-r.Context().Done()
			return
		}
		var in struct {
			Details bool `json:"details"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if f.legacy.Load() && in.Details {
			http.Error(w, "unknown field", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"room":true}` + "\n"))
	}))
	f.EnableHTTP2 = true
	f.Config.ConnContext = func(ctx context.Context, _ net.Conn) context.Context {
		return context.WithValue(ctx, connectionKey{}, f.connections.Add(1))
	}
	f.StartTLS()
	t.Cleanup(f.Close)
	cert := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YOURDESK_TLS_CA", cert)
	reset := func() {
		presenceClients.mu.Lock()
		defer presenceClients.mu.Unlock()
		for _, c := range presenceClients.servers {
			c.client.CloseIdleConnections()
		}
		clear(presenceClients.servers)
	}
	reset()
	t.Cleanup(reset)
	f.site = Site{ID: "site", Room: "room", Signal: "wss" + strings.TrimPrefix(f.URL, "https") + "/ws"}
	return f
}

func (f *presenceFixture) online(t *testing.T) {
	t.Helper()
	got := queryPresence(t.Context(), []Site{f.site})["site"]
	if got.Online == nil || !*got.Online {
		t.Fatalf("在線裝置顯示為無法確認（連線 %d、要求 %d）", f.connections.Load(), f.requests.Load())
	}
}

func TestPresenceReusesConnection(t *testing.T) {
	f := newPresenceFixture(t)
	for range 6 {
		f.online(t)
	}
	if n := f.connections.Load(); n != 1 {
		t.Fatalf("6 次查詢建立了 %d 條連線", n)
	}
	// 舊版伺服器拒絕新格式是正常回應，不得因此重新連線或重試。
	f.legacy.Store(true)
	before := f.requests.Load()
	f.online(t)
	if n := f.connections.Load(); n != 1 || f.requests.Load()-before != 2 {
		t.Fatalf("舊版伺服器：連線 %d、要求 %d", n, f.requests.Load()-before)
	}
}

func TestPresenceReplacesLostConnection(t *testing.T) {
	f := newPresenceFixture(t)
	f.online(t)
	// 伺服器重新啟動或主動關閉連線。
	f.CloseClientConnections()
	f.online(t)
	// 連線看似存在但不再回應：同一次查詢內就要換新連線，不能誤報無法確認。
	f.deadBefore.Store(f.connections.Load())
	f.online(t)
	// 長時間沒有查詢後不再信任舊連線，不必等待逾時。
	f.deadBefore.Store(f.connections.Load())
	presenceClients.mu.Lock()
	c := presenceClients.servers[f.site.Signal]
	c.used = c.used.Add(-presenceIdle)
	presenceClients.mu.Unlock()
	started := time.Now()
	f.online(t)
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("閒置後的查詢仍等待舊連線：%v", elapsed)
	}
}

// 其中一個伺服器沒有回應時，其他伺服器仍要重用連線，畫面也不應多等舊格式的第二次逾時。
func TestPresenceUnresponsiveServerIsIsolated(t *testing.T) {
	f := newPresenceFixture(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); _, _ = io.Copy(io.Discard, conn) }()
		}
	}()
	silent := Site{ID: "silent", Room: "room", Signal: "wss://" + l.Addr().String() + "/ws"}
	for range 2 {
		started := time.Now()
		got := queryPresence(t.Context(), []Site{f.site, silent})
		if got["site"].Online == nil || got["silent"].Online != nil {
			t.Fatalf("狀態不符：%+v", got)
		}
		if elapsed := time.Since(started); elapsed > 5*time.Second {
			t.Fatalf("沒有回應的伺服器讓查詢等了 %v", elapsed)
		}
	}
	if n := f.connections.Load(); n != 1 {
		t.Fatalf("正常的伺服器重新連線 %d 次", n)
	}
}
