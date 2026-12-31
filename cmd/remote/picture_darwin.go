//go:build darwin && cgo

package main

import (
	"github.com/hajimehoshi/ebiten/v2"
	"yourdesk/internal/nativeframe"
)

// shareSurface 取得 picture 的獨立參考，保留到換成下一張影格；不是 IOSurface 時為 nil。
func shareSurface(picture nativePicture) nativePicture {
	frame, ok := picture.(*nativeframe.Frame)
	if !ok || frame.Surface() == 0 {
		return nil
	}
	if clone := frame.Clone(); clone != nil {
		return clone
	}
	return nil
}

// writeSurface 另外保留一份參考到 GPU 讀完，解碼器在此之前不會重用這塊緩衝。
func writeSurface(texture *ebiten.Image, picture nativePicture) bool {
	frame, ok := shareSurface(picture).(*nativeframe.Frame)
	if !ok {
		return false
	}
	if !texture.WriteSurface(frame.Surface(), frame.Release) {
		frame.Release()
		return false
	}
	return true
}
