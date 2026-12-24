package video

import (
	"image"
	"image/color"
	"testing"
)

func TestEvenPixelsAvoidsCopyAndExtendsEdges(t *testing.T) {
	fill := func(r image.Rectangle) *image.RGBA {
		img := image.NewRGBA(r)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				img.SetRGBA(x, y, color.RGBA{uint8(x * 3), uint8(y * 5), 77, 255})
			}
		}
		return img
	}
	var buffer *image.RGBA
	even := fill(image.Rect(0, 0, 8, 6))
	if evenPixels(even, &buffer) != even || buffer != nil {
		t.Fatal("偶數 RGBA 不應複製")
	}
	// 子圖的起點非零、列寬大於寬度，仍以自己的像素起點直接讀取。
	sub := fill(image.Rect(0, 0, 20, 20)).SubImage(image.Rect(4, 6, 12, 16)).(*image.RGBA)
	if out := evenPixels(sub, &buffer); out != sub || out.Pix[0] != 12 || out.Pix[1] != 30 {
		t.Fatal("子圖起點錯誤")
	}
	for _, r := range []image.Rectangle{image.Rect(0, 0, 7, 6), image.Rect(0, 0, 8, 5), image.Rect(3, 2, 10, 7), image.Rect(0, 0, 1, 1)} {
		src := fill(r)
		out := evenPixels(src, &buffer)
		w, h := r.Dx(), r.Dy()
		if out.Rect != image.Rect(0, 0, (w+1)&^1, (h+1)&^1) || out != buffer {
			t.Fatal("補邊尺寸或緩衝錯誤", out.Rect)
		}
		for y := range out.Rect.Dy() {
			for x := range out.Rect.Dx() {
				want := src.RGBAAt(r.Min.X+min(x, w-1), r.Min.Y+min(y, h-1))
				if out.RGBAAt(x, y) != want {
					t.Fatalf("%v 的 (%d,%d) 得到 %v，預期 %v", r, x, y, out.RGBAAt(x, y), want)
				}
			}
		}
		if again := evenPixels(src, &buffer); again != out {
			t.Fatal("同尺寸補邊緩衝沒有重用")
		}
	}
	evenPixels(even, &buffer)
	if buffer != nil {
		t.Fatal("改用偶數來源後仍保留補邊緩衝")
	}
}
