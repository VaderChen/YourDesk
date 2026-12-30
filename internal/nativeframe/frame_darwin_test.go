//go:build darwin && cgo

package nativeframe

import (
	"bytes"
	"image"
	"image/draw"
	"math/rand/v2"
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

// 解碼後直接更新目前的影格：結果須與整張轉換相同，回報的段須剛好是有變動的段。
func TestMergeMatchesConversionAndReportsChanges(t *testing.T) {
	random := rand.New(rand.NewPCG(5, 6))
	for _, size := range []image.Point{{1, 1}, {15, 7}, {16, 16}, {17, 33}, {130, 61}, {1920, 64}} {
		current := pattern(size.X, size.Y)
		for step := range 60 {
			next := image.NewRGBA(current.Rect)
			copy(next.Pix, current.Pix)
			for range random.IntN(4) { // 每次只改一個色彩通道，須能在任何位置偵測到。
				p := random.IntN(size.X*size.Y)*4 + random.IntN(3)
				next.Pix[p] ^= 1 << random.IntN(8)
			}
			rows := (size.Y + 14) / 15
			var want uint64
			for y := range size.Y {
				if row := y * next.Stride; !bytes.Equal(next.Pix[row:row+next.Stride], current.Pix[row:row+next.Stride]) {
					want |= 1 << (y / rows)
				}
			}
			f := mustFrame(t, next)
			changed, ok := f.Merge(current, rows)
			f.Release()
			if !ok || changed != want || !equal(current, next) {
				t.Fatalf("%v 第 %d 次：回報 %b，應為 %b；像素相同 %v", size, step, changed, want, equal(current, next))
			}
		}
	}
}

func TestMergeRejectsUnusableTargets(t *testing.T) {
	src := pattern(8, 4)
	f := mustFrame(t, src)
	dst := image.NewRGBA(src.Rect)
	for name, bad := range map[string]struct {
		dst  *image.RGBA
		rows int
	}{"沒有目標": {nil, 1}, "尺寸不同": {image.NewRGBA(image.Rect(0, 0, 8, 5)), 1}, "段落無效": {dst, 0}, "像素不足": {&image.RGBA{Pix: dst.Pix[:100], Stride: 32, Rect: dst.Rect}, 1}} {
		if _, ok := f.Merge(bad.dst, bad.rows); ok {
			t.Errorf("%s仍回報成功", name)
		}
	}
	f.Release()
	if _, ok := f.Merge(dst, 1); ok || !equal(dst, image.NewRGBA(dst.Rect)) {
		t.Error("釋放後仍寫入像素")
	}
}

func BenchmarkUpdateFrame(b *testing.B) {
	src := pattern(1920, 1080)
	f, err := New(1920, 1080)
	if err != nil {
		b.Fatal(err)
	}
	defer f.Release()
	if err := f.Write(src); err != nil {
		b.Fatal(err)
	}
	b.Run("轉換後比較", func(b *testing.B) {
		current := pattern(1920, 1080)
		b.ReportAllocs()
		for b.Loop() {
			f.Invalidate()
			if !bytes.Equal(f.RGBA().Pix, current.Pix) {
				b.Fatal("像素不同")
			}
		}
	})
	b.Run("直接更新", func(b *testing.B) {
		current := pattern(1920, 1080)
		b.ReportAllocs()
		for b.Loop() {
			if changed, ok := f.Merge(current, 72); !ok || changed != 0 {
				b.Fatal("像素不同")
			}
		}
	})
	b.Run("直接更新、整張改變", func(b *testing.B) {
		current := pattern(1920, 1080)
		for b.Loop() {
			for y := range 1080 {
				current.Pix[y*current.Stride] ^= 1
			}
			if changed, ok := f.Merge(current, 72); !ok || changed != 1<<15-1 {
				b.Fatal("變動不符")
			}
		}
	})
}
