//go:build !ios

package ui

import (
	stdcontext "context"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2/internal/atlas"
	"github.com/hajimehoshi/ebiten/v2/internal/graphicsdriver"
	"github.com/hajimehoshi/ebiten/v2/internal/thread"
)

// 休眠須能提早結束；沒有通知時仍休眠指定的時間，否則主迴圈會持續占用處理器。
func TestSleepEndsEarlyOnlyWhenNotified(t *testing.T) {
	defer sleepInterrupt.Store(nil)
	for _, interruptible := range []bool{false, true} {
		if interruptible {
			SetSleepInterrupt(make(chan struct{}))
		}
		if start := time.Now(); true {
			sleep(30 * time.Millisecond)
			if d := time.Since(start); d < 30*time.Millisecond {
				t.Errorf("可打斷=%v：沒有通知卻只休眠 %v", interruptible, d)
			}
		}
	}
	ch := make(chan struct{}, 1)
	SetSleepInterrupt(ch)
	time.AfterFunc(20*time.Millisecond, func() { ch <- struct{}{} })
	start := time.Now()
	sleep(10 * time.Second)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("收到通知後仍休眠 %v", d)
	}
	select { // 沒有被取走時先清空，避免測試停住。
	case <-ch:
	default:
	}
	ch <- struct{}{} // 休眠前就收到的通知也不可漏掉。
	start = time.Now()
	sleep(10 * time.Second)
	if d := time.Since(start); d > 5*time.Second || len(ch) != 0 {
		t.Errorf("先前的通知沒有結束休眠：%v", d)
	}
}

// 主執行緒執行任何工作後，這一輪開頭取得的狀態就可能過時，不可沿用。
func TestRoundStateIsDroppedAfterMainThreadWork(t *testing.T) {
	u := &UserInterface{}
	main := thread.NewOSThread()
	u.mainThread = u.wrapMainThread(main)
	ctx, cancel := stdcontext.WithCancel(stdcontext.Background())
	defer cancel()
	go func() { _ = main.Loop(ctx) }()
	for name, run := range map[string]func(func()){"Call": u.mainThread.Call, "CallAsync": u.mainThread.CallAsync} {
		u.round.Store(&roundState{focused: true})
		seen := make(chan *roundState, 1)
		run(func() { seen <- u.round.Load() })
		if <-seen == nil {
			t.Errorf("%s：工作執行前就作廢，結束後可能又被寫回", name)
		}
		main.Call(func() {}) // 等前一項工作完全結束。
		if u.round.Load() != nil {
			t.Errorf("%s：仍沿用舊的狀態", name)
		}
	}
	u.callRound(func() *Monitor { return nil }) // 失敗時沒有狀態可用，也不可留下上一輪的。
	if u.round.Load() != nil {
		t.Error("取得失敗後仍有狀態")
	}
}

type skipGame struct {
	Game
	drawn int
	touch *Image // 不是 nil 時，視為這一輪改動了中間畫布。
}

func (g *skipGame) NewOffscreenImage(w, h int) *Image {
	return &Image{width: w, height: h, imageType: atlas.ImageTypeRegular}
}
func (g *skipGame) NewScreenImage(w, h int) *Image {
	return &Image{width: w, height: h, imageType: atlas.ImageTypeScreen}
}
func (g *skipGame) Layout(w, h float64) (float64, float64) { return w, h }
func (g *skipGame) DrawOffscreen() error {
	if g.touch != nil {
		g.touch.modifyCallback()
	}
	return nil
}
func (g *skipGame) DrawFinalScreen(_, _, _ float64) { g.drawn++ }

type skipGraphics struct{ graphicsdriver.Graphics }

func (skipGraphics) NeedsClearingScreen() bool { return false }

// 中間畫布沒有改動就不送顯；視窗尺寸改變後，即使沒有改動也要送顯一次，否則會停在舊尺寸的內容。
func TestDrawsOnlyWhenModifiedOrResized(t *testing.T) {
	g := &skipGame{}
	c := newContext(g)
	u := &UserInterface{}
	u.isScreenClearedEveryFrame.Store(false)
	for i, step := range []struct {
		width  float64
		modify bool
		want   bool
	}{
		{640, false, true}, {640, false, false}, {640, true, true}, {640, false, false}, {640, false, false},
		{800, false, true}, {800, false, false}, {640, true, true}, {640, false, false},
	} {
		c.layoutGame(step.width, 400, 2)
		if g.touch = nil; step.modify {
			g.touch = c.offscreen
		}
		before := g.drawn
		swap, err := c.drawGame(skipGraphics{}, u, false)
		if err != nil {
			t.Fatal(err)
		}
		if drew := g.drawn > before; drew != step.want || swap != step.want {
			t.Errorf("第 %d 步：繪製 %v、送顯 %v，應為 %v", i+1, drew, swap, step.want)
		}
	}
}
