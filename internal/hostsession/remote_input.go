package hostsession

import (
	"fmt"
	"image"
	"log/slog"
	"math"
	"runtime"

	"yourdesk/internal/input"
	"yourdesk/internal/p2p"
	"yourdesk/internal/rawkey"
)

// remoteInput 注入連線端的鍵盤與滑鼠，並記住仍按住的按鍵與按鈕，切換螢幕或結束連線時全部放開。
// 沒有自己的鎖，由 desktopView 保護。
type remoteInput struct {
	bounds image.Rectangle // 正在控制的範圍；空白時不接受輸入。
	native func(image.Rectangle) input.Controller

	buttons map[int]bool
	keys    map[string]bool         // 以連線端送來的名稱記錄。
	targets map[string]string       // 連線端的按鍵對應到本機的哪一個按鍵。
	raw     map[string]rawkey.Event // 原始掃描碼。
}

func newRemoteInput() *remoteInput {
	return &remoteInput{
		native:  func(bounds image.Rectangle) input.Controller { return input.Native{Bounds: bounds} },
		buttons: map[int]bool{}, keys: map[string]bool{}, targets: map[string]string{}, raw: map[string]rawkey.Event{},
	}
}

func (r *remoteInput) controller() input.Controller { return r.native(r.bounds) }

// handle 執行一個輸入事件。
func (r *remoteInput) handle(c p2p.Control) {
	if r.bounds.Empty() || math.IsNaN(c.X) || math.IsNaN(c.Y) || math.IsInf(c.X, 0) || math.IsInf(c.Y, 0) {
		return
	}
	switch c.Type {
	case "raw-key":
		if c.RawKey != nil {
			r.rawKey(*c.RawKey)
		}
	case "key":
		r.key(c)
	case "button":
		handleControl(r.controller(), c)
		r.buttons[c.Button] = c.Down
	default:
		handleControl(r.controller(), c)
	}
}

func (r *remoteInput) rawKey(event rawkey.Event) {
	if event.Reset || (event.Platform != "darwin" && event.Platform != "windows") {
		return
	}
	if _, err := rawkey.Translate(event.Platform, event.Code, runtime.GOOS); err != nil {
		slog.Warn("原始按鍵無法映射", "error", err)
		return
	}
	id := fmt.Sprintf("%s/%d", event.Platform, event.Code)
	if held, ok := r.raw[id]; ok {
		event.DisableMapping = held.DisableMapping // 按住期間切換對應方式時，放開的仍須是當初按下的按鍵。
	}
	reconcileRawModifiers(r.controller(), event, r.raw)
	if err := injectRawKey(r.controller(), event, r.raw); err != nil {
		slog.Warn("原始按鍵注入失敗", "error", err)
		return
	}
	if event.Down {
		r.raw[id] = event
	} else {
		delete(r.raw, id)
	}
}

// key 處理以名稱傳送的按鍵。兩個來源鍵可能對應同一個本機按鍵，最後一個放開時才放開。
func (r *remoteInput) key(c p2p.Control) {
	source := c.Key
	c.Key = rawkey.LegacyKey(c.Platform, runtime.GOOS, source, c.DisableMapping)
	if r.keys[source] {
		c.Key = r.targets[source] // 與 rawKey 相同，按住期間不改變對應方式。
	}
	r.targets[source] = c.Key
	defer func() { r.keys[source] = c.Down }()
	for other, down := range r.keys {
		if down && other != source && r.targets[other] == c.Key {
			return
		}
	}
	handleControl(r.controller(), c)
}

func (r *remoteInput) releaseRaw() {
	controller := r.controller()
	for id, event := range r.raw {
		event.Down, event.Repeat, event.Modifiers = false, false, 0
		_ = controller.RawKey(event)
		delete(r.raw, id)
	}
}

// release 放開所有仍按住的按鍵與按鈕。
func (r *remoteInput) release() {
	r.releaseRaw()
	controller := r.controller()
	for button, down := range r.buttons {
		if down {
			_ = controller.Button(button, false)
		}
	}
	for key, down := range r.keys {
		if down {
			_ = controller.Key(r.targets[key], false)
		}
	}
	clear(r.buttons)
	clear(r.keys)
	clear(r.targets)
}

func handleControl(c input.Controller, e p2p.Control) {
	var err error
	switch e.Type {
	case "move":
		err = c.Move(e.X, e.Y)
	case "button":
		err = c.ButtonAt(e.Button, e.Down, e.X, e.Y)
	case "key":
		err = c.Key(e.Key, e.Down)
	case "text":
		err = input.SendText(c, e.Text)
	case "wheel":
		err = c.Wheel(e.DeltaX, e.Delta, e.Pixels)
	}
	if err != nil {
		slog.Warn("input event failed", "type", e.Type, "error", err)
	}
}
