package hostsession

import (
	"fmt"
	"image"
	"maps"
	"math"
	"math/rand"
	"runtime"
	"strings"
	"testing"

	"yourdesk/internal/input"
	"yourdesk/internal/p2p"
	"yourdesk/internal/rawkey"
)

// pressedController 記錄本機仍按住的按鍵與按鈕，不注入真正的輸入。
type pressedController struct {
	input.Controller
	held  map[string]bool
	moves int
}

func (c *pressedController) set(name string, down bool) error {
	if down {
		c.held[name] = true
	} else {
		delete(c.held, name)
	}
	return nil
}

func (c *pressedController) Move(float64, float64) error     { c.moves++; return nil }
func (c *pressedController) Key(key string, down bool) error { return c.set("key "+key, down) }
func (c *pressedController) Button(button int, down bool) error {
	return c.set(fmt.Sprint("button ", button), down)
}
func (c *pressedController) Wheel(float64, float64, bool) error            { return nil }
func (c *pressedController) ButtonAt(b int, down bool, _, _ float64) error { return c.Button(b, down) }
func (c *pressedController) RawKey(e rawkey.Event) error {
	code, err := rawkey.TranslateEvent(e, runtime.GOOS)
	if err != nil {
		return err
	}
	return c.set("raw "+rawkey.Name(runtime.GOOS, code), e.Down)
}

func newInputTest() (*remoteInput, *pressedController) {
	remote, controller := newRemoteInput(), &pressedController{held: map[string]bool{}}
	remote.native = func(image.Rectangle) input.Controller { return controller }
	remote.bounds = image.Rect(0, 0, 100, 100)
	return remote, controller
}

// 本機按住的按鍵必須隨時與連線端相符：全部放開後不可殘留，也不可在另一個來源鍵仍按住時提早放開。
// 連線中途結束時則由 release 放開。
// 連線端可能是另一個平台，也可能在按住期間切換修飾鍵的對應方式。
func TestRemoteInputLeavesNothingPressed(t *testing.T) {
	names := []string{"a", "c", "tab", "control", "meta", "shift", "alt"}
	raw := []string{"a", "c", "tab", "leftcontrol", "rightcontrol", "leftsuper", "rightsuper", "leftshift", "rightshift", "leftalt"}
	for seed := range int64(3000) {
		r := rand.New(rand.NewSource(seed))
		remote, controller := newInputTest()
		platform := []string{"darwin", "windows"}[r.Intn(2)]
		held := map[string]p2p.Control{}
		target := map[string]string{} // 第一次按下時對應的本機按鍵。
		var log []string
		send := func(id string, c p2p.Control, down bool) {
			c.Down = down
			if c.RawKey != nil {
				event := *c.RawKey
				event.Down, event.DisableMapping, event.Modifiers = down, r.Intn(4) == 0, 0
				for other, value := range held {
					if value.RawKey != nil && (other != id || down) {
						event.Modifiers |= modifierBit(rawkey.Name(platform, value.RawKey.Code))
					}
				}
				if down {
					event.Modifiers |= modifierBit(rawkey.Name(platform, event.Code))
				}
				c.RawKey = &event
			}
			c.DisableMapping = r.Intn(4) == 0
			log = append(log, fmt.Sprint(id, " ", down, " ", c.DisableMapping || c.RawKey != nil && c.RawKey.DisableMapping))
			remote.handle(c)
			if _, ok := held[id]; down && !ok {
				pressed := &pressedController{held: map[string]bool{}}
				switch c.Type {
				case "raw-key":
					_ = pressed.RawKey(*c.RawKey)
				case "key":
					_ = pressed.Key(rawkey.LegacyKey(platform, runtime.GOOS, c.Key, c.DisableMapping), true)
				default:
					_ = pressed.Button(c.Button, true)
				}
				for name := range pressed.held {
					target[id] = name
				}
			}
			if down {
				held[id] = c
			} else {
				delete(held, id)
				delete(target, id)
			}
			want := map[string]bool{}
			for _, name := range target {
				want[name] = true
			}
			if !maps.Equal(want, controller.held) {
				t.Fatalf("第 %d 組（%s）按住 %v，應為 %v：\n%s", seed, platform, controller.held, want, strings.Join(log, "\n"))
			}
		}
		usesRaw := r.Intn(2) == 0
		for range 30 {
			var id string
			var c p2p.Control
			switch {
			case r.Intn(4) == 0:
				button := 1 + r.Intn(3)
				id, c = fmt.Sprint("button ", button), p2p.Control{Type: "button", Button: button}
			case usesRaw:
				name := raw[r.Intn(len(raw))]
				code, _ := rawkey.Code(platform, name)
				id, c = name, p2p.Control{Type: "raw-key", RawKey: &rawkey.Event{Platform: platform, Code: code}}
			default:
				name := names[r.Intn(len(names))]
				id, c = name, p2p.Control{Type: "key", Key: name, Platform: platform}
			}
			_, pressed := held[id]
			send(id, c, !pressed || r.Intn(4) == 0) // 按住時也會收到自動重複。
		}
		if r.Intn(2) == 0 {
			remote.release()
		} else {
			for id, c := range held {
				send(id, c, false)
			}
		}
		if len(controller.held) != 0 {
			t.Fatalf("第 %d 組（%s）仍按住 %v：\n%s", seed, platform, controller.held, strings.Join(log, "\n"))
		}
	}
}

func modifierBit(name string) uint64 {
	switch name {
	case "leftshift", "rightshift":
		return 1
	case "leftcontrol", "rightcontrol":
		return 2
	case "leftalt", "rightalt":
		return 4
	case "leftsuper", "rightsuper":
		return 8
	}
	return 0
}

// 沒有可控制的範圍或座標無效時不注入輸入。
func TestRemoteInputRejectsInvalidEvents(t *testing.T) {
	remote, controller := newInputTest()
	remote.handle(p2p.Control{Type: "move", X: math.NaN()})
	remote.handle(p2p.Control{Type: "move", Y: math.Inf(1)})
	remote.handle(p2p.Control{Type: "raw-key"})
	remote.handle(p2p.Control{Type: "raw-key", RawKey: &rawkey.Event{Platform: "linux", Down: true}})
	remote.bounds = image.Rectangle{}
	remote.handle(p2p.Control{Type: "move"})
	remote.handle(p2p.Control{Type: "key", Key: "a", Down: true})
	if controller.moves != 0 || len(controller.held) != 0 {
		t.Errorf("注入了無效的輸入：移動 %d 次，按住 %v", controller.moves, controller.held)
	}
}
