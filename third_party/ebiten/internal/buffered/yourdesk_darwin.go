//go:build !ios

package buffered

import "github.com/hajimehoshi/ebiten/v2/internal/graphics"

// WriteSurface 見 atlas.Image.WriteSurface（YourDesk）。整張內容都被取代，先前快取的像素不再適用。
func (i *Image) WriteSurface(s *graphics.Surface) {
	i.pixels, i.pixelsUnsynced = nil, false
	clear(i.dotsBuffer)
	i.img.WriteSurface(s)
}
