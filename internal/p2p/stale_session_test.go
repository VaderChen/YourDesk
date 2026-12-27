package p2p

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"yourdesk/internal/peertransport"
	"yourdesk/internal/signaling"
)

func TestStaleSessionYieldsOnlyWhenContendedAndDisconnected(t *testing.T) {
	var disconnected atomic.Bool
	done, contended, result := make(chan struct{}), make(chan struct{}), make(chan bool, 1)
	go func() { result <- waitStale(done, contended, disconnected.Load) }()
	waiting := func(reason string) {
		t.Helper()
		select {
		case <-result:
			t.Fatal(reason)
		case <-time.After(30 * time.Millisecond):
		}
	}
	for range 5 {
		contended <- struct{}{}
	}
	waiting("仍連著的工作階段被結束")
	disconnected.Store(true)
	waiting("沒有等候者就結束連線")
	contended <- struct{}{}
	if !<-result {
		t.Fatal("已中斷的工作階段沒有讓出名額")
	}

	disconnected.Store(false)
	go func() { result <- waitStale(done, contended, disconnected.Load) }()
	close(done)
	if <-result {
		t.Fatal("正常結束被當成失效")
	}
}

func TestConnectedPeerSurvivesContention(t *testing.T) {
	a, b := clipboardTestPeers(t, nil)
	clipboardEventually(t, func() bool { return a.SupportsCommand("ping") && b.SupportsCommand("ping") })
	contended := make(chan struct{})
	go a.yieldWhenStale(contended)
	for range 5 {
		contended <- struct{}{}
	}
	select {
	case <-a.Done():
		t.Fatal("正常連線被結束")
	case <-time.After(100 * time.Millisecond):
	}
}

// 經中央服務等候的檢視端不會被拒絕，須由其回覆得知；目前連線自己的回覆重複送達時不算。
func TestContendersThroughCentralService(t *testing.T) {
	relay := newOfferRelay(t)
	host, viewer := relay.dial(t, signaling.RoleHost), relay.dial(t, signaling.RoleViewer)
	send := func(sdp string) {
		t.Helper()
		if err := viewer.Send(t.Context(), signaling.KindAnswer, transportDescription{SessionDescription: webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: sdp}}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(50 * time.Millisecond) // 等兩端都加入。
	send("accepted")
	accepted, err := host.Watch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	p := &Peer{done: make(chan struct{})}
	defer p.markClosed()
	contended := p.watchContenders(host, accepted)
	send("accepted")
	select {
	case <-contended:
		t.Fatal("目前連線的回覆被當成新的等候者")
	case <-time.After(300 * time.Millisecond):
	}
	send("another viewer")
	for range 3 { // 等候期間須持續通知，才能在稍後判定中斷時讓出。
		select {
		case <-contended:
		case <-time.After(5 * time.Second):
			t.Fatal("沒有得知有人等候")
		}
	}
}

// 依據先前 offer 的回覆套用後無法連上，還會占住被控端 30 秒。
func TestHostIgnoresAnswerToAnotherOffer(t *testing.T) {
	relay := newOfferRelay(t)
	waiting := relay.host(t, t.Context())
	late := relay.dial(t, signaling.RoleViewer)
	time.Sleep(50 * time.Millisecond)
	if err := late.Send(t.Context(), signaling.KindAnswer, transportDescription{SessionDescription: webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: "v=0"}, OfferHash: offerHash("previous offer")}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	viewer, err := NewViewer(t.Context(), relay.dial(t, signaling.RoleViewer), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	select {
	case host := <-waiting:
		if host == nil {
			t.Fatal("被控端因先前的回覆而結束")
		}
		defer host.Close()
		for started := time.Now(); !viewer.Connected() || !host.Connected(); time.Sleep(5 * time.Millisecond) {
			if time.Since(started) > 20*time.Second {
				t.Fatal("沒有連上")
			}
		}
	case <-time.After(20 * time.Second):
		t.Fatal("被控端沒有接受正確的回覆")
	}
}

func TestAbandonedSession(t *testing.T) {
	for _, tc := range []struct {
		state   webrtc.ICEConnectionState
		reached bool
		age     time.Duration
		want    bool
	}{
		{webrtc.ICEConnectionStateDisconnected, true, 0, true},
		{webrtc.ICEConnectionStateConnected, true, time.Hour, false},
		{webrtc.ICEConnectionStateChecking, false, setupPatience - time.Millisecond, false}, // 剛開始連線。
		{webrtc.ICEConnectionStateChecking, false, setupPatience, true},                     // 檢視端已離開。
		{webrtc.ICEConnectionStateChecking, true, time.Hour, false},                         // 虛擬傳輸另有期限。
	} {
		if got := abandoned(tc.state, tc.reached, tc.age); got != tc.want {
			t.Errorf("%v 接通 %v 經過 %v：%v", tc.state, tc.reached, tc.age, got)
		}
	}
}

// 正有人使用時，經中央服務等候的檢視端須得知原因，不必等到逾時；使用中的工作階段不受影響。
func TestBusyHostInformsContender(t *testing.T) {
	relay := newOfferRelay(t)
	waiting := relay.host(t, t.Context())
	first, err := NewViewer(t.Context(), relay.dial(t, signaling.RoleViewer), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	host := <-waiting
	if host == nil {
		t.Fatal("被控端沒有收到回覆")
	}
	defer host.Close()
	for started := time.Now(); !first.Connected() || relay.registered(signaling.RoleViewer); time.Sleep(5 * time.Millisecond) {
		if time.Since(started) > 20*time.Second {
			t.Fatal("沒有連上")
		}
	}
	second, err := NewViewer(t.Context(), relay.dial(t, signaling.RoleViewer), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	started := time.Now()
	select {
	case <-second.Done():
	case <-time.After(busyAfter + 5*time.Second):
		t.Fatal("沒有告知忙碌中")
	}
	if elapsed := time.Since(started); elapsed < busyAfter-time.Second || second.DisconnectReason() != refusalMessages[RefusedBusy] {
		t.Fatalf("%v 後結束：%q", elapsed, second.DisconnectReason())
	}
	if !first.Connected() || !host.Connected() {
		t.Fatal("使用中的工作階段受到影響")
	}
}

// 被控端在接通之前拒絕時，檢視端立即得知原因；直連也相同。
func TestHostRefusesBeforeConnecting(t *testing.T) {
	refused := errors.New("沒有權限")
	admit := HostOptions{Admit: func(bool) (Refusal, error) { return RefusedPermission, refused }}
	check := func(t *testing.T, signal *signaling.Client, result <-chan error) {
		t.Helper()
		viewer, err := NewViewer(t.Context(), signal, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer viewer.Close()
		select {
		case <-viewer.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("被拒絕後仍在等待")
		}
		if got := viewer.DisconnectReason(); got != refusalMessages[RefusedPermission] {
			t.Fatalf("原因為 %q", got)
		}
		if err := <-result; !errors.Is(err, refused) {
			t.Fatal(err)
		}
	}
	t.Run("中央服務", func(t *testing.T) {
		result := make(chan error, 1)
		relay := newOfferRelay(t)
		signal := relay.dial(t, signaling.RoleHost)
		go func() {
			_, err := NewHostWithTransport(t.Context(), signal, peertransport.Native, nil, admit)
			result <- err
		}()
		check(t, relay.dial(t, signaling.RoleViewer), result)
	})
	t.Run("直連", func(t *testing.T) {
		result := make(chan error, 1)
		check(t, directViewer(t, func(ctx context.Context, signal *signaling.Client) {
			_, err := NewHostWithTransport(ctx, signal, peertransport.Native, nil, admit)
			result <- err
		}), result)
	})
}

// directViewer 在本機啟動以 handle 處理的 IP 直連，返回檢視端的連線。
func directViewer(t *testing.T, handle func(context.Context, *signaling.Client)) *signaling.Client {
	t.Helper()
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
	secret := []byte("isolated-direct-test-secret")
	listening, stop := context.WithCancel(context.Background())
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		_ = signaling.ListenDirect(listening, address, secret, handle)
	}()
	t.Cleanup(func() { stop(); <-returned })
	for started := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		signal, err := signaling.DialDirect(t.Context(), address, secret)
		if err == nil {
			t.Cleanup(func() { _ = signal.Close() })
			return signal
		}
		if time.Since(started) > 10*time.Second {
			t.Fatal(err)
		}
	}
}
