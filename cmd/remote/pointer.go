package main

import (
	"math"
	"time"

	"github.com/hajimehoshi/ebiten/v2"

	"yourdesk/internal/p2p"
)

const (
	// 移動訊息在網路壅塞時可能被捨棄；停下後短暫重送，確保最後位置送達。
	pointerSettle = time.Second
	// 靜止時仍低頻重送：補上較長壅塞期間捨棄的位置，並維持遠端的使用中狀態。
	// 每次都會把遠端使用者移動的游標拉回，因此不可過密；系統最短的閒置設定為一分鐘。
	pointerHeartbeat = 10 * time.Second
)

type pointerTarget struct {
	peer    *p2p.Peer
	display int
	viewID  uint64
	x, y    float64
}

// pointerReport 決定游標位置是否需要送出。靜止時逐幀重送會持續占用網路與兩端 CPU，
// 也會不斷拉回遠端使用者正在移動的游標。
type pointerReport struct {
	last          pointerTarget
	changed, sent time.Time
}

// due 的 acting 表示正在按住、放開按鈕或滾動；此時維持逐幀送出。
func (r *pointerReport) due(now time.Time, target pointerTarget, acting bool) bool {
	if target != r.last {
		r.last, r.changed = target, now
	}
	if !acting && now.Sub(r.changed) > pointerSettle && now.Sub(r.sent) < pointerHeartbeat {
		return false
	}
	r.sent = now
	return true
}

func (g *game) pointerTarget(x, y float64) pointerTarget {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return pointerTarget{g.peer, g.displayedDisplay, g.agentViewID, x, y}
}

// 繪圖、工具列與裁切共用最終畫布座標；原生樣本尚未就緒時沿用引擎。
func (g *game) pointerPosition() (float64, float64) {
	x, y := ebiten.CursorPosition()
	px, py := g.finalTransform.Apply(float64(x), float64(y))
	nx, ny, valid := nativePointer()
	return canvasPointer(px, py, nx, ny, g.finalWidth, g.finalHeight, valid)
}

func canvasPointer(px, py, nx, ny float64, width, height int, valid bool) (float64, float64) {
	if !valid || width <= 0 || height <= 0 || math.IsNaN(nx) || math.IsNaN(ny) || math.IsInf(nx, 0) || math.IsInf(ny, 0) {
		return px, py
	}
	// 不限制到 [0,1]；視窗外座標必須仍在外面，讓命中檢查拒絕輸入。
	return nx * float64(width), ny * float64(height)
}
