package p2p

import (
	"math/rand/v2"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"yourdesk/internal/signaling"
)

func TestCompareTrial(t *testing.T) {
	// 每個字元是一輪：1 表示有回覆。
	path := func(rounds string, delay time.Duration) *trialPath {
		p := &trialPath{}
		for i, c := range rounds {
			if c == '1' {
				p.answered[i] = delay
			}
		}
		return p
	}
	const near, far = 10 * time.Millisecond, 80 * time.Millisecond
	port := func(rounds string, delay time.Duration) *trialPath {
		p := path(rounds, delay)
		p.port = &localPort{}
		return p
	}
	for _, tc := range []struct {
		name     string
		selected string
		backups  []*trialPath
		want     int // -1 表示不改道。
		settled  bool
	}{
		{"全部中斷", "000000", []*trialPath{path("111111", near)}, 0, false},
		{"差距不足", "00000", []*trialPath{path("11111", near)}, -1, false},
		{"少數通過", "0100000", []*trialPath{path("1111111", near)}, 0, false},
		{"遺失一半", "010101010101", []*trialPath{path("111111111111", near)}, 0, false},
		{"備用路徑同樣中斷", "000000", []*trialPath{path("000000", near)}, -1, false},
		{"各路徑同樣不穩", "0101010101", []*trialPath{path("1010101011", near)}, -1, false},
		{"零星遺失", "011111", []*trialPath{path("111111", near)}, -1, true},
		{"剛開始", "1", []*trialPath{path("1", near)}, -1, false},
		{"選延遲較短的", "000000", []*trialPath{path("111111", far), path("111111", near)}, 1, false},
		{"選回覆較多的", "0000000", []*trialPath{path("0111111", near), path("1111111", far)}, 1, false},
		{"沒有備用路徑", "000000", nil, -1, false},
		{"更換連接埠", "000", []*trialPath{port("111", near)}, 0, false},
		{"更換連接埠的差距不足", "00", []*trialPath{port("11", near)}, -1, false},
		{"差距只夠更換連接埠", "0000", []*trialPath{path("1111", near), port("1110", far)}, 1, false},
		{"所有連接埠都中斷", "000000", []*trialPath{port("000000", near)}, -1, false},
	} {
		better, settled := compareTrial(path(tc.selected, near), tc.backups, len(tc.selected))
		got := -1
		for i, p := range tc.backups {
			if p == better {
				got = i
			}
		}
		if got != tc.want || settled != tc.settled {
			t.Errorf("%s：選擇 %d、結束 %v", tc.name, got, settled)
		}
	}
}

// 加密交握剛開始就遺失封包時，仍須改道並完成連線；否則重送間隔逐次加倍，要數十秒甚至無法接通。
func TestConnectsWhenPathFailsDuringHandshake(t *testing.T) {
	var bad atomic.Pointer[string]
	started := time.Now()
	filteredPathPeers(t, func(from, _ string, packet []byte) bool {
		if len(packet) > 0 && packet[0] >= 20 && packet[0] < 64 && (from == "10.0.0.1" || from == "10.0.0.11") { // 被控端的加密封包。
			bad.CompareAndSwap(nil, &from)
		}
		ip := bad.Load()
		return ip != nil && from == *ip
	})
	t.Logf("%v 後接通", time.Since(started).Round(10*time.Millisecond))
}

// 檢視端在回覆中就表明支援改道，不必等到加密交握完成後的能力公告。
func TestAnswerAnnouncesPathFailover(t *testing.T) {
	relay := newOfferRelay(t)
	waiting := relay.host(t, t.Context())
	viewer, err := NewViewer(t.Context(), relay.dial(t, signaling.RoleViewer), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	host := <-waiting
	if host == nil {
		t.Fatal("被控端沒有收到回覆")
	}
	defer host.Close()
	host.paths.mu.Lock()
	switchable := host.paths.switchable
	host.paths.mu.Unlock()
	if !switchable {
		t.Fatal("被控端不知道檢視端支援改道")
	}
	// 實際的網路介面上，也須能辨識使用中的路徑屬於哪一個 socket。
	for started := time.Now(); !host.Connected() || !viewer.Connected(); time.Sleep(5 * time.Millisecond) {
		if time.Since(started) > 20*time.Second {
			t.Fatal("沒有連上")
		}
	}
	if selected, _, _ := host.paths.trial.candidates(); selected == nil {
		t.Fatal("無法辨識使用中的路徑")
	}
}

// 不同本機位址的 socket 可能剛好使用相同的連接埠。
func TestPathSocketsWithSamePort(t *testing.T) {
	remote := netip.MustParseAddrPort("10.0.0.2:9")
	path := newPathKey("10.0.0.1", 5000, "", 0, "10.0.0.2", 9)
	mapped := newPathKey("203.0.113.1", 6000, "0.0.0.0", 5000, "10.0.0.2", 9) // 經路由器查得的位址。
	socket := func(address string) localSocket { return newLocalSocket(netip.MustParseAddr(address), 5000) }
	for _, tc := range []struct {
		path    pathKey
		address string
		want    bool
	}{
		{path, "10.0.0.1", true}, {path, "::ffff:10.0.0.1", true}, {path, "10.0.0.11", false}, {path, "0.0.0.0", false},
		{mapped, "0.0.0.0", true}, {mapped, "::", true}, {mapped, "10.0.0.1", false},
	} {
		if got := tc.path.uses(socket(tc.address), remote); got != tc.want {
			t.Errorf("%s 使用 %s：%v", tc.path.local, tc.address, got)
		}
	}
}

// 使用中的路徑只有一個方向遺失大部分封包時，偶爾通過的檢查不可使工作階段一直停在這條路徑。
func TestSessionLeavesLossyPath(t *testing.T) {
	for _, tc := range []struct {
		name     string
		loss     float64
		fromHost bool
	}{
		{"被控端送出遺失九成", 0.9, true},
		{"被控端送出全部遺失", 1, true},
		{"檢視端送出遺失九成", 0.9, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var bad atomic.Pointer[string]
			host, viewer, paths := filteredPathPeers(t, func(from, to string, _ []byte) bool {
				ip := bad.Load()
				if ip == nil || tc.fromHost && from != *ip || !tc.fromHost && to != *ip {
					return false
				}
				return rand.Float64() < tc.loss
			})
			t.Parallel() // 虛擬網路共用全域計數器，須先依序建立。
			if elapsed := lossyPathRecovery(t, host, viewer, paths, &bad); elapsed > 14*time.Second {
				t.Fatalf("%v 後才恢復", elapsed)
			} else {
				t.Logf("%s：%v 後恢復", tc.name, elapsed.Round(10*time.Millisecond))
			}
		})
	}
}

// lossyPathRecovery 使被控端使用中的位址開始遺失封包，返回資料恢復往返所需的時間。
func lossyPathRecovery(t *testing.T, host, viewer *Peer, paths *pathFailover, bad *atomic.Pointer[string]) time.Duration {
	t.Helper()
	var echoed atomic.Int64
	host.control.OnMessage(func(m webrtc.DataChannelMessage) {
		var c Control
		if len(m.Data) == 1 {
			echoed.Add(1)
		} else if decodeControl(m.Data, &c) == nil {
			host.handleCommand(c)
		}
	})
	time.Sleep(3*time.Second + rand.N(2*time.Second)) // 與定期檢查錯開。
	paths.mu.Lock()
	victim := paths.selected.local
	paths.mu.Unlock()
	bad.Store(&victim)
	start := time.Now()
	for sent := int64(0); ; time.Sleep(50 * time.Millisecond) {
		if err := host.control.Send([]byte{1}); err != nil {
			t.Fatal(err)
		}
		sent++
		paths.mu.Lock()
		moved := paths.selected.local != victim
		paths.mu.Unlock()
		if elapsed := time.Since(start); moved && sent-echoed.Load() <= 2 {
			return elapsed
		} else if elapsed > 90*time.Second {
			t.Fatalf("沒有恢復：改道 %v、未送達 %d", moved, sent-echoed.Load())
		}
		select {
		case <-host.Done():
			t.Fatal("被控端結束了工作階段")
		case <-viewer.Done():
			t.Fatal("檢視端結束了工作階段")
		default:
		}
	}
}
