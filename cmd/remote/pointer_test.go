package main

import (
	"math"
	"testing"
	"time"

	"yourdesk/internal/p2p"
)

func TestNativePointerUsesCanvasCoordinates(t *testing.T) {
	for _, tc := range []struct {
		name         string
		nx, ny       float64
		w, h         int
		valid        bool
		wantX, wantY float64
	}{
		{"retina", .25, .75, 2000, 1000, true, 500, 750},
		{"outside", -0.1, 1.2, 1000, 500, true, -100, 600},
		{"not ready", .5, .5, 1000, 500, false, 10, 20},
		{"no canvas", .5, .5, 0, 500, true, 10, 20},
		{"invalid", math.NaN(), .5, 1000, 500, true, 10, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x, y := canvasPointer(10, 20, tc.nx, tc.ny, tc.w, tc.h, tc.valid)
			if x != tc.wantX || y != tc.wantY {
				t.Fatalf("got (%v,%v)", x, y)
			}
		})
	}
	// 引擎座標不變時，觸控板的原生位置仍更新；微小位移也不受閒置門檻限制。
	x1, _ := canvasPointer(10, 20, .5, .5, 1000, 500, true)
	x2, _ := canvasPointer(10, 20, .501, .5, 1000, 500, true)
	if x2-x1 != 1 {
		t.Fatal("small native motion ignored")
	}
}

// 以每秒 60 次更新計算送出次數；最後位置必須在停下後重送，操作期間不可減少。
func TestPointerReportsOnlyWhenNeeded(t *testing.T) {
	var r pointerReport
	now := time.Unix(1000, 0)
	run := func(length time.Duration, target func(int) pointerTarget, acting bool) (sent int) {
		for i := range int(length * 60 / time.Second) {
			now = now.Add(time.Second / 60)
			if r.due(now, target(i), acting) {
				sent++
			}
		}
		return sent
	}
	still := func(int) pointerTarget { return pointerTarget{x: .5, y: .5} }
	if n := run(time.Second, func(i int) pointerTarget { return pointerTarget{x: float64(i) / 100} }, false); n != 60 {
		t.Fatalf("移動 60 次只送出 %d 次", n)
	}
	if n := run(pointerSettle, still, false); n < 58 {
		t.Fatalf("停下後只重送 %d 次，壅塞時可能遺失最後位置", n)
	}
	if n := run(time.Minute, still, false); n < 5 || n > 8 {
		t.Fatalf("靜止一分鐘送出 %d 次", n)
	}
	if n := run(time.Second, still, true); n != 60 {
		t.Fatalf("按住或滾動期間只送出 %d 次", n)
	}
	run(2*time.Second, still, false)
	// 位置相同但對象已改變時，必須立即送出。
	for _, target := range []pointerTarget{{display: 1, x: .5, y: .5}, {viewID: 2, x: .5, y: .5}, {peer: &p2p.Peer{}, x: .5, y: .5}} {
		now = now.Add(time.Second / 60)
		if !r.due(now, target, false) {
			t.Fatalf("切換對象後沒有送出位置：%+v", target)
		}
		run(pointerSettle+50*time.Millisecond, func(int) pointerTarget { return target }, false)
	}
}
