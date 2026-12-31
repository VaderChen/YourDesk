//go:build !ios

package ui

import (
	"math"
	"sync/atomic"
	"time"

	"github.com/hajimehoshi/ebiten/v2/internal/atlas"
	"github.com/hajimehoshi/ebiten/v2/internal/glfw"
	"github.com/hajimehoshi/ebiten/v2/internal/graphics"
	"github.com/hajimehoshi/ebiten/v2/internal/thread"
)

// 本檔是 YourDesk 對主迴圈的修改，減少每一輪在執行緒之間往返的次數，並讓休眠可以提早結束。

const (
	// 沒有改動中間畫布就不再繪製與送顯。上游會多畫 3 次；檢視端自行記錄是否需要重畫，多出的繪製沒有內容。
	maxSkipCount = 1
	// 視窗尺寸改變後仍繪製一次。
	resizedSkipCount = -1
)

// SetEventWait 見 ebiten.SetEventWait。
func (u *UserInterface) SetEventWait(d time.Duration) {
	u.eventWait.Store(int64(d))
}

var sleepInterrupt atomic.Pointer[<-chan struct{}]

// SetSleepInterrupt 見 ebiten.SetSleepInterrupt。
func SetSleepInterrupt(ch <-chan struct{}) {
	sleepInterrupt.Store(&ch)
}

// sleep 取代主迴圈的 time.Sleep。
func sleep(d time.Duration) {
	ch := sleepInterrupt.Load()
	if ch == nil {
		time.Sleep(d)
		return
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-*ch:
	case <-timer.C:
	}
}

// roundState 是一輪開始時在主執行緒一次取得的狀態。上游每次查詢都要與主執行緒往返，每輪要喚醒兩條執行緒數次。
// 之後只要有任何工作在主執行緒執行，就可能改變這些狀態，因此立即作廢，改回逐項查詢。
type roundState struct {
	focused       bool
	monitor       *Monitor
	width, height int
	input         bool // 已更新輸入狀態，當時的版面如下。
	layout        [3]float64
}

// roundThread 在主執行緒執行任何工作後作廢 roundState。
type roundThread struct {
	thread.Thread
	u *UserInterface
}

func (t roundThread) Call(f func()) {
	t.Thread.Call(func() {
		defer t.u.round.Store(nil)
		f()
	})
}

func (t roundThread) CallAsync(f func()) {
	t.Thread.CallAsync(func() {
		defer t.u.round.Store(nil)
		f()
	})
}

func (u *UserInterface) wrapMainThread(t thread.Thread) thread.Thread {
	return roundThread{t, u}
}

// callRound 在主執行緒執行每輪開頭的 f，再取得 roundState；f 失敗時傳回 nil。
func (u *UserInterface) callRound(f func() *Monitor) {
	t := u.mainThread
	if w, ok := t.(roundThread); ok {
		t = w.Thread
	}
	t.Call(func() {
		u.round.Store(nil)
		m := f()
		if m == nil || u.isTerminated() {
			return
		}
		a, err := u.window.GetAttrib(glfw.Focused)
		if err != nil {
			return
		}
		r := &roundState{focused: a == glfw.True, monitor: m, width: u.origWindowWidthInDIP, height: u.origWindowHeightInDIP}
		// 還原游標位置須使用這一輪的版面，由原本的流程處理。
		if math.IsNaN(u.savedCursorX) || math.IsNaN(u.savedCursorY) {
			r.layout[0], r.layout[1], r.layout[2] = u.context.screenScaleAndOffsets()
			r.input = u.updateInputStateForFrameImpl() == nil
		}
		u.round.Store(r)
	})
}

// inputUpdated 回報這一輪開頭取得的輸入狀態是否仍然適用；游標位置取決於版面。
func (u *UserInterface) inputUpdated() bool {
	r := u.round.Load()
	if r == nil || !r.input {
		return false
	}
	var layout [3]float64
	layout[0], layout[1], layout[2] = u.context.screenScaleAndOffsets()
	return layout == r.layout
}

// WriteSurface 見 ebiten.Image.WriteSurface。
func (i *Image) WriteSurface(surface uintptr, release func()) bool {
	if i.imageType != atlas.ImageTypeUnmanaged {
		return false
	}
	s := graphics.OpenSurface(surface, i.width, i.height, release)
	if s == nil {
		return false
	}
	if i.modifyCallback != nil {
		i.modifyCallback()
	}
	i.flushBufferIfNeeded()
	i.mipmap.WriteSurface(s)
	return true
}
