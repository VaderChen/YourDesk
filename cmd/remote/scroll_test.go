package main

import (
	"math"
	"testing"
	"time"

	"yourdesk/internal/p2p"
)

// 觸控板每次更新只移動幾個像素；送出的總量必須與手勢相同。
func TestSlowPreciseScrollReachesHost(t *testing.T) {
	const ticks, pixels = 60, 3 // 每秒 180 像素
	run := func(host bool, platform string) (sent []p2p.Control, total float64) {
		var s scrollReport
		now := time.Now()
		for i := range ticks {
			// 引擎以浮點數乘 0.1，無法精確表示。
			if c, ok := s.control(now.Add(time.Duration(i)*time.Second/ticks), 0, pixels*0.1, true, host, platform); ok {
				sent, total = append(sent, c), total+c.Delta
			}
		}
		return sent, total
	}
	sent, total := run(true, "darwin")
	if len(sent) != ticks || total != ticks*pixels || !sent[0].Pixels || sent[0].Type != "wheel" {
		t.Fatalf("pixel scroll: %d messages, total %v, first %+v", len(sent), total, sent[0])
	}
	sent, total = run(false, "darwin")
	if total != ticks*pixels/scrollPixels {
		t.Fatalf("older macOS host received %v lines, want %v", total, ticks*pixels/scrollPixels)
	}
	for _, c := range sent {
		if c.Delta != math.Trunc(c.Delta) || c.Pixels || c.DeltaX != 0 {
			t.Fatalf("older macOS host received %+v", c)
		}
	}
	// Windows 被控端原本就接受小數，不變更。
	if sent, total = run(false, "windows"); len(sent) != ticks || math.Abs(total-ticks*pixels*0.1) > 1e-9 {
		t.Fatalf("Windows host received %d messages, total %v", len(sent), total)
	}
}

func TestScrollKeepsLineDevicesAndHorizontal(t *testing.T) {
	var s scrollReport
	now := time.Now()
	if c, ok := s.control(now, 0, 0, true, true, "darwin"); ok {
		t.Fatalf("idle update sent %+v", c)
	}
	if c, ok := s.control(now, 0, 0.1, false, true, "darwin"); !ok || c.Pixels || c.Delta != 0.1 {
		t.Fatalf("slow wheel notch sent %+v, %v", c, ok)
	}
	if c, ok := s.control(now, -2, 0, false, true, "darwin"); !ok || c.Pixels || c.DeltaX != -2 {
		t.Fatalf("horizontal wheel sent %+v, %v", c, ok)
	}
	// 舊版被控端不認得水平分量，不送出空的捲動。
	for _, platform := range []string{"darwin", "windows"} {
		if c, ok := s.control(now, -2, 0, false, false, platform); ok {
			t.Fatalf("older %s host received %+v", platform, c)
		}
	}
}

func TestScrollAxisLock(t *testing.T) {
	gesture := func(dx, dy float64) (x, y float64) {
		var s scrollReport
		now := time.Now()
		for i := range 30 {
			// 偶爾出現只有水平雜訊的更新。
			ty := dy
			if i > 0 && i%7 == 0 {
				ty = 0
			}
			if c, ok := s.control(now.Add(time.Duration(i)*16*time.Millisecond), dx, ty, true, true, "darwin"); ok {
				x, y = x+c.DeltaX, y+c.Delta
			}
		}
		return x, y
	}
	if x, y := gesture(0.1, 0.8); x != 0 || y == 0 {
		t.Fatalf("vertical gesture moved %v, %v", x, y)
	}
	if x, y := gesture(1, 0.2); x == 0 || y != 0 {
		t.Fatalf("horizontal gesture moved %v, %v", x, y)
	}
	if x, y := gesture(0.8, 0.8); x == 0 || y == 0 {
		t.Fatalf("diagonal gesture moved %v, %v", x, y)
	}
	// 換方向後不受先前手勢影響。
	var s scrollReport
	now := time.Now()
	for i := range 30 {
		s.control(now.Add(time.Duration(i)*16*time.Millisecond), 0, 2, true, true, "darwin")
	}
	if c, ok := s.control(now.Add(time.Second), 0.5, 0, true, true, "darwin"); !ok || c.DeltaX != 5 || c.Delta != 0 {
		t.Fatalf("new horizontal gesture sent %+v, %v", c, ok)
	}
}
