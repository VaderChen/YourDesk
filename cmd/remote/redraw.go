package main

import (
	"image"
	"image/color"
	"runtime"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
)

const (
	// 尺寸或模式改變後持續重畫的時間；縮圖器在尺寸穩定 150 ms 後才切換高品質縮圖。
	redrawSettle = 500 * time.Millisecond
	// 沒有任何變化時仍定期重畫，避免未列入的狀態讓畫面長時間停在舊內容。
	redrawHeartbeat = time.Second
)

// skipsUnchangedFrames 限定已在實機驗證的平台；其他平台維持每次螢幕更新都重畫。
const skipsUnchangedFrames = runtime.GOOS == "darwin"

// redrawState 是影格內容以外、會改變畫面的狀態。
type redrawState struct {
	visible         bool
	mode            viewMode
	fit, fullscreen bool
	toolbar         int
	view, frame     image.Point
	enhancement     bool
	superResolution int32
	animated        bool // 補幀、Core ML、裁切與全螢幕動畫自行隨時間變化。
}

type redrawGate struct {
	last           redrawState
	changed, drawn time.Time
	started        bool // 已執行過第一次繪製。
	hidden         bool // 本輪看不到視窗，不繪製。
	stale          bool // 看不到期間收過新影格，恢復後須重新上傳。
}

func (r *redrawGate) needed(now time.Time, state redrawState, dirty bool) bool {
	if state != r.last || r.changed.IsZero() {
		r.last, r.changed = state, now
	}
	if !dirty && !state.animated && now.Sub(r.changed) >= redrawSettle && now.Sub(r.drawn) < redrawHeartbeat {
		return false
	}
	r.drawn = now
	return true
}

func (g *game) redrawNeeded(now time.Time) bool {
	g.mu.RLock()
	dirty := g.dirty
	var frame image.Point
	if g.frame != nil {
		frame = g.frame.Bounds().Size()
	}
	g.mu.RUnlock()
	return g.redraw.needed(now, redrawState{
		visible: nativeWindowVisible(), mode: g.mode, fit: viewerFitWindow.Load(), fullscreen: g.isFullscreen(), toolbar: g.toolbarHeight(),
		view: image.Pt(g.viewWidth, g.viewHeight), frame: frame,
		enhancement: g.enhancementEnabled, superResolution: g.superResolution,
		animated: viewerInterpolation.Load() || g.enhancementEnabled && g.superResolution > 0 || g.crop.visible() || nativeFullscreenTransitioning(),
	}, dirty)
}

// followWhileHidden 回報本輪是否因看不到視窗而不繪製。
// 視窗正在開啟、縮到 Dock 或正在還原時，系統不會提供畫面緩衝，引擎每次繪製都等到逾時，
// 每一輪約兩秒；主執行緒在期間無法處理事件，視窗也就晚數秒才出現。
// 被其他視窗完全遮住時仍有緩衝，略過只是省下看不到的繪製。
// 第一次繪製發生在引擎顯示視窗之前，仍須執行，避免視窗以空白內容出現。
//
// 略過的只有繪圖。背景操作的輸入檢查、串流自動調校的 FPS 與用戶端的連線完成判斷，
// 都依賴原本在繪製時更新的狀態，因此仍要跟上最新影格。
func (g *game) followWhileHidden(visible bool) bool {
	r := &g.redraw
	r.hidden = r.started && !visible
	g.mu.Lock()
	ready := g.frame != nil
	fresh := r.hidden && ready && g.dirty
	if fresh {
		g.displayedDisplay, g.displayedViewID = g.frameDisplay, g.frameViewID
		g.dirty, r.stale = false, true
	} else if !r.hidden && r.stale {
		g.dirty, r.stale = ready, false
	}
	g.mu.Unlock()
	if !r.hidden {
		return false
	}
	r.last.visible = false // 恢復可見時視為狀態改變，立即重畫。
	if fresh {
		g.renderedFrames.Add(1)
		g.presentedFrames.Add(1)
	}
	if ready {
		g.announceFirstFrame()
	}
	return true
}

// Draw 不在中間畫布繪製影像，避免先畫到中間畫布再被引擎縮放一次；實際內容由 DrawFinalScreen 繪製。
// 引擎以中間畫布是否改動判斷能否略過整次繪製與送顯，因此只在需要重畫時改動一個像素。
// 其他平台由引擎每次清除中間畫布，視為已改動。
func (g *game) Draw(offscreen *ebiten.Image) {
	if g.followWhileHidden(nativeWindowVisible()) {
		return
	}
	if skipsUnchangedFrames && g.redrawNeeded(time.Now()) {
		offscreen.Set(0, 0, color.Black)
	}
}
