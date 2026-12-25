package main

import (
	"testing"

	"yourdesk/internal/p2p"
)

// 影像與控制通道互不保證先後：完整影格早於切換通知時，須在後續相依影格抵達後要求補送。
func TestDisplaySwitchRequestsMissedKeyframe(t *testing.T) {
	g := &game{}
	notify := func(display int) {
		g.receiveDisplays(p2p.Control{Type: "displays", Display: &display, DisplayCount: 2})
	}
	check := func(display int, keyframe, wantSkip, wantMissed bool) {
		t.Helper()
		skip, missed := g.skipDisplayFrame(p2p.Frame{Display: display, Keyframe: keyframe})
		if skip != wantSkip || missed != wantMissed {
			t.Fatalf("螢幕 %d 完整影格 %v：略過 %v、補送 %v", display, keyframe, skip, missed)
		}
	}
	check(1, false, false, false) // 尚未收到螢幕資訊時照常顯示。
	notify(0)
	g.displayPending = false // 已顯示螢幕 0。
	check(0, false, false, false)
	check(1, true, true, false) // 早到的完整影格仍屬於另一個螢幕，不必要求。
	notify(1)
	check(1, false, true, true)
	check(0, false, true, false) // 切換前的舊影格。
	check(1, true, false, false)
}
