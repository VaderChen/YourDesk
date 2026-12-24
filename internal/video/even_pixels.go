package video

import (
	"image"
	"image/draw"

	"yourdesk/internal/nativeframe"
)

// evenPixels 返回寬高皆為偶數的 RGBA，供 4:2:0 編碼器讀取。
// 偶數 RGBA 直接返回來源，不複製整張畫面；其他來源寫入 buffer 重用，
// 並延伸最後一行／列，避免黑色邊緣污染編碼區塊。
func evenPixels(src image.Image, buffer **image.RGBA) *image.RGBA {
	src = nativeframe.Pixels(src)
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	pw, ph := (w+1)&^1, (h+1)&^1
	if rgba, ok := src.(*image.RGBA); ok && pw == w && ph == h {
		*buffer = nil
		return rgba
	}
	out := *buffer
	if out == nil || out.Rect != image.Rect(0, 0, pw, ph) {
		out = image.NewRGBA(image.Rect(0, 0, pw, ph))
		*buffer = out
	}
	draw.Draw(out, image.Rect(0, 0, w, h), src, b.Min, draw.Src)
	if pw > w {
		for y := range h {
			i := y*out.Stride + w*4
			copy(out.Pix[i:i+4], out.Pix[i-4:i])
		}
	}
	if ph > h {
		copy(out.Pix[h*out.Stride:ph*out.Stride], out.Pix[(h-1)*out.Stride:h*out.Stride])
	}
	return out
}
