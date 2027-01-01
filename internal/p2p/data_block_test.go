package p2p

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// dataBlock 封住使用中的連線，只讓路徑檢查通過。
type dataBlock struct {
	mu      sync.Mutex
	last    string
	blocked map[string]bool
}

func (d *dataBlock) drop(from, to string, b []byte) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(b) == 0 || b[0] <= 3 {
		return false
	}
	key := from + ">" + to
	if strings.HasPrefix(from, "203.0.113.1:") || strings.HasPrefix(from, "203.0.113.11:") {
		d.last = key
	}
	return d.blocked[key]
}

// block 封住被控端正在使用的連線；both 為 true 時兩個方向都封住，reverse 為 true 時只封住檢視端送出的方向。
func (d *dataBlock) block(both, reverse bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	from, to, _ := strings.Cut(d.last, ">")
	if d.blocked == nil {
		d.blocked = map[string]bool{}
	}
	if !reverse || both {
		d.blocked[from+">"+to] = true
	}
	if reverse || both {
		d.blocked[to+">"+from] = true
	}
}

// 使用中的連線只通過路徑檢查、資料都遺失時，兩端都會收到對方的檢查與回覆；仍須改走其他路徑或連接埠。
func TestSessionLeavesPathThatOnlyPassesChecks(t *testing.T) {
	strict := func() *natNet { return &natNet{strict: true} }
	for _, c := range []struct {
		name     string
		network  func() pathNetwork
		released bool // 被控端如同已發行的版本，不以資料是否送達判斷，只能由檢視端停止回覆。
		limit    time.Duration
	}{
		{"嚴格的路由器", func() pathNetwork { return pathNetwork{nats: [2]*natNet{strict(), strict()}} }, false, 2500 * time.Millisecond},
		{"嚴格的路由器，只由函式庫改道", func() pathNetwork { return pathNetwork{nats: [2]*natNet{strict(), strict()}, plain: true} }, false, 4500 * time.Millisecond},
		{"更換連接埠", func() pathNetwork { return pathNetwork{nats: [2]*natNet{{}, {}}} }, false, 2500 * time.Millisecond},
		{"已發行的被控端", func() pathNetwork { return pathNetwork{nats: [2]*natNet{strict(), strict()}} }, true, 14 * time.Second},
	} {
		for direction, name := range []string{"被控端送出", "檢視端送出", "兩個方向"} {
			var longest time.Duration
			for round := range 8 {
				synctest.Test(t, func(t *testing.T) {
					block := &dataBlock{}
					network := c.network()
					network.drop, network.unaware = block.drop, c.released
					host, viewer, echoed := publicPeers(t, network)
					host.announceCommands()
					stop := make(chan struct{})
					var sender sync.WaitGroup
					sender.Go(func() { // 檢視端的輸入與詢問的回覆。
						for {
							select {
							case <-stop:
								return
							case <-time.After(400 * time.Millisecond):
								_ = viewer.sendData(viewer.control, []byte{1, 1})
							}
						}
					})
					defer sender.Wait()
					defer close(stop)
					time.Sleep(4*time.Second + time.Duration(round)*270*time.Millisecond)
					// 改道後再次封住新的路徑；先前的已經恢復。
					for range 2 {
						block.mu.Lock()
						block.blocked = nil
						block.mu.Unlock()
						block.block(direction == 2, direction == 1)
						time.Sleep(25 * time.Millisecond) // 封住前送出的先抵達。
						start := time.Now()
						for before := echoed.Load(); echoed.Load() < before+5; {
							if time.Sleep(20 * time.Millisecond); time.Since(start) > 35*time.Second {
								t.Fatalf("%s，%s：沒有改道", c.name, name)
							}
						}
						longest = max(longest, time.Since(start))
						time.Sleep(21 * time.Second) // 停用的連接埠 20 秒後才再次使用。
					}
					if reason := host.DisconnectReason() + viewer.DisconnectReason(); reason != "" {
						t.Fatal(reason)
					}
				})
			}
			if longest > c.limit {
				t.Errorf("%s，%s：最長 %v", c.name, name, longest)
			} else {
				t.Logf("%s，%s：最長 %v", c.name, name, longest)
			}
		}
	}
}

// 備用路徑也可能只通過檢查；已確定不通的不再改回去，才能找到真正可用的那一條。
func TestSessionFindsTheOnlyPathWithData(t *testing.T) {
	var longest time.Duration
	for choice := range 3 {
		for round := range 8 {
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				var open [2]string // 唯一能送達資料的連線，兩個方向。
				host, viewer, echoed := publicPeers(t, pathNetwork{nats: [2]*natNet{{strict: true}, {strict: true}}, drop: func(from, to string, b []byte) bool {
					mu.Lock()
					defer mu.Unlock()
					key := from + ">" + to
					return open[0] != "" && len(b) > 0 && b[0] > 3 && key != open[0] && key != open[1]
				}})
				time.Sleep(4*time.Second + time.Duration(round)*270*time.Millisecond)
				_, backups, _ := host.paths.trial.candidates()
				if len(backups) != 3 {
					t.Fatalf("備用路徑 %d 條", len(backups))
				}
				slices.SortFunc(backups, func(a, b *trialPath) int {
					return cmp.Or(cmp.Compare(a.socket.socket.port, b.socket.socket.port), a.key.Compare(b.key))
				})
				path := backups[choice]
				local, remote := fmt.Sprintf("203.0.113.1:%d", path.socket.socket.port), path.key.String()
				mu.Lock()
				open = [2]string{local + ">" + remote, remote + ">" + local}
				mu.Unlock()
				time.Sleep(25 * time.Millisecond)
				start := time.Now()
				for before := echoed.Load(); echoed.Load() < before+5; {
					if time.Sleep(20 * time.Millisecond); time.Since(start) > 20*time.Second {
						t.Fatal("沒有找到可用的路徑")
					}
				}
				longest = max(longest, time.Since(start))
				if reason := host.DisconnectReason() + viewer.DisconnectReason(); reason != "" {
					t.Fatal(reason)
				}
			})
		}
	}
	// 每條路徑最多試一次，各約 2 秒；重複選到已確定不通的路徑就會超過。
	if longest > 7*time.Second {
		t.Fatalf("最長 %v", longest)
	}
	t.Logf("最長 %v", longest)
}

// 資料短暫停滯但隨即恢復時不改道，也不更換連接埠。
func TestBriefDataStallKeepsPath(t *testing.T) {
	for index, gap := range []time.Duration{300 * time.Millisecond, 800 * time.Millisecond, 1100 * time.Millisecond, 300 * time.Millisecond, 800 * time.Millisecond} {
		strict := index < 3 // 不限制來源的路由器可以更換連接埠；沒有其他代價，因此停滯超過 1 秒就會更換。
		for round := range 8 {
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				var until time.Time
				host, _, _ := publicPeers(t, pathNetwork{nats: [2]*natNet{{strict: strict}, {strict: strict}}, drop: func(_, _ string, b []byte) bool {
					mu.Lock()
					defer mu.Unlock()
					return len(b) > 0 && b[0] > 3 && time.Now().Before(until)
				}})
				time.Sleep(4*time.Second + time.Duration(round)*130*time.Millisecond)
				before, _, _ := host.paths.trial.candidates()
				mu.Lock()
				until = time.Now().Add(gap)
				mu.Unlock()
				time.Sleep(10 * time.Second)
				after, _, _ := host.paths.trial.candidates()
				if before == nil || after == nil || before.socket != after.socket || before.key != after.key {
					t.Fatalf("資料停滯 %v 就改道", gap)
				}
				ports := before.socket.portSwitcher
				ports.mu.Lock()
				defer ports.mu.Unlock()
				if ports.out != ports.origin {
					t.Fatalf("資料停滯 %v 就更換連接埠", gap)
				}
			})
		}
	}
}

// 資料正常，或閒置而只有被控端的定期詢問時，檢視端都照常回覆檢查，路徑不變。
func TestHealthySessionAnswersChecks(t *testing.T) {
	for _, idle := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			network := pathNetwork{nats: [2]*natNet{{strict: true}, {strict: true}}, delay: 10 * time.Millisecond, cidr: "203.0.113.0/24", server: addressServer, hostIPs: []string{"203.0.113.1"}, viewerIPs: []string{"203.0.113.2"}}
			var host, viewer *Peer
			if idle {
				host, viewer, _ = network.connect(t)
			} else {
				host, viewer, _ = publicPeers(t, network)
			}
			host.announceCommands()
			time.Sleep(3 * time.Second)
			before, _, _ := host.paths.trial.candidates()
			for range 24 {
				if time.Sleep(livenessInterval); idle {
					if _, err := host.CallCommand(t.Context(), "ping"); err != nil {
						t.Fatal(err)
					}
				}
				silent := &viewer.paths.public.silent
				silent.mu.Lock()
				muted, port := silent.muted, silent.port
				silent.mu.Unlock()
				if muted || port == 0 {
					t.Fatalf("閒置 %v：停止回覆 %v、連接埠 %d", idle, muted, port)
				}
			}
			if after, _, _ := host.paths.trial.candidates(); before == nil || after == nil || before.socket != after.socket || before.key != after.key {
				t.Fatal("路徑正常卻改道")
			}
		})
	}
}
