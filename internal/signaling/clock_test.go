package signaling

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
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
	"yourdesk/internal/security"
)

// skewedServer 的時間與本機相差 skew，並以自己的時間檢查與簽署訊息，等同檢視端的時鐘不準。
func skewedServer(t *testing.T, transport, date string, skew time.Duration, secret []byte) (*Client, <-chan error) {
	t.Helper()
	results := make(chan error, 8)
	role, room := RoleViewer, "room"
	if transport == "direct" {
		room = "direct"
	}
	check := func(raw []byte) (e Envelope) {
		err := json.Unmarshal(raw, &e)
		if err == nil {
			err = e.verify(secret, time.Now().Add(skew))
		}
		results <- err
		return e
	}
	offer := func(binding string) []byte {
		e := Envelope{Room: room, Role: RoleHost, Kind: KindOffer, Timestamp: time.Now().Add(skew).Unix(), Binding: binding}
		content, _ := e.signingBytes()
		e.Signature = security.Sign(secret, content)
		raw, _ := json.Marshal(e)
		return raw
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch date {
		case "":
			w.Header().Set("Date", time.Now().Add(skew).UTC().Format(http.TimeFormat))
		case "missing":
			w.Header()["Date"] = nil
		default:
			w.Header().Set("Date", date)
		}
		if r.URL.Path == "/ws" || r.URL.Path == "/direct" {
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{"*"}})
			if err != nil {
				return
			}
			defer conn.CloseNow()
			_, join, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			e := check(join)
			_ = conn.Write(r.Context(), websocket.MessageText, offer(e.Binding))
			if _, answer, err := conn.Read(r.Context()); err == nil {
				check(answer)
			}
			return
		}
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.URL.Path == "/signal/session" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"token":"`+strings.Repeat("a", 64)+`"}`)
		case r.URL.Path == "/signal/messages" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"sequence": 1, "message": json.RawMessage(offer(""))})
		case r.URL.Path == "/signal/messages":
			check(body)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YOURDESK_TLS_CA", ca)
	address := strings.TrimPrefix(srv.URL, "https://")
	var client *Client
	var err error
	switch transport {
	case "wss":
		client, err = Dial(t.Context(), "wss://"+address+"/ws", room, role, secret)
	case "https":
		client, err = Dial(t.Context(), srv.URL, room, role, secret)
	case "direct":
		client, err = DialDirect(t.Context(), address, secret)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client, results
}

func TestConnectsWithWrongClock(t *testing.T) {
	secret := []byte("test-only")
	exchange := func(t *testing.T, transport, date string, skew time.Duration) error {
		client, results := skewedServer(t, transport, date, skew, secret)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if transport != "https" { // HTTPS 的 join 在取得伺服器時間前就要送出，且伺服器不檢查內容。
			if err := <-results; err != nil {
				return err
			}
		}
		if _, err := client.Receive(ctx); err != nil {
			return err
		}
		if err := client.Send(ctx, KindAnswer, map[string]string{"sdp": "answer"}); err != nil {
			return err
		}
		return <-results
	}
	for _, transport := range []string{"wss", "https", "direct"} {
		for _, skew := range []time.Duration{0, -8 * time.Hour, 16 * time.Hour, 6 * time.Minute, -25 * time.Second} {
			t.Run(transport+" "+skew.String(), func(t *testing.T) {
				if err := exchange(t, transport, "", skew); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
	// 沒有可用的時間時維持原本的檢查；差距過大時不修正。
	for _, date := range []string{"missing", "yesterday"} {
		if err := exchange(t, "wss", date, 0); err != nil {
			t.Fatalf("%s: %v", date, err)
		}
		if err := exchange(t, "wss", date, -8*time.Hour); !errors.Is(err, ErrMessageTime) {
			t.Fatalf("%s: %v", date, err)
		}
	}
	if err := exchange(t, "wss", "", 48*time.Hour); !errors.Is(err, ErrMessageTime) {
		t.Fatalf("a two-day difference was accepted: %v", err)
	}
}

// 修正後仍只接受伺服器時間前後五分鐘內的訊息。
func TestCorrectedClockStillExpiresMessages(t *testing.T) {
	secret := []byte("test-only")
	header := http.Header{"Date": []string{time.Now().Add(-8 * time.Hour).UTC().Format(http.TimeFormat)}}
	clock := measureClock(header)
	for _, tc := range []struct {
		age   time.Duration
		valid bool
	}{{0, true}, {4 * time.Minute, true}, {6 * time.Minute, false}, {-6 * time.Minute, false}, {-8 * time.Hour, false}} {
		e, err := newEnvelope("room", RoleHost, KindOffer, nil, secret, clock.now().Add(-tc.age))
		if err != nil {
			t.Fatal(err)
		}
		if err = e.verify(secret, clock.now()); (err == nil) != tc.valid || err != nil && !errors.Is(err, ErrMessageTime) {
			t.Errorf("message from %v ago: %v", tc.age, err)
		}
	}
}

// scriptedConn 依序提供訊息，之後等待到期限為止。
type scriptedConn struct {
	messages chan []byte
	sent     atomic.Int32
}

func (c *scriptedConn) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case m := <-c.messages:
		return websocket.MessageText, m, nil
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}
func (c *scriptedConn) Write(context.Context, websocket.MessageType, []byte) error {
	c.sent.Add(1)
	return nil
}
func (c *scriptedConn) Close(websocket.StatusCode, string) error { return nil }

func TestViewerExplainsHostClock(t *testing.T) {
	authlog.IsEnabled() // 紀錄工作者須在虛擬時間範圍外啟動。
	secret := []byte("test-only")
	// receive 每分鐘送入一份 offer，ages 為各自的簽署時間距離當時多久。
	receive := func(t *testing.T, ages ...time.Duration) (elapsed time.Duration, err error) {
		synctest.Test(t, func(t *testing.T) {
			conn := &scriptedConn{messages: make(chan []byte)}
			client := &Client{conn: conn, room: "room", role: RoleViewer, secret: secret}
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			go func() {
				for _, age := range ages {
					e, _ := newEnvelope("room", RoleHost, KindOffer, nil, secret, time.Now().Add(-age))
					raw, _ := json.Marshal(e)
					select {
					case conn.messages <- raw:
					case <-ctx.Done():
						return
					}
					select {
					case <-time.After(time.Minute):
					case <-ctx.Done():
						return
					}
				}
			}()
			start := time.Now()
			_, err = client.Receive(ctx)
			elapsed = time.Since(start)
		})
		return
	}
	// 持續更新卻總是過期：對方的時鐘慢了八小時。
	if elapsed, err := receive(t, 8*time.Hour, 8*time.Hour); !errors.Is(err, ErrMessageTime) || elapsed != time.Minute {
		t.Errorf("slow host clock: %v after %v", err, elapsed)
	}
	// 舊的一份之後沒有更新：到期限時說明原因，而不是只說逾時。
	if elapsed, err := receive(t, 10*time.Minute); !errors.Is(err, ErrMessageTime) || !errors.Is(err, context.DeadlineExceeded) || elapsed != 90*time.Second {
		t.Errorf("abandoned offer: %v after %v", err, elapsed)
	}
	// 休眠前的快取之後收到有效的一份，或重複收到同一份快取，都不可視為時鐘問題。
	if elapsed, err := receive(t, 10*time.Minute, 0); err != nil || elapsed != time.Minute {
		t.Errorf("refreshed offer: %v after %v", err, elapsed)
	}
	if elapsed, err := receive(t, 10*time.Minute, 11*time.Minute); !errors.Is(err, context.DeadlineExceeded) || elapsed != 90*time.Second {
		t.Errorf("repeated offer: %v after %v", err, elapsed)
	}
	if elapsed, err := receive(t); errors.Is(err, ErrMessageTime) || elapsed != 90*time.Second {
		t.Errorf("no offer: %v after %v", err, elapsed)
	}
}

// 待機期間校時後，先前的修正不再正確；須重新註冊。
func TestWaitingHostNoticesClockChange(t *testing.T) {
	authlog.IsEnabled()
	for _, shift := range []time.Duration{0, 30 * time.Second, 8 * time.Hour, -8 * time.Hour} {
		synctest.Test(t, func(t *testing.T) {
			conn := &scriptedConn{messages: make(chan []byte)}
			client := &Client{conn: conn, room: "room", role: RoleHost, secret: []byte("test-only"), clock: measureClock(nil)}
			client.clock.wall = client.clock.wall.Add(-shift)
			ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
			defer cancel()
			start := time.Now()
			_, err := client.OfferAndReceive(ctx, map[string]string{"sdp": "offer"})
			if shift.Abs() >= time.Hour {
				if !errors.Is(err, ErrClockChanged) || time.Since(start) != time.Minute || conn.sent.Load() != 1 {
					t.Errorf("%v: %v after %v, %d offers", shift, err, time.Since(start), conn.sent.Load())
				}
			} else if !errors.Is(err, context.DeadlineExceeded) || conn.sent.Load() < 59 {
				t.Errorf("%v: %v, %d offers", shift, err, conn.sent.Load())
			}
		})
	}
}

// 兩台電腦的時鐘差距相同，而被控端是以自己的時間簽署與檢查的舊版。
func TestConnectsToOldHostSharingWrongClock(t *testing.T) {
	secret := []byte("test-only")
	header := http.Header{"Date": {time.Now().Add(10 * time.Minute).UTC().Format(http.TimeFormat)}}
	message := func(at time.Time) []byte {
		e, err := newEnvelope("room", RoleHost, KindOffer, nil, secret, at)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(e)
		return raw
	}
	receive := func(role Role, binding string, password string, at time.Time) (*Client, error) {
		conn := &scriptedConn{messages: make(chan []byte, 1)}
		conn.messages <- message(at)
		c := &Client{conn: conn, room: "room", role: role, secret: []byte(password), clock: measureClock(header), binding: binding}
		_, err := c.receiveOne(t.Context())
		return c, err
	}
	if c, err := receive(RoleViewer, "", "test-only", time.Now()); err != nil || time.Until(c.clock.now()).Abs() > time.Second {
		t.Error("以本機時間簽署的訊息應有效，之後也以本機時間簽署", err)
	}
	if c, err := receive(RoleViewer, "", "test-only", time.Now().Add(10*time.Minute)); err != nil || time.Until(c.clock.now()) < 9*time.Minute {
		t.Error("以伺服器時間簽署的訊息應有效，並維持修正", err)
	}
	if _, err := receive(RoleViewer, "", "wrong", time.Now()); !errors.Is(err, ErrAuthentication) {
		t.Error("密碼錯誤被回報為時間問題", err)
	}
	for _, at := range []time.Duration{-6 * time.Minute, 17 * time.Minute} {
		if _, err := receive(RoleViewer, "", "test-only", time.Now().Add(at)); !errors.Is(err, ErrMessageTime) {
			t.Error("兩種時間都不符合的訊息應過期", at, err)
		}
	}
}

func TestDirectCertificateAllowsWrongClock(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		created time.Duration // 建立憑證時，被控端的時鐘與連線端的差距。
		valid   bool
	}{{0, true}, {8 * time.Hour, true}, {-8 * time.Hour, true}, {48 * time.Hour, false}, {-6 * 365 * 24 * time.Hour, false}} {
		cert := &x509.Certificate{NotBefore: now.Add(tc.created - 5*time.Minute), NotAfter: now.Add(tc.created).AddDate(5, 0, 0)}
		if certificateCurrent(cert, now) != tc.valid {
			t.Error("憑證期限判斷錯誤", tc.created)
		}
	}
}

// 服務保存的過期 offer 可能剛好符合不準的本機時間；之後仍須能以修正的時間連線。
func TestStaleOfferKeepsClockCorrection(t *testing.T) {
	secret, server := []byte("test-only"), time.Now().Add(10*time.Minute)
	conn := &scriptedConn{messages: make(chan []byte, 2)}
	c := &Client{conn: conn, room: "room", role: RoleViewer, secret: secret, clock: measureClock(http.Header{"Date": {server.UTC().Format(http.TimeFormat)}})}
	for _, tc := range []struct {
		signed time.Time // 被控端簽署的時間。
		reply  time.Time // 回覆須符合的時間。
	}{{server.Add(-9 * time.Minute), time.Now()}, {server, server}} {
		e, err := newEnvelope("room", RoleHost, KindOffer, nil, secret, tc.signed)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(e)
		conn.messages <- raw
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		_, err = c.Watch(ctx)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		answer, err := newEnvelope("room", RoleViewer, KindAnswer, nil, secret, c.clock.now())
		if err != nil {
			t.Fatal(err)
		}
		if err = answer.verify(secret, tc.reply); err != nil {
			t.Fatal(err)
		}
	}
}
