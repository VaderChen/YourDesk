package hostsession

import (
	"context"
	"fmt"
	"image"
	"sync"
	"sync/atomic"
	"time"

	"yourdesk/internal/agentvideo"
	"yourdesk/internal/desktop"
	"yourdesk/internal/p2p"
)

// desktopView 是連線端正在觀看與控制的範圍。輸入、AI 指令與擷取由不同的工作者執行，
// 以同一把鎖保護，輸入才不會落到剛切換的螢幕。
type desktopView struct {
	mu       sync.Mutex
	selected int
	limit    int // 可觀看的螢幕數；0 表示不限制。
	agent    *agentVideo
	input    *remoteInput
	epoch    atomic.Uint64    // 觀看範圍每次改變就增加，舊世代的影格不再送出。
	requests chan p2p.Control // 尚未處理的切換要求，最多一個。

	// 以下只由擷取階段使用。
	watched watchedDisplay
	count   int
	request uint64
}

// viewedDisplay 是一次擷取採用的範圍。
type viewedDisplay struct {
	index, count int
	request      uint64 // 最近處理的切換要求，回報時附上。
	view         agentvideo.State
	epoch        uint64
	changed      bool
	answer       bool // 有切換要求等待回覆，須立即回報螢幕狀態。
}

func newDesktopView(options Options) *desktopView {
	v := &desktopView{selected: options.Display, agent: newAgentVideo(), input: newRemoteInput(), requests: make(chan p2p.Control, 1), count: -1}
	if options.PrimaryDisplayOnly {
		v.limit = 1
	}
	return v
}

func (v *desktopView) displays(capturer desktop.LiveCapturer) int {
	count := capturer.Count()
	if v.limit > 0 {
		count = min(count, v.limit)
	}
	return count
}

// handle 處理連線端的切換要求與輸入。
func (v *desktopView) handle(c p2p.Control) {
	if c.Type == "display-next" || c.Type == "display-select" {
		// 以最新的要求為準；較舊的尚未處理就不再需要。
		select {
		case <-v.requests:
		default:
		}
		select {
		case v.requests <- c:
		default:
		}
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if c.Type == "raw-key-reset" {
		v.input.releaseRaw()
		return
	}
	// 舊畫面送出的輸入不可落到剛切換的新螢幕。
	if (c.Type == "move" || c.Type == "button") && c.ViewID != v.agent.view.ViewID {
		return
	}
	if c.Display == nil || *c.Display == v.selected {
		v.input.handle(c)
	}
}

func (v *desktopView) releaseInput() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.input.release()
}

// next 處理切換要求與螢幕增減，傳回這次要擷取的範圍；每張影格擷取前呼叫。
func (v *desktopView) next(capturer desktop.LiveCapturer, now time.Time) viewedDisplay {
	count := v.displays(capturer)
	id := func(index int) string { return desktop.DisplayID(capturer, index) }
	v.mu.Lock()
	defer v.mu.Unlock()
	before, answer := v.selected, false
	v.selected = v.watched.follow(v.selected, count, id, now)
	followed := v.selected
	select {
	case request := <-v.requests:
		v.request, answer = request.DisplayRequest, true
		if request.Type == "display-next" {
			if count > 1 {
				v.selected = (v.selected + 1) % count
			}
		} else if request.Display != nil && *request.Display >= 0 && *request.Display < count {
			v.selected = *request.Display
		}
	default:
	}
	if v.selected != followed {
		v.watched.choose(id(v.selected))
	}
	bounds := v.agent.view.Region.Bounds(capturer.Bounds(v.selected))
	changed := followed != before || v.selected != followed || bounds != v.input.bounds || count != v.count
	if changed {
		v.input.release()
		v.input.bounds, v.count = bounds, count
		v.epoch.Add(1)
	}
	return viewedDisplay{index: v.selected, count: count, request: v.request, view: v.agent.view, epoch: v.epoch.Load(), changed: changed, answer: answer}
}

// configure 套用 AI 指令要求的模式與範圍。
func (v *desktopView) configure(ctx context.Context, capturer desktop.LiveCapturer, request agentvideo.Request) (agentvideo.State, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return agentvideo.State{}, err
	}
	count := v.displays(capturer)
	if v.selected < 0 || v.selected >= count {
		return agentvideo.State{}, fmt.Errorf("目前沒有可擷取的螢幕")
	}
	v.input.release()
	view := &v.agent.view
	if request.Mode != "" {
		view.Mode = request.Mode
	}
	if request.FullScreen {
		view.Region = agentvideo.Full()
	}
	if request.Region != nil {
		view.Region = *request.Region
	}
	view.ViewID++
	view.Display, view.DisplayCount = v.selected, count
	v.input.bounds = view.Region.Bounds(capturer.Bounds(v.selected))
	v.epoch.Add(1)
	return *view, nil
}

// snapshot 一律向系統取得新畫面，不使用串流快取。
func (v *desktopView) snapshot(ctx context.Context, state agentvideo.State) (image.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.selected != state.Display || v.agent.view.ViewID != state.ViewID {
		return nil, fmt.Errorf("擷取期間視野已變更，請重試")
	}
	return (desktop.ScreenshotCapturer{}).Capture(state.Display)
}

func (v *desktopView) paused() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.agent.view.Mode == "paused"
}

// shows 表示仍在觀看這個視野。
func (v *desktopView) shows(viewID uint64) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.agent.view.Mode != "paused" && v.agent.view.ViewID == viewID
}

// close 放開所有輸入並執行 stop；等待進行中的 AI 指令結束後才開始，之後不會再使用擷取器。
func (v *desktopView) close(stop func()) {
	v.agent.gate.Lock()
	defer v.agent.gate.Unlock()
	v.mu.Lock()
	defer v.mu.Unlock()
	v.input.release()
	stop()
}
