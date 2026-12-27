package p2p

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/webrtc/v4"

	"yourdeskandroid/core/internal/signaling"
)

// offerRelay 模擬中央服務：保存最後一份 offer，檢視端加入時立即送出，並轉送雙方之後的訊息。
type offerRelay struct {
	mu    sync.Mutex
	offer []byte
	peers map[signaling.Role]*websocket.Conn
	url   string
}

func (r *offerRelay) dial(t *testing.T, role signaling.Role) *signaling.Client {
	t.Helper()
	c, err := signaling.Dial(t.Context(), r.url, "newer-offer", role, []byte("newer-offer-test-secret"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func newOfferRelay(t *testing.T) *offerRelay {
	t.Helper()
	servers := iceServers
	iceServers = nil
	t.Cleanup(func() { iceServers = servers })
	r := &offerRelay{peers: map[signaling.Role]*websocket.Conn{}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("YourDesk-Heartbeat-Protocol", "heartbeat-v2")
		w.Header().Set("YourDesk-Heartbeat-Interval", "60")
		w.Header().Set("YourDesk-Heartbeat-Timeout", "10")
		conn, err := websocket.Accept(w, req, &websocket.AcceptOptions{OriginPatterns: []string{"yourdesk.local"}})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := context.Background()
		for {
			_, raw, err := conn.Read(ctx)
			var e signaling.Envelope
			if err != nil || json.Unmarshal(raw, &e) != nil {
				r.mu.Lock()
				defer r.mu.Unlock()
				for role, peer := range r.peers {
					if peer == conn {
						delete(r.peers, role)
					}
				}
				return
			}
			other := signaling.RoleViewer
			if e.Role == signaling.RoleViewer {
				other = signaling.RoleHost
			}
			r.mu.Lock()
			switch {
			case e.Kind == signaling.KindJoin:
				r.peers[e.Role] = conn
				if e.Role == signaling.RoleViewer && r.offer != nil {
					_ = conn.Write(ctx, websocket.MessageText, r.offer)
				}
			default:
				if e.Kind == signaling.KindOffer {
					r.offer = raw
				}
				if peer := r.peers[other]; peer != nil {
					_ = peer.Write(ctx, websocket.MessageText, raw)
				}
			}
			r.mu.Unlock()
		}
	}))
	t.Cleanup(server.Close)
	trustServer(t, server)
	r.url = "wss" + strings.TrimPrefix(server.URL, "https")
	return r
}

func trustServer(t *testing.T, server *httptest.Server) {
	t.Helper()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YOURDESK_TLS_CA", ca)
}

func (r *offerRelay) registered(role signaling.Role) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.peers[role] != nil
}

// host 在背景等待檢視端；結果為 nil 表示已取消。
func (r *offerRelay) host(t *testing.T, ctx context.Context) <-chan *Peer {
	t.Helper()
	signal, result := r.dial(t, signaling.RoleHost), make(chan *Peer, 1)
	r.mu.Lock()
	previous := r.offer
	r.mu.Unlock()
	go func() {
		p, _ := NewHost(ctx, signal, nil)
		result <- p
	}()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		r.mu.Lock()
		offered := string(r.offer) != string(previous)
		r.mu.Unlock()
		if offered {
			return result
		}
		if time.Now().After(deadline) {
			t.Fatal("被控端沒有註冊")
		}
	}
}

// 服務仍保存被控端重新註冊前的 offer 時，檢視端須改用新的，不必等到連線失敗。
func TestViewerFollowsReregisteredHost(t *testing.T) {
	relay := newOfferRelay(t)
	ctx, cancel := context.WithCancel(t.Context())
	gone := relay.host(t, ctx)
	cancel()
	if p := <-gone; p != nil {
		t.Fatal("被控端不應連上")
	}
	viewer, err := NewViewer(t.Context(), relay.dial(t, signaling.RoleViewer), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	stale := viewer.rtc()
	started := time.Now()
	var host *Peer
	select {
	case host = <-relay.host(t, t.Context()):
	case <-time.After(20 * time.Second):
	}
	if host == nil {
		t.Fatal("重新註冊的被控端沒有收到回覆")
	}
	defer host.Close()
	for !viewer.Connected() || !host.Connected() {
		select {
		case <-viewer.Done():
			t.Fatal("檢視端結束了連線：", viewer.DisconnectReason())
		case <-time.After(5 * time.Millisecond):
		}
		if time.Since(started) > 20*time.Second {
			t.Fatal("沒有改用新的 offer")
		}
	}
	if viewer.rtc() == stale || stale.ConnectionState() != webrtc.PeerConnectionStateClosed {
		t.Fatal("沒有關閉原本的連線")
	}
	if viewer.awaitingOffer() {
		t.Fatal("接通後仍在等候新的 offer")
	}
	// 檢視端的登記留著會擋住自己之後的重新連線；被控端仍須留著，才能得知有人等候。
	for released := time.Now(); relay.registered(signaling.RoleViewer); time.Sleep(5 * time.Millisecond) {
		if time.Since(released) > 5*time.Second {
			t.Fatal("接通後沒有釋放中央服務的登記")
		}
	}
	if !relay.registered(signaling.RoleHost) {
		t.Fatal("被控端的登記不應釋放")
	}
}

// 改用新的 offer 或在接通前放棄，都不可留下背景工作；被控端會連續執行數天。
func TestReplacedOffersLeaveNothing(t *testing.T) {
	session := func(t *testing.T, abandon bool) {
		relay := newOfferRelay(t)
		ctx, cancel := context.WithCancel(t.Context())
		gone := relay.host(t, ctx)
		cancel()
		<-gone
		viewer, err := NewViewer(t.Context(), relay.dial(t, signaling.RoleViewer), nil)
		if err != nil {
			t.Fatal(err)
		}
		if abandon {
			_ = viewer.Close()
			return
		}
		defer viewer.Close()
		select {
		case host := <-relay.host(t, t.Context()):
			if host == nil {
				t.Fatal("被控端沒有收到回覆")
			}
			defer host.Close()
		case <-time.After(20 * time.Second):
			t.Fatal("被控端沒有收到回覆")
		}
		for started := time.Now(); !viewer.Connected(); time.Sleep(5 * time.Millisecond) {
			if time.Since(started) > 20*time.Second {
				t.Fatal("沒有連上")
			}
		}
	}
	t.Run("準備", func(t *testing.T) { session(t, false) }) // 只啟動一次的背景工作不計。
	before := runtime.NumGoroutine()
	for i := range 8 {
		t.Run("連線", func(t *testing.T) { session(t, i%2 == 1) })
	}
	for started := time.Now(); runtime.NumGoroutine() > before+4; time.Sleep(50 * time.Millisecond) {
		if time.Since(started) > 15*time.Second {
			stacks := make([]byte, 1<<20)
			t.Fatalf("goroutine 由 %d 增為 %d\n%s", before, runtime.NumGoroutine(), stacks[:runtime.Stack(stacks, true)])
		}
	}
}

func TestReplaceOnlyBeforePathIsReached(t *testing.T) {
	create := func() *webrtc.PeerConnection {
		pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pc.Close() })
		return pc
	}
	first, second, third := create(), create(), create()
	p := &Peer{pc: first, done: make(chan struct{})}
	p.bindConnectionStates(first)
	if !p.replace(second) || p.rtc() != second {
		t.Fatal("接通前無法更換")
	}
	time.Sleep(50 * time.Millisecond)
	select {
	case <-p.Done():
		t.Fatal("關閉被取代的連線時結束了工作階段")
	default:
	}
	if p.reach(first) || !p.reach(second) {
		t.Fatal("只有目前的連線可以視為接通")
	}
	if p.replace(third) || p.rtc() != second {
		t.Fatal("接通後仍可更換")
	}

	closed := &Peer{pc: create(), done: make(chan struct{})}
	_ = closed.Close()
	if closed.replace(third) {
		t.Fatal("結束後仍可更換")
	}
}

// 只有仍可能收到新的 offer 時才延後結束。
func TestUnreachablePeerWaitsOnlyForNewOffer(t *testing.T) {
	for _, waiting := range []bool{false, true} {
		pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		defer pc.Close()
		p := &Peer{pc: pc, done: make(chan struct{})}
		p.negotiation.waiting = waiting
		p.unreachable(pc)
		select {
		case <-p.Done():
			if waiting || p.DisconnectReason() != iceFailureMessage {
				t.Fatal("沒有等候新的 offer", p.DisconnectReason())
			}
		default:
			if !waiting {
				t.Fatal("沒有立即結束")
			}
		}
	}
}

// httpsRelay 模擬中央服務的 HTTPS 備援；檢視端的回覆轉送後，delay 才回應傳送完成。
func httpsRelay(t *testing.T, delay time.Duration) *offerRelay {
	t.Helper()
	servers := iceServers
	iceServers = nil
	t.Cleanup(func() { iceServers = servers })
	type session struct {
		role   signaling.Role
		queue  chan []byte
		latest []byte
		sent   int
	}
	r, sessions := &offerRelay{}, map[string]*session{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		var e signaling.Envelope
		_ = json.Unmarshal(body, &e)
		r.mu.Lock()
		s := sessions[strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")]
		if req.URL.Path == "/signal/session" && req.Method == http.MethodPost {
			s = &session{role: e.Role, queue: make(chan []byte, 32)}
			if e.Role == signaling.RoleViewer && r.offer != nil {
				s.queue <- r.offer
			}
			token := fmt.Sprintf("%064x", len(sessions)+1)
			sessions[token] = s
			r.mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"token":"`+token+`"}`)
			return
		}
		if req.URL.Path == "/signal/messages" && req.Method == http.MethodPost {
			if e.Kind == signaling.KindOffer {
				r.offer = body
			}
			for _, other := range sessions {
				if other.role != e.Role {
					other.queue <- body
				}
			}
		}
		r.mu.Unlock()
		if req.URL.Path == "/signal/messages" && req.Method == http.MethodGet {
			if req.URL.Query().Get("ack") == fmt.Sprint(s.sent) {
				select {
				case s.latest = <-s.queue:
					s.sent++
				case <-req.Context().Done():
					return
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"sequence": s.sent, "message": json.RawMessage(s.latest)})
			return
		}
		if e.Kind == signaling.KindAnswer {
			time.Sleep(delay)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	trustServer(t, server)
	r.url = server.URL
	return r
}

// 以 HTTPS 備援連線時，回覆轉送後就可能接通，早於傳送完成的回應；不可因此結束剛接通的工作階段。
func TestConnectedBeforeAnswerIsAcknowledged(t *testing.T) {
	relay := httpsRelay(t, 300*time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	gone := relay.host(t, ctx)
	cancel()
	<-gone
	viewer, err := NewViewer(t.Context(), relay.dial(t, signaling.RoleViewer), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	host := <-relay.host(t, t.Context())
	if host == nil {
		t.Fatal("被控端沒有收到回覆")
	}
	defer host.Close()
	for started := time.Now(); time.Since(started) < time.Second || !viewer.Connected(); time.Sleep(5 * time.Millisecond) {
		select {
		case <-viewer.Done():
			t.Fatal("接通後結束了工作階段：", viewer.DisconnectReason())
		default:
		}
		if time.Since(started) > 20*time.Second {
			t.Fatal("沒有連上")
		}
	}
}

// 被控端每次接受後立即結束、再重新註冊時，檢視端不可無止盡地跟隨新的 offer。
func TestViewerStopsFollowingRestlessHost(t *testing.T) {
	relay := newOfferRelay(t)
	host := relay.dial(t, signaling.RoleHost)
	register := func() { // 只送出 offer，不套用回覆，因此不會接通。
		pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pc.Close() })
		if _, err = pc.CreateDataChannel(ScreenChannel, nil); err != nil {
			t.Fatal(err)
		}
		offer, err := pc.CreateOffer(nil)
		if err == nil {
			gathered := webrtc.GatheringCompletePromise(pc)
			if err = pc.SetLocalDescription(offer); err == nil {
				<-gathered
				err = host.Send(t.Context(), signaling.KindOffer, transportDescription{SessionDescription: *pc.LocalDescription()})
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	answered := func(limit time.Duration) bool {
		ctx, cancel := context.WithTimeout(t.Context(), limit)
		defer cancel()
		e, err := host.Watch(ctx)
		return err == nil && e.Kind == signaling.KindAnswer
	}
	register()
	viewer, err := NewViewer(t.Context(), relay.dial(t, signaling.RoleViewer), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	for i := range offerLimit + 1 {
		if !answered(20 * time.Second) {
			t.Fatalf("第 %d 次沒有收到回覆", i+1)
		}
		register()
	}
	if answered(time.Second) {
		t.Fatal("超過次數後仍改用新的 offer")
	}
}

// 被控端說明無法連線的原因時立即結束；不認得的原因不處理。
func TestRefusalEndsWaiting(t *testing.T) {
	relay := newOfferRelay(t)
	ctx, cancel := context.WithCancel(t.Context())
	gone := relay.host(t, ctx)
	cancel()
	<-gone
	host := relay.dial(t, signaling.RoleHost)
	viewer, err := NewViewer(t.Context(), relay.dial(t, signaling.RoleViewer), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	refuse := func(reason Refusal) {
		if err := host.Send(t.Context(), signaling.KindError, refusalNotice{reason}); err != nil {
			t.Fatal(err)
		}
	}
	refuse("unknown")
	select {
	case <-viewer.Done():
		t.Fatal("不認得的原因結束了連線")
	case <-time.After(200 * time.Millisecond):
	}
	refuse(RefusedBusy)
	select {
	case <-viewer.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("被拒絕後仍在等待")
	}
	if got := viewer.DisconnectReason(); got != refusalMessages[RefusedBusy] {
		t.Fatalf("原因為 %q", got)
	}
}

// 建立連線所用的期限先結束、之後才接通時，仍須釋放中央服務的登記。
func TestRegistrationReleasedAfterHandshakeEnds(t *testing.T) {
	relay := newOfferRelay(t)
	waiting := relay.host(t, t.Context())
	ctx, cancel := context.WithCancel(t.Context())
	viewer, err := NewViewer(ctx, relay.dial(t, signaling.RoleViewer), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	cancel()
	host := <-waiting
	if host == nil {
		t.Fatal("被控端沒有收到回覆")
	}
	defer host.Close()
	for started := time.Now(); !viewer.Connected() || relay.registered(signaling.RoleViewer); time.Sleep(5 * time.Millisecond) {
		if time.Since(started) > 10*time.Second {
			t.Fatal("沒有連上或沒有釋放登記", viewer.Connected())
		}
	}
}

// 期限到時若正在換用新的連線，須等到有結果；換用失敗才結束。
func TestGraceWaitsForSwitch(t *testing.T) {
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	p := &Peer{pc: pc, done: make(chan struct{})}
	p.negotiation.switching = true
	p.giveUp(pc)
	select {
	case <-p.Done():
		t.Fatal("換用期間結束了工作階段")
	case <-time.After(400 * time.Millisecond):
	}
	p.negotiation.mu.Lock()
	p.negotiation.switching = false
	p.negotiation.mu.Unlock()
	select {
	case <-p.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("換用失敗後沒有結束")
	}
}

// 關閉原本的連線會等候 DNS 查詢，不可拖延改用新的連線。
func TestReplaceDoesNotWaitForDNS(t *testing.T) {
	resolver, answered := net.DefaultResolver, make(chan struct{})
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		<-answered
		return nil, io.EOF
	}}
	old, err := webrtc.NewPeerConnection(webrtc.Configuration{ICEServers: []webrtc.ICEServer{{URLs: []string{"stun:stun.invalid:3478"}}}})
	if err != nil {
		t.Fatal(err)
	}
	next, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		close(answered)
		_ = old.GracefulClose()
		_ = next.Close()
		net.DefaultResolver = resolver
	}()
	if _, err = old.CreateDataChannel("test", nil); err != nil {
		t.Fatal(err)
	}
	offer, err := old.CreateOffer(nil)
	if err == nil {
		err = old.SetLocalDescription(offer)
	}
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // 等查詢開始。
	p, replaced := &Peer{pc: old, done: make(chan struct{})}, make(chan bool, 1)
	go func() { replaced <- p.replace(next) }()
	select {
	case ok := <-replaced:
		if !ok {
			t.Fatal("沒有改用新的連線")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("改用新的連線時等候了 DNS 查詢")
	}
}
