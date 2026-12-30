package main

import (
	"image"
	"testing"
	"yourdesk/internal/framepool"
)

func TestReplaceDecodedFrameRecyclesOnlyUnusedFrames(t *testing.T) {
	framepool.Drain()
	defer framepool.Drain()
	bounds := image.Rect(0, 0, 64, 32)
	filled := func(value byte) *image.RGBA {
		img := image.NewRGBA(bounds)
		for i := range img.Pix {
			img.Pix[i] = value
		}
		return img
	}
	first, second := filled(1), filled(2)
	current, changed := replaceDecodedFrame(nil, first, bounds, 0, 0, true)
	if current != first || changed == 0 {
		t.Fatal("首張影格未採用")
	}
	if current, changed = replaceDecodedFrame(current, second, bounds, 0, 0, false); current != second || changed == 0 {
		t.Fatal("新影格未採用")
	}
	if framepool.Get(64, 32) != first {
		t.Fatal("換下的影格未重用")
	}
	// 內容相同時沿用顯示中的影格，交還剛解碼的那張。
	same := filled(2)
	if current, changed = replaceDecodedFrame(current, same, bounds, 0, 0, false); current != second || changed != 0 {
		t.Fatal("相同內容觸發重繪")
	}
	if framepool.Get(64, 32) != same {
		t.Fatal("未採用的解碼影格未重用")
	}
	// JPEG 區塊畫進顯示中的影格；兩者都不可進入重用池。
	patch := image.NewRGBA(image.Rect(0, 0, 16, 16))
	if current, _ = replaceDecodedFrame(current, patch, bounds, 8, 8, false); current != second {
		t.Fatal("區塊未合成到目前影格")
	}
	if got := framepool.Get(16, 16); got == patch {
		t.Fatal("小區塊佔用整張影格的槽位")
	}
	if framepool.Get(64, 32) == second {
		t.Fatal("顯示中的影格被交還，後續解碼會覆寫畫面")
	}
}

// resizedPicture 是換了解析度的原生影格。
type resizedPicture struct{ *image.RGBA }

func (resizedPicture) Merge(*image.RGBA, int) (uint64, bool) { return 0, true }
func (resizedPicture) Release()                              {}

// 解析度改變後，舊尺寸的影格不會再用到；影片影格不使用影格池，沒有其他影格能把它們擠出。
func TestResolutionChangeDropsPooledFrames(t *testing.T) {
	defer framepool.Drain()
	for _, native := range []bool{false, true} {
		framepool.Drain()
		spare, shown := image.NewRGBA(image.Rect(0, 0, 64, 32)), image.NewRGBA(image.Rect(0, 0, 64, 32))
		framepool.Put(spare)
		next := image.NewRGBA(image.Rect(0, 0, 32, 16))
		current := (*image.RGBA)(nil)
		if native {
			current, _, _ = mergeNativeFrame(shown, resizedPicture{next}, next.Rect)
		} else {
			current, _ = replaceDecodedFrame(shown, next, next.Rect, 0, 0, true)
		}
		if current == nil || current.Rect != next.Rect {
			t.Fatal("沒有採用新尺寸", native)
		}
		for range 2 {
			if got := framepool.Get(64, 32); got == spare || got == shown {
				t.Error("仍保留舊尺寸的影格", native)
			}
		}
	}
}
