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
	t.Run("CPU", testScaleFrameMatchesRGBAPath)
	t.Run("GPU", func(t *testing.T) { forceGPUScale(t); testScaleFrameMatchesRGBAPath(t) })
}

func forceGPUScale(t *testing.T) {
	limit := cpuScalePixels
	cpuScalePixels = 0
	t.Cleanup(func() { cpuScalePixels = limit })
}

func testScaleFrameMatchesRGBAPath(t *testing.T) {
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

func scaledFrame(t *testing.T, s *StreamScaler, src *image.RGBA, w, h int) *image.RGBA {
	t.Helper()
	frame, err := nativeframe.New(src.Rect.Dx(), src.Rect.Dy())
	if err != nil {
		t.Fatal(err)
	}
	defer frame.Release()
	if err := frame.Write(src); err != nil {
		t.Fatal(err)
	}
	out, ok := s.Scale(frame, w, h).(*nativeframe.Frame)
	if !ok {
		t.Fatal("沒有直接縮放原生影格")
	}
	got := image.NewRGBA(out.Bounds()) // 等比例縮小，可能比要求的尺寸少一列或一行。
	copy(got.Pix, out.RGBA().Pix)
	return got
}

// GPU 驅動會保留約 70 MB；1080p 等級的來源不可啟用它，螢幕切換回較小的來源時也須釋放。
func TestScalerUsesGPUOnlyForLargeSources(t *testing.T) {
	var s StreamScaler
	defer s.Close()
	gpu := func() bool { return s.gpu.(*darwinScaler).context != nil }
	scaledFrame(t, &s, scalePattern(1920, 1200, 0), 960, 600)
	if gpu() {
		t.Fatal("1920×1200 啟用了 GPU")
	}
	if _, ok := s.Scale(scalePattern(1920, 1080, 0), 960, 540).(*image.RGBA); !ok || gpu() {
		t.Fatal("RGBA 來源啟用了 GPU")
	}
	scaledFrame(t, &s, scalePattern(2560, 1440, 0), 1280, 720)
	if !gpu() {
		t.Skip("此環境沒有 Metal")
	}
	scaledFrame(t, &s, scalePattern(1920, 1080, 0), 960, 540)
	if gpu() {
		t.Fatal("換回較小的來源後沒有釋放 GPU")
	}
}

// 兩種縮圖的內容、方向與通道必須一致；邊緣銳利處允許濾波器的少量差異。
func TestCPUScaleMatchesGPU(t *testing.T) {
	for _, size := range [][2]int{{960, 540}, {1440, 810}, {481, 271}} {
		src := scalePattern(1920, 1080, 30)
		var cpu, gpu StreamScaler
		got := scaledFrame(t, &cpu, src, size[0], size[1])
		cpu.Close()
		t.Run("GPU", func(t *testing.T) {
			forceGPUScale(t)
			want := scaledFrame(t, &gpu, src, size[0], size[1])
			gpu.Close()
			total, far := 0, 0
			for i := range got.Pix {
				d := int(got.Pix[i]) - int(want.Pix[i])
				if d = max(d, -d); d > 3 {
					far++
				}
				total += d
			}
			if mean := float64(total) / float64(len(got.Pix)); mean > 0.6 || far > len(got.Pix)/50 {
				t.Fatalf("%v：平均差 %.2f，明顯不同 %d / %d", size, mean, far, len(got.Pix))
			}
			for i := 3; i < len(got.Pix); i += 4 {
				if got.Pix[i] != 255 {
					t.Fatal("縮圖後不是不透明影像")
				}
			}
		})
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
