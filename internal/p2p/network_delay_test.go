package p2p

import (
	"sync/atomic"
	"testing"
	"time"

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
