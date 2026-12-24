//go:build darwin && cgo

package desktop

import (
	"image"
	"testing"

	"yourdesk/internal/nativeframe"
)

func scalePattern(w, h, seed int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			i := y*img.Stride + x*4
			// 上下左右不對稱，可發現翻轉與通道互換。
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = byte(x*200/w+seed), byte(y*220/h), byte(255-x*120/w), 255
			if x > w/2 && y < h/4 {
				img.Pix[i+2] = 10
			}
		}
	}
	return img
}

// 原生縮圖必須與既有 RGBA 縮圖得到相同畫面，且重用輸出時不可返回前一張。
func TestScaleFrameMatchesRGBAPath(t *testing.T) {
	var plain, native StreamScaler
	defer plain.Close()
	defer native.Close()
	var previous image.Image
	for seed := range 3 {
		src := scalePattern(640, 360, seed*20)
		frame, err := nativeframe.New(640, 360)
		if err != nil {
			t.Fatal(err)
		}
		if err := frame.Write(src); err != nil {
			t.Fatal(err)
		}
		want, ok := plain.Scale(src, 320, 180).(*image.RGBA)
		if !ok {
			t.Fatal("RGBA 縮圖類型不符")
		}
		if plain.gpu == nil {
			t.Skip("此環境沒有 Metal")
		}
		out, ok := native.Scale(frame, 320, 180).(*nativeframe.Frame)
		if !ok {
			t.Fatal("原生影格沒有使用 GPU 直接縮圖")
		}
		if previous != nil && out != previous {
			t.Fatal("同尺寸輸出沒有重用")
		}
		previous = out
		got := out.RGBA()
		if got.Rect != want.Rect {
			t.Fatal("縮圖尺寸不符", got.Rect, want.Rect)
		}
		for y := range 180 {
			for x := range 320 {
				i := y*want.Stride + x*4
				for c := range 3 {
					if d := int(got.Pix[i+c]) - int(want.Pix[i+c]); d < -2 || d > 2 {
						t.Fatalf("第 %d 張 (%d,%d) 通道 %d：%d，預期 %d", seed, x, y, c, got.Pix[i+c], want.Pix[i+c])
					}
				}
			}
		}
		frame.Release()
	}
	native.Reset()
	if native.frame != nil {
		t.Fatal("恢復原尺寸後仍保留縮圖緩衝")
	}
}

func TestDeltaAcceptsNativeFrame(t *testing.T) {
	src := scalePattern(256, 256, 0)
	frame, err := nativeframe.New(256, 256)
	if err != nil {
		t.Fatal(err)
	}
	defer frame.Release()
	if err := frame.Write(src); err != nil {
		t.Fatal(err)
	}
	encoder := DeltaEncoder{TileSize: 128, Quality: 80, CompareBytes: 64 << 20}
	if patches, err := encoder.Encode(src, false); err != nil || len(patches) != 1 || !patches[0].Keyframe {
		t.Fatal("第一張應為完整影格", len(patches), err)
	}
	if patches, err := encoder.Encode(frame, false); err != nil || len(patches) != 0 {
		t.Fatal("相同像素的原生影格被視為變動", len(patches), err)
	}
}
