package main

import (
	"image"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
)

type canvasOfSize struct {
	cropFinalScreenSmoke
	size image.Point
}

func (c *canvasOfSize) Bounds() image.Rectangle { return image.Rectangle{Max: c.size} }

// 不再縮小或放大後須釋放中間影像；遠端為 4K 時合計可達數十 MB，否則會保留到連線結束。
func TestUnusedScalingImagesAreReleased(t *testing.T) {
	scaler, err := newImageScaler()
	if err != nil {
		t.Fatal(err)
	}
	defer scaler.Close()
	enhancer, err := newFSRScaler()
	if err != nil {
		t.Fatal(err)
	}
	defer enhancer.Close()
	g := &game{agentHeadless: true, ml: &mlWorker{}, scaler: scaler, enhancer: enhancer, frame: image.NewRGBA(image.Rect(0, 0, 640, 480)), dirty: true}
	defer func() { g.texture.Dispose() }()
	draw := func(width, height int) {
		canvas := &canvasOfSize{size: image.Pt(width, height)}
		g.drawFrame(canvas)
		scaler.changedAt, enhancer.changed = time.Time{}, time.Time{} // 視為尺寸已經穩定。
		g.drawFrame(canvas)
	}
	var stage *ebiten.Image
	for _, step := range []struct {
		name                 string
		width, height        int
		enhanced             bool
		shrinking, enlarging bool
	}{
		{"縮小", 320, 240, true, true, false},
		{"一比一", 640, 480, false, false, false},
		{"再次縮小", 320, 240, false, true, false},
		{"放大", 960, 720, false, false, false},
		{"增強", 960, 720, true, false, true},
		{"由增強改為縮小", 320, 240, true, true, false},
	} {
		g.enhancementEnabled = step.enhanced
		draw(step.width, step.height)
		if got := len(scaler.stages) > 0; got != step.shrinking {
			t.Errorf("%s：保留縮小用的影像為 %v", step.name, got)
		}
		if got := enhancer.output != nil; got != step.enlarging {
			t.Errorf("%s：保留增強用的影像為 %v", step.name, got)
		}
		if step.shrinking {
			if stage == scaler.stages[0] {
				t.Errorf("%s：重用了已釋放的影像", step.name)
			}
			stage = scaler.stages[0]
		}
	}
}
