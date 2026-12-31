//go:build !ios

package mipmap

import "github.com/hajimehoshi/ebiten/v2/internal/graphics"

// WriteSurface 見 atlas.Image.WriteSurface（YourDesk）。
func (m *Mipmap) WriteSurface(s *graphics.Surface) {
	m.orig.WriteSurface(s)
	m.markDirty()
}
