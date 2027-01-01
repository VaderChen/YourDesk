package p2p

import (
	"context"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/logging"
	"github.com/pion/stun/v4"
	"github.com/pion/transport/v4/vnet"
	"github.com/pion/webrtc/v4"
)

func TestPathFollowerWaitsForSilence(t *testing.T) {
	now := time.Unix(1000, 0)
	paths := &pathFollower{now: func() time.Time { return now }}
	first, second := pathEnds{local: "10.0.0.2", localPort: 1}, pathEnds{local: "10.0.0.2", localPort: 2}
	if paths.request(second) {
		t.Fatal("尚未連上就改道")
	}
	if paths.use(first) {
		t.Fatal("接通被當成改道")
	}
	for range 30 { // 兩條路徑都正常時不改道。
		now = now.Add(2 * time.Second)
		if paths.request(first) || paths.request(second) {
			t.Fatal("使用中的路徑正常卻改道")
		}
	}
	now = now.Add(pathSilence - time.Second)
	if paths.request(second) {
		t.Fatal("零星丟包造成改道")
	}
	now = now.Add(time.Second)
	if !paths.request(second) || paths.request(second) || paths.request(first) {
		t.Fatal("路徑中斷後沒有改道，或改道後又切換")
	}
	if !paths.use(second) {
		t.Fatal("沒有視為改道")
	}
}

// twoPathViewer 建立有兩個位址的被控端與一個檢視端；drop 決定由 from 送往 to 的封包是否遺失。
func twoPathViewer(t *testing.T, drop func(from, to string, b []byte) bool) (host, viewer *Peer) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	router, err := vnet.NewRouter(&vnet.RouterConfig{CIDR: "10.0.0.0/24", MinDelay: 10 * time.Millisecond, LoggerFactory: logging.NewDefaultLoggerFactory()})
	check(err)
	peer := func(p *Peer, ips ...string) *Peer {
		n, err := vnet.NewNet(&vnet.NetConfig{StaticIPs: ips})
		check(err)
		check(router.AddNet(n))
		settings := webrtc.SettingEngine{}
		settings.SetNet(n)
		if p.paths != nil {
			settings.SetNet(&publicAddressNet{Net: n, state: p.public})
			p.paths.apply(&settings)
		} else { // 與桌面版的被控端相同：定期檢查所有路徑，跟著檢視端改道。
			check(settings.SetICERenomination(webrtc.WithRenominationInterval(math.MaxInt64)))
			var last ice.Candidate
			settings.SetICEBindingRequestHandler(func(_ *stun.Message, local, _ ice.Candidate, _ *ice.CandidatePair) bool {
				if !p.Connected() { // 接通後檢視端只檢查它使用中的路徑。
					return false
				}
				moved := last != nil && !last.Equal(local)
				last = local
				return moved
			})
		}
		p.pc, err = newAPI(settings).NewPeerConnection(webrtc.Configuration{})
		check(err)
		p.done = make(chan struct{})
		p.watchPath(p.pc)
		p.bindConnectionStates(p.pc)
		t.Cleanup(func() { _ = p.Close() })
		return p
	}
	host = peer(&Peer{}, "10.0.0.1", "10.0.0.11")
	follower := &Peer{heard: &peerHeard{}, public: &publicAddress{}}
	follower.followPaths()
	viewer = peer(follower, "10.0.0.2")
	router.AddChunkFilter(func(c vnet.Chunk) bool {
		return !drop(c.SourceAddr().String(), c.DestinationAddr().String(), c.UserData())
	})
	check(router.Start())
	t.Cleanup(func() { _ = router.Stop() })
	control, err := host.pc.CreateDataChannel(ControlChannel, &webrtc.DataChannelInit{Ordered: boolPtr(true)})
	check(err)
	host.control = control
	control.OnOpen(host.announceCommands)
	host.onMessage(control, func(m webrtc.DataChannelMessage) {
		var c Control
		if decodeControl(m.Data, &c) == nil {
			host.handleCommand(c)
		}
	})
	viewer.bindViewerChannels(viewer.pc, nil, nil, nil)
	exchange := func(from, to *webrtc.PeerConnection, create func() (webrtc.SessionDescription, error)) {
		description, err := create()
		check(err)
		gathered := webrtc.GatheringCompletePromise(from)
		check(from.SetLocalDescription(description))
		<-gathered
		check(to.SetRemoteDescription(*from.LocalDescription()))
	}
	exchange(host.pc, viewer.pc, func() (webrtc.SessionDescription, error) { return host.pc.CreateOffer(nil) })
	exchange(viewer.pc, host.pc, func() (webrtc.SessionDescription, error) { return viewer.pc.CreateAnswer(nil) })
	time.Sleep(3 * time.Second)
	if !viewer.Connected() || !viewer.SupportsCommand("ping") || !host.SupportsCommand("ping") {
		t.Fatal("沒有連上")
	}
	return host, viewer
}

// 被控端其中一個位址中斷時，手機改走另一個並立即通知被控端，工作階段繼續。
func TestViewerMovesToWorkingPath(t *testing.T) {
	for round := range 4 { // 中斷時間落在兩次定期檢查之間的不同位置。
		synctest.Test(t, func(t *testing.T) {
			var cut atomic.Pointer[string]
			host, viewer := twoPathViewer(t, func(from, to string, _ []byte) bool {
				address := cut.Load()
				return address != nil && (strings.HasPrefix(from, *address) || strings.HasPrefix(to, *address))
			})
			if !host.RemoteCommands().PathFailover {
				t.Fatal("沒有宣告支援改道")
			}
			remote := func() string {
				viewer.paths.mu.Lock()
				defer viewer.paths.mu.Unlock()
				return viewer.paths.selected.remote
			}
			time.Sleep(time.Duration(round) * 470 * time.Millisecond)
			original := remote()
			address := original + ":"
			cut.Store(&address)
			start := time.Now()
			for remote() == original {
				if time.Sleep(5 * time.Millisecond); time.Since(start) > 12*time.Second {
					t.Fatal("手機沒有改道")
				}
			}
			moved := time.Now()
			for {
				if pair, err := host.pc.SCTP().Transport().ICETransport().GetSelectedCandidatePair(); err == nil && pair.Local.Address != original {
					break
				}
				if time.Sleep(5 * time.Millisecond); time.Since(moved) > 200*time.Millisecond {
					t.Fatal("被控端沒有立即跟著改道")
				}
			}
			if _, err := host.CallCommand(t.Context(), "ping"); err != nil || host.DisconnectReason()+viewer.DisconnectReason() != "" {
				t.Fatal(err, host.DisconnectReason(), viewer.DisconnectReason())
			}
		})
	}
}

// ICE 仍正常、資料卻無法往返時，手機自行結束；被控端正常詢問時不另外送出，也不結束。
func TestViewerLeavesSilentHost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var blocked atomic.Bool
		host, viewer := twoPathViewer(t, func(_, _ string, b []byte) bool {
			return blocked.Load() && len(b) > 0 && b[0] > 3
		})
		requests := func() uint64 {
			viewer.commands.mu.Lock()
			defer viewer.commands.mu.Unlock()
			return viewer.commands.sequence
		}
		// 沒有詢問的被控端由手機確認。
		before := requests()
		time.Sleep(time.Minute)
		if n := requests() - before; n < 5 || n > 12 {
			t.Fatalf("一分鐘內確認 %d 次", n)
		}
		stop, stopped := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(stopped)
			for {
				select {
				case <-stop:
					return
				case <-time.After(livenessInterval):
					_, _ = host.CallCommand(t.Context(), "ping")
				}
			}
		}()
		time.Sleep(10 * time.Second)
		before = requests()
		time.Sleep(time.Minute)
		if n := requests() - before; n != 0 {
			t.Fatalf("被控端正常詢問時仍送出 %d 次", n)
		}
		blocked.Store(true)
		start := time.Now()
		<-viewer.Done()
		close(stop)
		<-stopped
		if elapsed := time.Since(start); viewer.DisconnectReason() != pingFailureMessage || elapsed < 30*time.Second || elapsed > 55*time.Second {
			t.Fatalf("%v 後結束：%s", elapsed, viewer.DisconnectReason())
		}
	})
}

func TestSocketPortBehindRouter(t *testing.T) {
	if got := socketPort(&webrtc.ICECandidate{Port: 40000}); got != 40000 {
		t.Fatal(got)
	}
	if got := socketPort(&webrtc.ICECandidate{Port: 62000, RelatedAddress: "10.0.0.2", RelatedPort: 40000}); got != 40000 {
		t.Fatal(got)
	}
}

// 使用中的路徑只通過檢查、資料都遺失時，手機停止回覆並改走另一個位址，不必等到確認逾時而結束。
func TestViewerLeavesPathThatOnlyPassesChecks(t *testing.T) {
	for _, direction := range []string{"被控端送出", "手機送出"} {
		synctest.Test(t, func(t *testing.T) {
			var cut atomic.Pointer[string]
			host, viewer := twoPathViewer(t, func(from, to string, b []byte) bool {
				address := cut.Load()
				if address == nil || len(b) == 0 || b[0] <= 3 {
					return false
				}
				if direction == "手機送出" {
					from = to
				}
				return strings.HasPrefix(from, *address)
			})
			stop, stopped := make(chan struct{}), make(chan struct{})
			go func() { // 被控端平時會定期詢問。
				defer close(stopped)
				for {
					select {
					case <-stop:
						return
					case <-time.After(livenessInterval):
						ctx, cancel := context.WithTimeout(t.Context(), livenessInterval)
						_, _ = host.CallCommand(ctx, "ping")
						cancel()
					}
				}
			}()
			defer func() { close(stop); <-stopped }()
			time.Sleep(20 * time.Second)
			viewer.paths.mu.Lock()
			original := viewer.paths.selected.remote
			viewer.paths.mu.Unlock()
			address := original + ":"
			cut.Store(&address)
			start := time.Now()
			for {
				viewer.paths.mu.Lock()
				moved := viewer.paths.selected.remote != original
				viewer.paths.mu.Unlock()
				if moved {
					break
				}
				if time.Sleep(50 * time.Millisecond); time.Since(start) > 22*time.Second {
					t.Fatalf("%s的資料不通時沒有改道", direction)
				}
			}
			time.Sleep(10 * time.Second)
			if _, err := viewer.CallCommand(t.Context(), "ping"); err != nil || host.DisconnectReason()+viewer.DisconnectReason() != "" {
				t.Fatal(direction, err, host.DisconnectReason(), viewer.DisconnectReason())
			}
			t.Logf("%s：%v 後改道", direction, time.Since(start)-10*time.Second)
		})
	}
}

// 短暫中斷後恢復時不可結束。
func TestViewerKeepsRecoveredSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var blocked atomic.Bool
		_, viewer := twoPathViewer(t, func(_, _ string, b []byte) bool { return blocked.Load() && len(b) > 0 && b[0] > 3 })
		for range 3 {
			blocked.Store(true)
			time.Sleep(20 * time.Second)
			blocked.Store(false)
			time.Sleep(20 * time.Second)
			if reason := viewer.DisconnectReason(); reason != "" {
				t.Fatal(reason)
			}
		}
	})
}
