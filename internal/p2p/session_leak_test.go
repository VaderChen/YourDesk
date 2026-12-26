package p2p

import (
	"context"
	"fmt"
	"net"
	"runtime"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"yourdesk/internal/peertransport"
	"yourdesk/internal/signaling"
)

// 被控端長期執行；不論由哪一端、在畫面、聲音與剪貼簿仍傳送時結束，都不得留下背景工作或 socket。
func TestEndedSessionsLeaveNothing(t *testing.T) {
	reserved, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	_ = reserved.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	secret := []byte("isolated-session-leak-test-secret")
	hosts := make(chan *Peer)
	go signaling.ListenDirect(ctx, address, secret, func(session context.Context, s *signaling.Client) {
		host, err := NewHostWithTransport(session, s, peertransport.Native, func(Control) {})
		if err != nil {
			return
		}
		select {
		case hosts <- host:
		case <-ctx.Done():
		}
		select {
		case <-host.Done():
		case <-ctx.Done():
		}
		_ = host.Close()
	})
	session := func(round int) {
		var signal *signaling.Client
		for {
			if signal, err = signaling.DialDirect(ctx, address, secret); err == nil {
				break
			}
			if ctx.Err() != nil {
				t.Fatal(err)
			}
			time.Sleep(5 * time.Millisecond)
		}
		defer signal.Close()
		type result struct {
			peer *Peer
			err  error
		}
		connected := make(chan result, 1)
		frames := make(chan struct{}, 1)
		go func() {
			viewer, err := NewViewerWithTransport(ctx, signal, peertransport.Native, func(Frame) {
				select {
				case frames <- struct{}{}:
				default:
				}
			})
			connected <- result{viewer, err}
		}()
		host := <-hosts
		viewer := <-connected
		if viewer.err != nil {
			t.Fatal(viewer.err)
		}
		waitUntil := func(ready func() bool) {
			for !ready() {
				if ctx.Err() != nil || host.DisconnectReason() != "" || viewer.peer.DisconnectReason() != "" {
					t.Fatalf("第 %d 次連線沒有就緒\n被控端 %s\n連線端 %s", round, peerState(host), peerState(viewer.peer))
				}
				time.Sleep(time.Millisecond)
			}
		}
		waitUntil(func() bool { return host.ClipboardReady() && viewer.peer.ClipboardReady() })
		busy := make(chan struct{})
		go func() { // 連線結束時仍在傳送。
			defer close(busy)
			for i := uint64(1); host.SendFrameChecked(Frame{Sequence: i, Width: 64, Height: 64, JPEG: make([]byte, 40_000)}) == nil; i++ {
				_ = host.SendAudio(make([]byte, 200))
				_ = viewer.peer.SendControl(Control{Type: "move"})
			}
		}()
		sending := make(chan struct{})
		go func() { defer close(sending); _ = host.SendClipboard(ctx, make([]byte, 60_000)) }()
		select {
		case <-frames:
		case <-ctx.Done():
			t.Fatal("沒有收到畫面")
		}
		if round%2 == 0 {
			_ = host.Close()
		} else {
			_ = viewer.peer.Close()
		}
		for _, done := range []<-chan struct{}{host.Done(), viewer.peer.Done(), busy, sending} {
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("連線結束後仍在傳送或等待")
			}
		}
		_ = viewer.peer.Close()
	}
	session(0) // 首次連線會啟動整個程序共用的工作。
	session(1)
	// 關閉在背景完成；等到兩秒內不再減少。
	settle := func() (int, int) {
		goroutines, sockets := runtime.NumGoroutine(), openSockets()
		for quiet := time.Now(); time.Since(quiet) < 2*time.Second; time.Sleep(20 * time.Millisecond) {
			if g, s := runtime.NumGoroutine(), openSockets(); g < goroutines || s < sockets {
				goroutines, sockets, quiet = min(g, goroutines), min(s, sockets), time.Now()
			}
		}
		return goroutines, sockets
	}
	goroutines, sockets := settle()
	for round := range 12 {
		session(round)
	}
	if after, open := settle(); after > goroutines || open > sockets {
		var stacks strings.Builder
		_ = pprof.Lookup("goroutine").WriteTo(&stacks, 1)
		t.Fatalf("12 次連線後，背景工作由 %d 增為 %d，socket 由 %d 增為 %d\n%s", goroutines, after, sockets, open, stacks.String())
	}
}

func peerState(p *Peer) string {
	channels := []string{}
	p.mu.RLock()
	for name, dc := range map[string]*webrtc.DataChannel{"畫面": p.screen, "控制": p.control, "剪貼簿": p.clipboard, "聲音": p.audio} {
		if dc != nil {
			channels = append(channels, name+"="+dc.ReadyState().String())
		}
	}
	reason := p.disconnectReason
	p.mu.RUnlock()
	return fmt.Sprintf("ice=%s dtls=%s sctp=%s 連線=%s 通道=%v 結束原因=%q", p.pc.ICEConnectionState(), p.pc.SCTP().Transport().State(), p.pc.SCTP().State(), p.pc.ConnectionState(), channels, reason)
}
