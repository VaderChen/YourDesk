//go:build darwin && cgo

package main

import (
	"context"
	"image"
	"image/color"
	"testing"

	"yourdesk/internal/framepool"
	"yourdesk/internal/nativeframe"
	"yourdesk/internal/p2p"
	"yourdesk/internal/video"
)

type nativePictures struct {
	videoDecoder
	next []*nativeframe.Frame
}

func (d *nativePictures) Decode(video.WireCodec, []byte) (image.Image, error) {
	f := d.next[0]
	d.next = d.next[1:]
	return f, nil
}
func (d *nativePictures) Close()               {}
func (d *nativePictures) Interrupt()           {}
func (d *nativePictures) Backend() string      { return "測試" }
func (d *nativePictures) DecodingMode() string { return "hardware" }

func solidNative(t *testing.T, w, h int, c color.RGBA) *nativeframe.Frame {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, 255
	}
	f, err := nativeframe.New(w, h)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Write(img); err != nil {
		t.Fatal(err)
	}
	return f
}

// 影片影格直接更新目前的影格：不另外保留整張像素，用完立即釋放系統緩衝區。
func TestVideoFramesUpdateCurrentFrameInPlace(t *testing.T) {
	framepool.Drain()
	defer framepool.Drain()
	red, blue := color.RGBA{200, 10, 20, 255}, color.RGBA{10, 20, 200, 255}
	first, same, second, resized := solidNative(t, 64, 45, red), solidNative(t, 64, 45, red), solidNative(t, 64, 45, blue), solidNative(t, 32, 30, red)
	broken := solidNative(t, 32, 30, blue)
	broken.Release()
	g := &game{}
	d := newFrameDecoder(context.Background(), g, nil, func() {})
	d.video = &nativePictures{next: []*nativeframe.Frame{first, same, second, resized, broken}}
	var sequence uint64
	show := func(w, h int) {
		sequence++
		g.dirty, g.changed = false, 0
		d.decode(receivedFrame{Frame: p2p.Frame{Codec: byte(video.WireHEVC), Sequence: sequence, Width: uint32(w), Height: uint32(h), Keyframe: sequence == 1 || w == 32, JPEG: []byte{0}}})
	}
	show(64, 45)
	current := g.frame
	if current == nil || current.RGBAAt(63, 44) != red || !g.dirty || g.changed != allRows(45) {
		t.Fatal("第一張影格沒有完整採用")
	}
	if show(64, 45); g.frame != current || g.dirty || g.changed != 0 {
		t.Fatal("相同內容觸發重畫")
	}
	if show(64, 45); g.frame != current || current.RGBAAt(0, 0) != blue || current.RGBAAt(63, 44) != blue || g.changed != allRows(45) {
		t.Fatal("新影格沒有直接更新目前的影格")
	}
	if show(32, 30); g.frame.Bounds() != image.Rect(0, 0, 32, 30) || g.frame.RGBAAt(31, 29) != red || g.changed != allRows(30) {
		t.Fatal("尺寸改變後的影格不正確")
	}
	for i, f := range []*nativeframe.Frame{first, same, second, resized} {
		if f.Handle() != 0 {
			t.Fatalf("第 %d 張的系統緩衝區沒有釋放", i+1)
		}
	}
	// 讀不到像素時保留原本的畫面，並要求完整影格；關鍵影格也讀不到就改收 JPEG，避免畫面一直停住。
	d.recovery = newFrameRecovery()
	if show(32, 30); g.frame.RGBAAt(31, 29) != red || g.dirty || !d.recovery.pending() || d.stats.failed.Load() != 1 || !d.videoFailed.Load() {
		t.Fatal("讀取失敗後沒有保留畫面、要求補送並改收 JPEG")
	}
}
