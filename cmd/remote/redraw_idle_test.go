//go:build darwin && cgo

package main

import (
	"image"
	"sync"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2"

	"yourdesk/internal/rawkey"
)

// idleGame 傳回已靜止、可以等待系統事件的檢視端，以及目前時間。
func idleGame(t *testing.T) (*game, time.Time) {
	t.Helper()
	takeLocalInput()
	now := time.Now()
	g := &game{ml: newMLWorker(), rawHeld: map[int]rawkey.Event{}, lastButtons: map[ebiten.MouseButton]bool{}, lastKeys: map[ebiten.Key]bool{}}
	g.redraw = redrawGate{started: true, confirmed: true, drawn: now, changed: now.Add(-time.Minute), arrived: make(chan struct{}, 1)}
	if d := g.idleWait(now); d != idleRound {
		t.Fatalf("畫面靜止又沒有操作時應等待 %v，得到 %v", idleRound, d)
	}
	return g, now
}

func TestIdleWaitStopsForWorkThatNeedsPolling(t *testing.T) {
	for name, set := range map[string]func(*game, time.Time){
		"尚未第一次繪製": func(g *game, _ time.Time) { g.redraw.started = false },
		"重新連線中":   func(g *game, _ time.Time) { g.disconnected, g.reconnect = true, &viewerReconnect{running: true} },
		"裁切":      func(g *game, _ time.Time) { g.crop.editing = true },
		"還原偏好設定":  func(g *game, _ time.Time) { g.restorePreferences = true },
		"全螢幕按鍵":   func(g *game, _ time.Time) { g.suppressFullscreenKey = true },
		"背景操作期限":  func(g *game, now time.Time) { g.agentDeadline = now.Add(time.Second) },
		"剛執行背景操作": func(g *game, now time.Time) { g.agentUsedAt = now },
		"按住的原始按鍵": func(g *game, _ time.Time) { g.rawHeld[1] = rawkey.Event{} },
		"按住滑鼠":    func(g *game, _ time.Time) { g.lastButtons[ebiten.MouseButtonLeft] = true },
		"按住按鍵":    func(g *game, _ time.Time) { g.lastKeys[ebiten.KeyA] = true },
		"切換螢幕":    func(g *game, _ time.Time) { g.displayPending = true },
		"切換裁切範圍":  func(g *game, _ time.Time) { g.agentViewChanging = true },
		"超解析運算":   func(g *game, _ time.Time) { g.ml.sequence++ },
		"動畫":      func(g *game, _ time.Time) { g.redraw.last.animated = true },
		"畫面設定剛改變": func(g *game, now time.Time) { g.redraw.changed = now },
		"新影格尚未補畫": func(g *game, _ time.Time) { g.redraw.confirmed = false },
	} {
		g, now := idleGame(t)
		if set(g, now); g.idleWait(now) != 0 {
			t.Errorf("%s：仍在等待系統事件", name)
		}
	}
}

func TestIdleWaitAfterDisconnectWithoutReconnect(t *testing.T) {
	g, now := idleGame(t)
	g.disconnected, g.reconnect = true, &viewerReconnect{}
	if g.idleWait(now) != idleRound {
		t.Fatal("連線已結束、只剩視窗時仍持續輪詢")
	}
}

func TestIdleWaitResumesAfterInput(t *testing.T) {
	g, now := idleGame(t)
	g.lastButtons[ebiten.MouseButtonLeft] = true
	g.idleWait(now)
	g.lastButtons[ebiten.MouseButtonLeft] = false
	g.redraw.drawn = now.Add(idleAfter)
	if g.idleWait(now.Add(idleAfter-time.Millisecond)) != 0 {
		t.Fatal("剛放開滑鼠就開始等待")
	}
	if g.idleWait(now.Add(idleAfter)) == 0 {
		t.Fatal("操作結束後沒有恢復等待")
	}
}

func TestIdleWaitKeepsHeartbeatAndSkipsPlayback(t *testing.T) {
	g, now := idleGame(t)
	// 定期重畫不可被等待延後。
	g.redraw.drawn = now.Add(-redrawHeartbeat + 120*time.Millisecond)
	if d := g.idleWait(now); d != 120*time.Millisecond {
		t.Fatalf("距離定期重畫 120 ms，卻等待 %v", d)
	}
	// 看不到視窗時沒有重畫；影格仍陸續到達就不等待。
	g.redraw.confirmed = false
	g.frame, g.dirty = image.NewRGBA(image.Rect(0, 0, 8, 8)), true
	g.followWhileHidden(false)
	now = time.Now()
	if g.idleWait(now) != 0 {
		t.Fatal("看不到視窗但影格仍陸續到達時，不應等待")
	}
	if d := g.idleWait(now.Add(redrawConfirm)); d != idleRound {
		t.Fatalf("看不到視窗又沒有新影格時應等待 %v，得到 %v", idleRound, d)
	}
}

// 影格可能在決定等待的同時到達；漏掉就會晚半秒才顯示。
func TestFrameArrivalNeverMissesTheWait(t *testing.T) {
	defer func(old func()) { wakeEventWait = old }(wakeEventWait)
	defer ebiten.SetTPS(ebiten.DefaultTPS)
	defer setEventWait(0)
	var wakes int
	wakeEventWait = func() { wakes++ }
	g, _ := idleGame(t)
	woken := 0
	for i := range 20000 {
		g.redraw.drawn, wakes = time.Now(), 0
		start := make(chan struct{})
		var done sync.WaitGroup
		done.Go(func() { <-start; g.frameArrived() })
		if i%16 != 1 { // 電腦忙碌時隨機交錯可能只出現一種順序，因此固定包含「影格先到」與「先開始等待」。
			close(start)
		}
		if i%16 == 0 {
			done.Wait()
		}
		for range i % 64 { // 其餘讓兩邊的先後隨機交錯。
			g.redraw.idle.Load()
		}
		g.scheduleRound(time.Now())
		waiting := ebiten.TPS() == ebiten.SyncWithFPS
		if i%16 == 1 {
			close(start)
		}
		done.Wait()
		if waiting && wakes == 0 {
			t.Fatalf("第 %d 次：影格到達後仍在等待", i)
		}
		if wakes > 0 {
			woken++
		}
		select {
		case <-g.redraw.arrived:
		default:
		}
		g.redraw.idle.Store(false)
	}
	if woken == 0 || woken == 20000 {
		t.Fatalf("沒有測到兩種先後順序：喚醒 %d 次", woken)
	}
}
