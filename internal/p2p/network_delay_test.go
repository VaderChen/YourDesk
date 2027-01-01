package p2p

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/transport/v4/vnet"
	"github.com/pion/webrtc/v4"
)

func TestNetworkDelayKeepsLowestMeasurement(t *testing.T) {
	var d networkDelay
	now := time.Unix(1000, 0)
	calls := 0
	measured := time.Duration(0)
	measure := func() time.Duration { calls++; return measured }
	if d.get(now, measure) != 0 {
		t.Fatal("尚無量測時須返回 0")
	}
	measured = 80 * time.Millisecond
	if d.get(now.Add(networkDelayRefresh/2), measure) != 0 || calls != 1 {
		t.Fatal("查詢過於頻繁", calls)
	}
	now = now.Add(networkDelayRefresh)
	if d.get(now, measure) != measured {
		t.Fatal("未採用量測")
	}
	// 自己造成的排隊使量測增加，不得放寬門檻。
	measured = 400 * time.Millisecond
	if got := d.get(now.Add(networkDelayRefresh), measure); got != 80*time.Millisecond {
		t.Fatal("基準隨排隊增加", got)
	}
}

// 路徑本身變長時須跟著提高；只有其中一項變長可能是排隊或重送。
func TestNetworkDelayFollowsLongerPath(t *testing.T) {
	const ms = time.Millisecond
	for _, c := range []struct {
		name                        string
		first, measured, sent, want time.Duration
	}{
		{"量測與資料都變長", 20 * ms, 560 * ms, 550 * ms, 550 * ms},
		{"取較短的一個", 20 * ms, 400 * ms, 900 * ms, 400 * ms},
		{"只有資料變慢，可能是重送", 20 * ms, 21 * ms, 1200 * ms, 20 * ms},
		{"只有量測變長，可能是排隊", 20 * ms, 400 * ms, 40 * ms, 20 * ms},
		{"沒有樣本", 20 * ms, 400 * ms, 0, 20 * ms},
		{"變動太小", 200 * ms, 280 * ms, 290 * ms, 200 * ms},
		{"尚無量測", 0, 0, 500 * ms, 0},
	} {
		var d networkDelay
		now := time.Unix(1000, 0)
		d.get(now, func() time.Duration { return c.first })
		now = now.Add(networkDelayRefresh)
		d.get(now, func() time.Duration { return c.measured })
		if raised := d.raise(c.sent); raised != (c.want != c.first) {
			t.Error(c.name, "傳回", raised)
		}
		if got := d.get(now, nil); got != c.want {
			t.Errorf("%s：%v，應為 %v", c.name, got, c.want)
		}
		if c.first > 0 && d.get(now.Add(networkDelayRefresh), func() time.Duration { return c.first }) != c.first {
			t.Error(c.name, "恢復後未降回原本的往返時間")
		}
	}
}

// 以過低的基準量到的速度只是自己放出的量，提高基準後不得繼續用來限制。
func TestLongerPathDiscardsLinkRate(t *testing.T) {
	var p Peer
	p.pathDelay = networkDelay{lowest: 20 * time.Millisecond, current: 560 * time.Millisecond}
	p.screenLink.full, p.screenLink.rates = true, [2]float64{15_000, 14_000}
	if p.measured(0); !p.screenLink.full {
		t.Fatal("沒有樣本時不應捨棄")
	}
	if p.measured(550 * time.Millisecond); p.screenLink.full || p.screenLink.rates != [2]float64{} {
		t.Fatal("仍以先前的速度限制")
	}
}

// 連線途中路徑變長時，不得把還在路上的資料當成壅塞而暫停影像。
func TestLongerPathIsNotCongestion(t *testing.T) {
	var filters []*vnet.DelayFilter
	p, _ := wrappedPeers(t, 10*time.Millisecond, 0, func(n vnet.NIC) vnet.NIC {
		f, err := vnet.NewDelayFilter(n)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		filters = append(filters, f)
		return f
	}, func(int, bool) bool { return false }, func(*webrtc.DataChannel) {})
	sequence := uint64(0)
	stream := func(length time.Duration) (blocked time.Duration) {
		t.Helper()
		for until := time.Now().Add(length); time.Now().Before(until); time.Sleep(50 * time.Millisecond) {
			sequence++
			started := time.Now()
			if err := p.SendFrameLimited(t.Context(), Frame{Sequence: sequence, Width: 64, Height: 64, JPEG: make([]byte, 2000)}, func() int { return 50_000_000 }); err != nil {
				t.Fatal(err)
			}
			blocked += time.Since(started)
		}
		return blocked
	}
	stream(1500 * time.Millisecond)
	if base := p.networkDelay(time.Now()); base == 0 || base > 100*time.Millisecond {
		t.Fatal("起始的往返時間不符", base)
	}
	for _, f := range filters {
		f.SetDelay(250 * time.Millisecond)
	}
	stream(6 * time.Second) // 每 2 秒才量測一次。
	if base := p.networkDelay(time.Now()); base < 400*time.Millisecond {
		t.Error("往返時間沒有跟著路徑變長", base)
	}
	if blocked := stream(3 * time.Second); blocked > 300*time.Millisecond {
		t.Error("影像被當成壅塞而暫停", blocked)
	}
}

func TestAudioWritable(t *testing.T) {
	const size, network = 264, 120 * time.Millisecond
	for _, c := range []struct {
		name            string
		buffered        uint64
		oldest, network time.Duration
		want            bool
	}{
		{"少量在途", 3 * size, time.Second, 0, true},
		{"沒有往返時間時維持數量上限", 3*size + 1, 0, 0, false},
		{"一個往返內的資料", 7 * size, network, network, true},
		{"超過往返時間仍未確認", 12 * size, network + audioQueueDelay, network, false},
	} {
		if got := audioWritable(size, c.buffered, c.oldest, c.network); got != c.want {
			t.Error(c.name, got)
		}
	}
}

// 延遲高但未掉包的網路上，不得把途中的資料當成排隊而丟棄聲音或暫停影像。
func TestHighLatencyIsNotCongestion(t *testing.T) {
	var audio, frames atomic.Int32
	var assembler frameAssembler
	p, screen := delayedPeers(t, 200*time.Millisecond, func(int, bool) bool { return false }, func(label string, data []byte) {
		if label == AudioChannel {
			audio.Add(1)
		} else if _, ok := assembler.add(data); ok {
			frames.Add(1)
		}
	})
	p.screen = screen
	dc, err := p.pc.CreateDataChannel(AudioChannel, audioChannelOptions())
	if err != nil {
		t.Fatal(err)
	}
	open := make(chan struct{})
	dc.OnOpen(func() { close(open) })
	select {
	case <-open:
	case <-time.After(10 * time.Second):
		t.Fatal("聲音通道未開啟")
	}
	p.audio = dc
	deadline := time.Now().Add(10 * time.Second)
	for p.networkDelay(time.Now()) < 400*time.Millisecond {
		if time.Now().After(deadline) {
			t.Fatal("沒有往返時間", p.networkDelay(time.Now()))
		}
		time.Sleep(50 * time.Millisecond)
	}
	const packets = 100
	start := time.Now()
	var blocked time.Duration
	for i := range packets {
		time.Sleep(time.Until(start.Add(time.Duration(i) * 20 * time.Millisecond)))
		if err := p.SendAudio(make([]byte, 264)); err != nil {
			t.Fatal(err)
		}
		if i%5 == 0 {
			f := Frame{Sequence: uint64(i + 1), Width: 64, Height: 64, JPEG: make([]byte, 4000)}
			sending := time.Now()
			if err := p.SendFrameLimited(t.Context(), f, func() int { return 20_000_000 }); err != nil {
				t.Fatal(err)
			}
			blocked += time.Since(sending)
		}
	}
	// 20 張小影格依流量上限共約 40 ms。
	if blocked > 300*time.Millisecond {
		t.Error("影像被當成壅塞而暫停", blocked)
	}
	deadline = time.Now().Add(3 * time.Second)
	for (audio.Load() < packets || frames.Load() < packets/5) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if audio.Load() < packets*95/100 || frames.Load() != packets/5 {
		t.Fatalf("收到聲音 %d／%d、影格 %d／%d", audio.Load(), packets, frames.Load(), packets/5)
	}
	if dc.ReadyState() != webrtc.DataChannelStateOpen {
		t.Fatal("聲音通道已關閉")
	}
}
