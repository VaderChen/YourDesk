package main

import (
	"runtime"
	"time"
	"yourdesk/internal/p2p"
	"yourdesk/internal/rawkey"
)

// 控制通道與影像通道非同步；切換後只接收目標螢幕的完整影格。
// 該螢幕的影格若早於通知抵達就已略過，missed 為真，須主動要求補送：桌面靜止時不會再有其他影格。
func (g *game) receiveDisplays(c p2p.Control) (missed bool) {
	if c.Type != "displays" || c.Display == nil || c.DisplayCount < 0 {
		return false
	}
	selected := *c.Display
	if selected < 0 || (c.DisplayCount > 0 && selected >= c.DisplayCount) {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if c.DisplayRequest < g.displayRequest {
		return false
	}
	if !g.displayKnown || selected != g.display {
		g.displayPending = g.frame == nil || g.frameDisplay != selected
	}
	g.displayKnown, g.display, g.displayCount = true, selected, c.DisplayCount
	missed = g.skippedDisplay == selected+1
	if missed {
		g.skippedDisplay = 0
	}
	return missed
}

// skipDisplayFrame 判斷影格是否不屬於目前螢幕，呼叫端須持有 g.mu。新螢幕的完整影格
// 若早於切換通知抵達就會被略過；之後又收到相依影格時 missed 為真，須主動要求補送。
func (g *game) skipDisplayFrame(f p2p.Frame) (skip, missed bool) {
	if !g.displayKnown {
		return false, false
	}
	if f.Display != g.display {
		g.skippedDisplay = f.Display + 1
		return true, false
	}
	missed = g.displayPending && !f.Keyframe
	return missed, missed
}

func (g *game) nextDisplay()            { g.changeDisplay(-1) }
func (g *game) selectDisplay(index int) { g.changeDisplay(index) }

func (g *game) changeDisplay(index int) {
	if g.peer == nil || g.crop.blockInput() {
		return
	}
	g.mu.Lock()
	if !g.displayKnown || g.displayCount < 2 || g.displayPending || index >= g.displayCount || index == g.display {
		g.mu.Unlock()
		return
	}
	g.displayRequest++
	request := g.displayRequest
	previous := g.display
	kind := "display-select"
	if index < 0 {
		index = (g.display + 1) % g.displayCount
		kind = "display-next"
	}
	g.display = index
	g.displayPending = true
	g.mu.Unlock()
	if err := g.peer.SendControl(p2p.Control{Type: kind, Display: &index, DisplayRequest: request}); err != nil {
		g.mu.Lock()
		g.displayRequest--
		g.display = previous
		g.displayPending = false
		g.mu.Unlock()
	}
	// Host 在切換時會釋放按鍵，本機同步忘記舊狀態。
	clear(g.lastButtons)
	clear(g.lastKeys)
}

func (g *game) displayInputReady() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return !g.agentViewChanging && (g.agentViewID == 0 || g.displayedViewID == g.agentViewID) && (!g.displayKnown || (!g.displayPending && g.displayCount > 0 && g.displayedDisplay == g.display))
}

func (g *game) sendControl(c p2p.Control) error {
	down := c.Down
	if c.RawKey != nil {
		down = c.RawKey.Down
	}
	g.mu.RLock()
	width, height := g.width, g.height
	g.mu.RUnlock()
	g.idleClose.Input(time.Now(), c.Type, c.X*float64(width), c.Y*float64(height), down)
	c.Platform = runtime.GOOS
	c.DisableMapping = c.DisableMapping || g.disableKeyMapping
	if c.RawKey != nil {
		copy := *c.RawKey
		copy.DisableMapping = copy.DisableMapping || g.disableKeyMapping
		c.RawKey = &copy
	}
	g.mu.RLock()
	selected, known := g.displayedDisplay, g.displayKnown
	c.ViewID = g.agentViewID
	g.mu.RUnlock()
	if known {
		c.Display = &selected
	}
	if c.RawKey != nil {
		target, _ := g.remoteKeyboardPlatform.Load().(string)
		if target != "darwin" && target != "windows" {
			target = c.RawKey.Platform
		}
		action := rawkey.ClipboardShortcut(*c.RawKey, target)
		if action == "v" {
			g.clipboard.Poll(true)
		}
		if action == "c" || action == "x" {
			return g.clipboard.SendCopyControl(c)
		}
	}
	return g.clipboard.SendControl(c)
}

func (g *game) displayStatus() (int, int, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.display, g.displayCount, g.displayPending
}
