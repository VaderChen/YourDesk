//go:build darwin && cgo

package nativeframe

import (
	"image"
	"image/draw"
	"runtime"
	"testing"

	"yourdesk/internal/framepool"
)

func pattern(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = byte(i*7 + i/97)
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	return img
}

func mustFrame(t *testing.T, src *image.RGBA) *Frame {
	t.Helper()
	f, err := New(src.Rect.Dx(), src.Rect.Dy())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Write(src); err != nil {
		t.Fatal(err)
	}
	return f
}

func equal(a, b *image.RGBA) bool {
	return a != nil && b != nil && a.Rect.Size() == b.Rect.Size() && string(a.Pix) == string(b.Pix)
}

func TestFrameRoundTripIncludingUnalignedWidth(t *testing.T) {
	for _, w := range []int{2, 15, 64, 129} {
		src := pattern(w, 33)
		f := mustFrame(t, src)
		got := Pixels(f)
		if rgba, ok := got.(*image.RGBA); !ok || !equal(rgba, src) {
			t.Fatalf("寬度 %d 的像素不符", w)
		}
		if f.At(1, 2) != src.At(1, 2) || f.Bounds() != src.Bounds() {
			t.Fatal("image.Image 介面結果不符")
		}
		f.Release()
	}
}

func TestFrameRewriteDropsConvertedPixels(t *testing.T) {
	first, second := pattern(32, 16), pattern(32, 16)
	for i := range second.Pix {
		second.Pix[i] ^= 0x3c
		if i%4 == 3 {
			second.Pix[i] = 255
		}
	}
	f := mustFrame(t, first)
	defer f.Release()
	if !equal(f.RGBA(), first) {
		t.Fatal("首次轉換不符")
	}
	if err := f.Write(second); err != nil {
		t.Fatal(err)
	}
	if !equal(f.RGBA(), second) {
		t.Fatal("改寫後仍返回舊像素")
	}
}

func TestFrameOwnership(t *testing.T) {
	src := pattern(48, 20)
	f := mustFrame(t, src)
	shared, release := Share(f)
	if shared == nil {
		t.Fatal("原生影格無法共用")
	}
	// 擁有者釋放後（例如編碼逾時），工作者自己的參考仍須可讀。
	framepool.Put(f)
	f.Release() // 重複釋放不得影響其他參考。
	if f.Handle() != 0 || f.RGBA() != nil || f.Clone() != nil {
		t.Fatal("釋放後仍可取得緩衝區")
	}
	if !equal(Pixels(shared).(*image.RGBA), src) {
		t.Fatal("共用參考的像素已失效")
	}
	release()
	if other, _ := Share(f); other != nil {
		t.Fatal("已釋放的影格仍可共用")
	}
	if other, _ := Share(src); other != nil {
		t.Fatal("一般影像不應視為原生影格")
	}
}

func TestInvalidFramesAreRejected(t *testing.T) {
	if _, err := Adopt(0); err == nil {
		t.Fatal("接受空的緩衝區")
	}
	if _, err := New(0, 10); err == nil {
		t.Fatal("接受空尺寸")
	}
	f := mustFrame(t, pattern(8, 8))
	defer f.Release()
	if f.Write(pattern(8, 7)) == nil || f.Write(nil) == nil {
		t.Fatal("接受尺寸不符的來源")
	}
	draw.Draw(image.NewRGBA(f.Bounds()), f.Bounds(), f, image.Point{}, draw.Src)
}

// 未釋放的影格由回收器補上；大量建立也不可觸發重複釋放。
func TestAbandonedFramesAreCollected(t *testing.T) {
	for range 200 {
		f := mustFrame(t, pattern(16, 16))
		_ = f.Clone()
	}
	runtime.GC()
	runtime.GC()
}
