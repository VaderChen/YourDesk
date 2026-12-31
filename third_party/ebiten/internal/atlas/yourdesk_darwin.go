//go:build !ios

package atlas

import (
	"image"

	"github.com/hajimehoshi/ebiten/v2/internal/graphics"
)

// WriteSurface 以 s 取代整張影像，並接手呼叫端的參考（YourDesk）。只適用於獨立的貼圖。
func (i *Image) WriteSurface(s *graphics.Surface) {
	backendsM.Lock()
	defer backendsM.Unlock()
	if !inFrame {
		appendDeferred(func() { i.writeSurface(s) })
		return
	}
	i.writeSurface(s)
}

func (i *Image) writeSurface(s *graphics.Surface) {
	if i.imageType != ImageTypeUnmanaged || i.width != s.Width || i.height != s.Height {
		panic("atlas: WriteSurface requires an unmanaged image of the same size")
	}
	i.resetUsedAsSourceCount()
	if i.backend == nil {
		i.allocate(nil, true)
	}
	i.backend.restorable.WritePixels(graphics.NewSurfaceBytes(s), image.Rect(0, 0, i.width, i.height).Add(i.regionWithPadding().Min))
}
