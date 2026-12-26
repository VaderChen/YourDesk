package p2p

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func TestTailProbeWaitsForQuietPeriod(t *testing.T) {
	const delay = time.Hour // 計時器不會在測試期間觸發，由測試直接呼叫 due。
	start := time.Unix(1000, 0)
	var probe tailProbe
	defer func() { probe.timer.Stop() }()
	fire := func() { t.Error("計時器提前觸發") }
	if probe.due(start, delay) {
		t.Fatal("沒有資料時不應補送")
	}
	probe.sent(false, start, delay, fire)
	probe.sent(false, start.Add(delay/2), delay, fire)
	if probe.due(start.Add(delay), delay) {
		t.Fatal("期間仍有新資料，應重新計時")
	}
	// 緊接在後的聲音不足以判定遺失，仍須補送。
	probe.sent(true, start.Add(delay), delay, fire)
	if !probe.due(start.Add(delay*3/2), delay) {
		t.Fatal("安靜後未補送")
	}
	if probe.due(start.Add(2*delay), delay) {
		t.Fatal("同一批資料重複補送")
	}
	probe.sent(false, start.Add(2*delay), delay, fire)
	probe.sent(true, start.Add(3*delay), delay, fire)
	if probe.due(start.Add(3*delay), delay) {
		t.Fatal("較晚的聲音已能使接收端發現缺口，不必補送")
	}
}

// 串流的下一張影格就能使接收端發現缺口，不應每張都補送。
func TestTailProbeSkipsSteadyStream(t *testing.T) {
	const delay = tailProbeDelay
	for _, tc := range []struct {
		name   string
		gaps   []time.Duration // 依序重複。
		probes bool
	}{
		{"每秒 30 張", []time.Duration{33 * time.Millisecond}, false},
		{"間隔不均", []time.Duration{28 * time.Millisecond, 45 * time.Millisecond, 25 * time.Millisecond}, false},
		{"每張分批送出", []time.Duration{time.Millisecond, 0, 40 * time.Millisecond}, false},
		{"單次點擊", []time.Duration{60 * time.Millisecond, 400 * time.Millisecond}, true},
		{"每秒 10 張", []time.Duration{100 * time.Millisecond}, true},
	} {
		var probe tailProbe
		now, count := time.Unix(1000, 0), 0
		for i := range 120 {
			// 計時器由測試模擬：間隔內每毫秒檢查一次。
			probe.sent(false, now, delay, func() {})
			probe.timer.Stop()
			for end := now.Add(tc.gaps[i%len(tc.gaps)]); now.Before(end); now = now.Add(time.Millisecond) {
				if probe.due(now, delay) && i > 3*steadyCount {
					count++
				}
				probe.timer.Stop()
			}
		}
		if (count > 0) != tc.probes {
			t.Errorf("%s：補送 %d 次", tc.name, count)
		}
		// 停下來之後仍須補送，最後一張遺失時才不必等待逾時。
		probe.sent(false, now, delay, func() {})
		probe.timer.Stop()
		if !probe.due(now.Add(steadyMaxGap*3/2), delay) {
			t.Errorf("%s：停止後沒有補送", tc.name)
		}
		probe.timer.Stop()
	}
}

// 遺失的是最後一包時，不必等傳輸層逾時（單一封包約為兩倍往返時間加 200 ms）。
func TestLostLastPacketRecoversQuickly(t *testing.T) {
	var drop atomic.Bool
	received := make(chan string, 64)
	p, screen := delayedPeers(t, 20*time.Millisecond, func(size int, fromHost bool) bool {
		return fromHost && size > 500 && drop.CompareAndSwap(true, false)
	}, func(label string, data []byte) {
		if label != AudioChannel {
			received <- label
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
	p.mu.Lock()
	p.audio = dc
	p.mu.Unlock()
	send := func(sequence uint64) time.Duration {
		start := time.Now()
		if err := p.SendFrame(Frame{Sequence: sequence, Width: 8, Height: 8, JPEG: make([]byte, 600)}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-received:
		case <-time.After(5 * time.Second):
			t.Fatal("資料未送達")
		}
		return time.Since(start)
	}
	// 電腦忙碌時個別幾次可能變慢；沒有補送時每次都超過 240 ms。
	var waits []time.Duration
	quick := 0
	for i := range 5 {
		send(uint64(2*i + 1))
		time.Sleep(150 * time.Millisecond)
		drop.Store(true)
		// 補送約 25 ms，加上一個半往返 60 ms。
		elapsed := send(uint64(2*i + 2))
		if waits = append(waits, elapsed.Round(time.Millisecond)); elapsed <= 180*time.Millisecond {
			quick++
		}
		if drop.Load() {
			t.Fatal("測試未實際遺失封包")
		}
		time.Sleep(150 * time.Millisecond)
	}
	if quick < 2 {
		t.Errorf("遺失後等待 %v", waits)
	}
	if dc.ReadyState() != webrtc.DataChannelStateOpen {
		t.Fatal("聲音通道已關閉")
	}
}

// 對端的聲音佇列不得收到補送的訊息。
func TestTailProbeIsIgnoredByAudio(t *testing.T) {
	a, b := clipboardTestPeers(t, func(Control) {})
	clipboardEventually(t, func() bool {
		b.mu.RLock()
		defer b.mu.RUnlock()
		return a.audio.ReadyState() == webrtc.DataChannelStateOpen && b.audio != nil
	})
	before := b.receivedMessages.Load()
	if err := a.SendControl(Control{Type: "move"}); err != nil {
		t.Fatal(err)
	}
	clipboardEventually(t, func() bool { return b.receivedMessages.Load() >= before+2 })
	if len(b.AudioMessages()) != 0 || a.audio.ReadyState() != webrtc.DataChannelStateOpen {
		t.Fatal("補送的訊息被當成聲音")
	}
}
