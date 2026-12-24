package main

import (
	"image"
	"testing"
	"time"
)

func TestRedrawGateSkipsOnlyUnchangedFrames(t *testing.T) {
	const tick = time.Second / 60
	now := time.Unix(1000, 0)
	var gate redrawGate
	base := redrawState{visible: true, view: image.Pt(1280, 720), frame: image.Pt(1920, 1080)}
	count := func(state redrawState, frames int) (drawn int) {
		for range frames {
			now = now.Add(tick)
			if gate.needed(now, state, false) {
				drawn++
			}
		}
		return drawn
	}
	settle := int(redrawSettle / tick)
	if got := count(base, settle); got != settle {
		t.Fatalf("啟動後應持續重畫到穩定：%d／%d", got, settle)
	}
	count(base, 2)
	if got := count(base, 180); got < 2 || got > 4 {
		t.Fatalf("靜止 3 秒應只有定期重畫：%d", got)
	}
	// 新影格不等待定期重畫。
	if now = now.Add(tick); !gate.needed(now, base, true) {
		t.Fatal("新影格被略過")
	}
	for name, change := range map[string]func(*redrawState){
		"模式":     func(s *redrawState) { s.mode = viewOriginal },
		"符合視窗":   func(s *redrawState) { s.fit = !s.fit },
		"全螢幕":    func(s *redrawState) { s.fullscreen = !s.fullscreen },
		"標題列":    func(s *redrawState) { s.toolbar += 52 },
		"視窗尺寸":   func(s *redrawState) { s.view.X -= 100 },
		"影像尺寸":   func(s *redrawState) { s.frame.Y -= 100 },
		"畫面增強":   func(s *redrawState) { s.enhancement = !s.enhancement },
		"超解析度模型": func(s *redrawState) { s.superResolution++ },
	} {
		count(base, settle+2)
		next := base
		change(&next)
		// 縮圖器在尺寸穩定 150 ms 後才切換，重畫必須涵蓋這段時間。
		if got := count(next, settle); got != settle {
			t.Fatalf("%s改變後重畫 %d／%d 次", name, got, settle)
		}
	}
	count(base, settle+2)
	animated := base
	animated.animated = true
	if got := count(animated, 180); got != 180 {
		t.Fatalf("動畫期間略過了 %d 次", 180-got)
	}
	// 動畫結束後，最後的靜止畫面仍須重畫。
	if got := count(base, settle); got != settle {
		t.Fatalf("動畫結束後重畫 %d／%d 次", got, settle)
	}
}

// 新影格、尺寸與裁切狀態須能傳到判斷條件。
func TestGameReportsRedrawConditions(t *testing.T) {
	g := &game{viewWidth: 640, viewHeight: 480, agentHeadless: true}
	now := time.Unix(1000, 0)
	idle := func() {
		g.redrawNeeded(now)
		now = now.Add(redrawSettle)
		g.redrawNeeded(now)
		if now = now.Add(time.Millisecond); g.redrawNeeded(now) {
			t.Helper()
			t.Fatal("沒有變化仍重畫")
		}
	}
	idle()
	g.frame, g.dirty = image.NewRGBA(image.Rect(0, 0, 8, 8)), true
	if !g.redrawNeeded(now) {
		t.Fatal("新影格被略過")
	}
	g.dirty = false
	idle()
	g.crop.editing, g.crop.size = true, image.Pt(8, 8)
	if !g.redrawNeeded(now) {
		t.Fatal("裁切框沒有繪製")
	}
}

func TestHiddenWindowSkipsDrawingButFollowsFrames(t *testing.T) {
	frame := image.NewRGBA(image.Rect(0, 0, 8, 8))
	g := &game{uiEvents: true, displayKnown: true, displayCount: 2}
	arrive := func(display int, view uint64) {
		g.frame, g.frameDisplay, g.frameViewID, g.dirty = frame, display, view, true
	}
	// 引擎在第一次繪製後才顯示視窗；這一次若被略過，視窗會以空白內容出現。
	if g.followWhileHidden(false) {
		t.Fatal("視窗顯示前的第一次繪製被略過")
	}
	g.redraw.started = true
	if !g.followWhileHidden(false) || g.firstPresented {
		t.Fatal("看不到視窗時仍在繪製，或尚無影格就回報完成")
	}
	// 用戶端以第一個影格判斷連線完成。
	arrive(0, 0)
	if !g.followWhileHidden(false) || !g.firstPresented {
		t.Fatal("看不到視窗時沒有回報第一個影格")
	}
	// 背景操作切換螢幕與裁切範圍後，輸入必須恢復可用。
	g.display, g.agentViewID = 1, 7
	if g.displayInputReady() {
		t.Fatal("新螢幕的影格到達前不應接受輸入")
	}
	arrive(1, 7)
	g.followWhileHidden(false)
	if !g.displayInputReady() {
		t.Fatal("看不到視窗時切換螢幕後，輸入一直無法使用")
	}
	// 自動調校以新影格數計算 FPS；同一影格不得重複計算。
	g.followWhileHidden(false)
	if got := g.presentedFrames.Load(); got != 2 {
		t.Fatalf("看不到期間的影格數：%d，應為 2", got)
	}
	// 恢復可見後，看不到期間收到的影格必須重新上傳並立即重畫。
	if g.followWhileHidden(true) || !g.dirty {
		t.Fatal("恢復可見後沒有補上最新影格")
	}
	g.dirty = false
	if g.followWhileHidden(true) || g.dirty {
		t.Fatal("沒有新影格卻重複上傳")
	}
}

func TestRedrawGateRepaintsWhenVisibleAgain(t *testing.T) {
	const tick = time.Second / 60
	now := time.Unix(1000, 0)
	g := &game{}
	g.redraw.started = true
	state := redrawState{visible: true, view: image.Pt(1280, 720)}
	for range int(redrawSettle/tick) + 2 {
		now = now.Add(tick)
		g.redraw.needed(now, state, false)
	}
	if g.redraw.needed(now.Add(tick), state, false) {
		t.Fatal("靜止畫面沒有略過")
	}
	// 即使只遮住一輪，恢復後也須重畫，不等定期重畫。
	g.followWhileHidden(false)
	if !g.redraw.needed(now.Add(2*tick), state, false) {
		t.Fatal("短暫遮住後沒有重畫")
	}
}
