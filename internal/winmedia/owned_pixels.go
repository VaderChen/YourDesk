package winmedia

import (
	"image"
	"sync/atomic"
)

// pixelInputs 保留一張可重用的輸入副本。呼叫端取用、工作者歸還，兩者在不同 P；
// sync.Pool 的私有槽無法跨 P 取回，會反覆配置整張影格。
type pixelInputs struct{ spare atomic.Pointer[image.RGBA] }

func validRGBA(src *image.RGBA) bool {
	if src == nil {
		return false
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if w < 1 || h < 1 || w > 8192 || h > 8192 || w*h > 32<<20 || src.Stride < w*4 {
		return false
	}
	// 除法檢查避免外部提供的極大 Stride 在乘法時溢位。
	return len(src.Pix) >= w*4 && (h == 1 || src.Stride <= (len(src.Pix)-w*4)/(h-1))
}

// own 複製輸入；原生工作者逾時後仍持有自己的副本，呼叫端可立即重用或釋放來源。
func (p *pixelInputs) own(src *image.RGBA) *image.RGBA {
	bounds := image.Rect(0, 0, src.Bounds().Dx(), src.Bounds().Dy())
	out := p.spare.Swap(nil)
	if out == nil || out.Rect != bounds {
		out = image.NewRGBA(bounds)
	}
	for y := 0; y < bounds.Dy(); y++ {
		copy(out.Pix[y*out.Stride:(y+1)*out.Stride], src.Pix[y*src.Stride:y*src.Stride+out.Stride])
	}
	return out
}

// release 必須由原生呼叫返回後的工作者執行，逾時的呼叫端不可提早重用。
func (p *pixelInputs) release(src *image.RGBA) { p.spare.Store(src) }
