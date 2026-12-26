package hostsession

import (
	"encoding/json"
	"testing"

	"yourdesk/internal/input"
	"yourdesk/internal/p2p"
)

type scrollController struct {
	input.Controller
	x, y   float64
	pixels bool
	calls  int
}

func (c *scrollController) Wheel(x, y float64, pixels bool) error {
	c.x, c.y, c.pixels = x, y, pixels
	c.calls++
	return nil
}

func TestWheelControlDispatch(t *testing.T) {
	for _, tc := range []struct {
		message string
		x, y    float64
		pixels  bool
	}{
		{`{"type":"wheel","delta":0.3}`, 0, 0.3, false}, // 舊版連線端
		{`{"type":"wheel","delta":-3}`, 0, -3, false},   // Android 與 MCP
		{`{"type":"wheel","delta":-7,"deltaX":4,"pixels":true}`, 4, -7, true},
	} {
		var control p2p.Control
		if err := json.Unmarshal([]byte(tc.message), &control); err != nil {
			t.Fatal(err)
		}
		c := &scrollController{}
		handleControl(c, control)
		if c.calls != 1 || c.x != tc.x || c.y != tc.y || c.pixels != tc.pixels {
			t.Fatalf("%s dispatched %+v", tc.message, c)
		}
	}
}
