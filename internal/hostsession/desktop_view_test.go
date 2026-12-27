package hostsession

import (
	"image"
	"sync/atomic"
	"testing"
	"time"

	"yourdesk/internal/agentvideo"
	"yourdesk/internal/input"
	"yourdesk/internal/p2p"
)

// threeDisplays 並排三個螢幕。
type threeDisplays struct {
	noiseScreen
	count atomic.Int32
}

func (d *threeDisplays) Count() int { return int(d.count.Load()) }
func (*threeDisplays) Bounds(index int) image.Rectangle {
	return image.Rect(0, 0, 100, 100).Add(image.Pt(index*100, 0))
}

func newViewTest(options Options) (*desktopView, *threeDisplays, *pressedController) {
	view, screens, controller := newDesktopView(options), &threeDisplays{}, &pressedController{held: map[string]bool{}}
	screens.count.Store(3)
	view.input.native = func(image.Rectangle) input.Controller { return controller }
	return view, screens, controller
}

func selectDisplay(index int, request uint64) p2p.Control {
	return p2p.Control{Type: "display-select", Display: &index, DisplayRequest: request}
}

func TestDesktopViewSwitchesDisplay(t *testing.T) {
	view, screens, controller := newViewTest(Options{})
	next := func() viewedDisplay { return view.next(screens, time.Now()) }
	first := next()
	if first.index != 0 || first.count != 3 || !first.changed {
		t.Fatalf("第一次為 %+v", first)
	}
	if again := next(); again.changed || again.answer || again.epoch != first.epoch {
		t.Fatalf("沒有變動卻回報 %+v", again)
	}
	press := func(down bool, display int, viewID uint64) {
		view.handle(p2p.Control{Type: "button", Button: 1, Down: down, Display: &display, ViewID: viewID})
	}
	press(true, 0, 0)
	if !controller.held["button 1"] {
		t.Fatal("沒有按下")
	}
	// 連續要求時以最後一個為準，切換後放開原螢幕按住的按鈕。
	view.handle(selectDisplay(1, 7))
	view.handle(selectDisplay(2, 8))
	if got := next(); got.index != 2 || got.request != 8 || !got.answer || !got.changed || got.epoch == first.epoch {
		t.Fatalf("切換後為 %+v", got)
	}
	if len(controller.held) != 0 || view.input.bounds != screens.Bounds(2) {
		t.Fatalf("切換後仍按住 %v，範圍 %v", controller.held, view.input.bounds)
	}
	press(true, 0, 0) // 由原螢幕的畫面送出。
	press(true, 2, 5) // 由另一個視野的畫面送出。
	if len(controller.held) != 0 {
		t.Fatalf("舊畫面的輸入落到新螢幕：%v", controller.held)
	}
	// 無效的要求也要回覆，連線端才不會一直等待。
	view.handle(selectDisplay(9, 9))
	if got := next(); got.index != 2 || got.request != 9 || !got.answer || got.changed {
		t.Fatalf("無效的要求後為 %+v", got)
	}
	view.handle(p2p.Control{Type: "display-next", DisplayRequest: 10})
	if got := next(); got.index != 0 || got.request != 10 {
		t.Fatalf("切換到下一個後為 %+v", got)
	}
	// 螢幕全部消失時不接受輸入。
	screens.count.Store(0)
	if got := next(); got.count != 0 || !got.changed {
		t.Fatalf("沒有螢幕時為 %+v", got)
	}
}

func TestDesktopViewLimitsAndConfigures(t *testing.T) {
	view, screens, controller := newViewTest(Options{PrimaryDisplayOnly: true})
	if _, err := view.configure(t.Context(), screens, agentvideo.Request{}); err != nil {
		t.Fatal(err)
	}
	view.handle(selectDisplay(1, 1))
	shown := view.next(screens, time.Now())
	if shown.index != 0 || shown.count != 1 {
		t.Fatalf("只允許主螢幕時為 %+v", shown)
	}
	view.handle(p2p.Control{Type: "button", Button: 1, Down: true, ViewID: shown.view.ViewID})
	state, err := view.configure(t.Context(), screens, agentvideo.Request{Mode: "paused"})
	if err != nil || state.ViewID != shown.view.ViewID+1 || !view.paused() || view.shows(state.ViewID) {
		t.Fatalf("暫停後為 %+v %v", state, err)
	}
	if len(controller.held) != 0 || view.epoch.Load() == shown.epoch {
		t.Errorf("變更視野後仍按住 %v，或沿用原本的世代", controller.held)
	}
	stopped := false
	view.close(func() { stopped = true })
	if !stopped {
		t.Error("沒有停止擷取")
	}
}

func TestPictureRecoveryCoalescesRequests(t *testing.T) {
	var r pictureRecovery
	now := time.Now()
	if !r.request(now) || r.request(now.Add(500*time.Millisecond)) || r.lost.Load() != 1 || !r.capture.Load() {
		t.Error("一秒內的要求沒有合併")
	}
	if !r.request(now.Add(1100*time.Millisecond)) || r.lost.Load() != 2 {
		t.Error("一秒後的要求被略過")
	}
}
