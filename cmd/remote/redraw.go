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
	// 系統偶爾無法及時提供畫面緩衝，該次繪製就不會顯示；之後沒有新影格時再畫一次。
	redrawConfirm = 100 * time.Millisecond
	// 不需要重畫時每一輪的時間，與螢幕同步時相近，Update 維持每秒 60 次。
	redrawRound = time.Second / 60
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
	animated        bool // 補幀、裁切與全螢幕動畫自行隨時間變化。
}

type redrawGate struct {
	last           redrawState
	changed, drawn time.Time
	started        bool          // 已執行過第一次繪製。
	hidden         bool          // 本輪看不到視窗，不繪製。
	stale          bool          // 看不到期間收過新影格，恢復後須重新上傳。
	wanted         bool          // 本輪需要重畫；引擎在每次改動後另外要求的 3 次繪製則略過。
	confirmed      bool          // 最近的內容已補畫過。
	size           image.Point   // 最近一次繪製的最終畫布尺寸。
	round          time.Time     // 上一輪結束的時間。
	arrived        chan struct{} // 有新影格；未設定時只依時間執行。
}

func (r *redrawGate) needed(now time.Time, state redrawState, dirty bool) bool {
	if state != r.last || r.changed.IsZero() {
		r.last, r.changed = state, now
	}
	switch {
	case dirty || state.animated || now.Sub(r.changed) < redrawSettle:
		r.confirmed = false
	case !r.confirmed && now.Sub(r.drawn) >= redrawConfirm, now.Sub(r.drawn) >= redrawHeartbeat:
		r.confirmed = true
	default:
		return false
	}
	r.drawn = now
	return true
}

// wait 等到新影格抵達或這一輪的時間用完。新影格不必等到下一輪才繪製。
func (r *redrawGate) wait() (arrived bool) {
	remaining := redrawRound - time.Since(r.round)
	if remaining <= 0 {
		return false
	}
	timer := time.NewTimer(remaining)
	defer timer.Stop()
	select {
	case <-r.arrived:
		return true
	case <-timer.C:
		return false
	}
}

// frameArrived 在設定 dirty 後呼叫。
func (g *game) frameArrived() {
	select {
	case g.redraw.arrived <- struct{}{}:
	default:
	}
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
		animated: viewerInterpolation.Load() || g.crop.visible() || nativeFullscreenTransitioning(),
	}, dirty || g.ml != nil && g.ml.busy())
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
	if r.hidden {
		g.textureFollows = false // 睡眠或重設顯示卡可能使貼圖失效，恢復後整張重傳。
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
// 每次改動後引擎會連續繪製 4 次，遠端每秒更新 15 次以上就不會停；後 3 次內容相同，由 DrawFinalScreen 略過。
// 沒有繪製就不會等待螢幕同步，因此在這裡等待。
// 其他平台由引擎每次清除中間畫布，視為已改動。
func (g *game) Draw(offscreen *ebiten.Image) {
	if g.followWhileHidden(nativeWindowVisible()) {
		return
	}
	if !skipsUnchangedFrames {
		return
	}
	r := &g.redraw
	r.wanted = g.redrawNeeded(time.Now())
	for !r.wanted && r.wait() { // 通知可能屬於已經畫過或內容相同的影格。
		r.wanted = g.redrawNeeded(time.Now())
	}
	r.round = time.Now()
	if r.wanted {
		offscreen.Set(0, 0, color.Black)
	}
}

// repeated 回報這次繪製的內容是否與畫面上的相同。引擎在畫布尺寸改變時會自行要求重畫，不可略過。
func (r *redrawGate) repeated(size image.Point) bool {
	if skipsUnchangedFrames && r.started && !r.wanted && size == r.size {
		return true
	}
	r.size = size
	return false
}
