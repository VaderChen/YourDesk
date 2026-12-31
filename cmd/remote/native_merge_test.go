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

// 需要 CPU 像素時，影片影格直接更新目前的影格：不另外保留整張像素，用完立即釋放系統緩衝區。
func TestVideoFramesUpdateCurrentFrameInPlace(t *testing.T) {
	framepool.Drain()
	defer framepool.Drain()
	red, blue := color.RGBA{200, 10, 20, 255}, color.RGBA{10, 20, 200, 255}
	first, same, second, resized := solidNative(t, 64, 45, red), solidNative(t, 64, 45, red), solidNative(t, 64, 45, blue), solidNative(t, 32, 30, red)
	broken := solidNative(t, 32, 30, blue)
	broken.Release()
	g := &game{surfacesFailed: true}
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

// GPU 可以直接讀取時保留解碼器的緩衝，不轉換也不另外配置像素；換成下一張或改用 CPU 像素後立即歸還。
func TestVideoFramesStayInDecoderBuffers(t *testing.T) {
	framepool.Drain()
	defer framepool.Drain()
	defer viewerInterpolation.Store(false)
	red, green, blue := color.RGBA{200, 10, 20, 255}, color.RGBA{20, 200, 10, 255}, color.RGBA{10, 20, 200, 255}
	pictures := []*nativeframe.Frame{
		solidNative(t, 64, 45, red), solidNative(t, 64, 45, blue), solidNative(t, 32, 30, red),
		solidNative(t, 32, 30, green), solidNative(t, 32, 30, blue),
		solidNative(t, 40, 8, green), solidNative(t, 32, 30, red),
	}
	g := &game{}
	d := newFrameDecoder(context.Background(), g, nil, func() {})
	d.video = &nativePictures{next: pictures}
	var sequence uint64
	show := func(w, h int) *nativeframe.Frame {
		t.Helper()
		sequence++
		g.dirty, g.changed = false, 0
		d.decode(receivedFrame{Frame: p2p.Frame{Codec: byte(video.WireHEVC), Sequence: sequence, Width: uint32(w), Height: uint32(h), Keyframe: g.frameSize() != image.Pt(w, h), JPEG: []byte{0}}})
		if !g.dirty || g.frameSize() != image.Pt(w, h) || !g.hasFrame() || pictures[sequence-1].Handle() != 0 {
			t.Fatalf("第 %d 張沒有採用，或解碼器的參考沒有歸還", sequence)
		}
		held, _ := g.picture.(*nativeframe.Frame)
		if (held == nil) == (g.frame == nil) {
			t.Fatalf("第 %d 張應只有一種內容", sequence)
		}
		return held
	}
	first := show(64, 45)
	second := show(64, 45)
	if first == nil || second == nil || first.Handle() != 0 || second.Handle() == 0 || g.frame != nil {
		t.Fatal("沒有保留最新的緩衝、沒有歸還前一張，或另外轉換了像素")
	}
	// 截圖等操作需要像素時才轉換，之後不再保留緩衝。
	if pixels := g.pixels(); pixels == nil || pixels.RGBAAt(63, 44) != blue || second.Handle() != 0 || g.picture != nil || g.pixels() != pixels {
		t.Fatal("轉換後的像素不正確，或緩衝沒有歸還")
	}
	third := show(32, 30)
	if third == nil || g.frame != nil {
		t.Fatal("之後的影格沒有改回保留緩衝")
	}
	// JPEG 區塊疊在保留的影格上。
	patch := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := range patch.Pix {
		patch.Pix[i] = 255
	}
	if !d.show(receivedFrame{Frame: p2p.Frame{Width: 32, Height: 30, X: 8, Y: 8}}, patch) || g.picture != nil ||
		g.frame.RGBAAt(9, 9) != (color.RGBA{255, 255, 255, 255}) || g.frame.RGBAAt(20, 20) != red {
		t.Fatal("區塊沒有正確疊在保留的影格上")
	}
	// 補幀與超解析度每張都需要像素，直接更新而不先保留。
	viewerInterpolation.Store(true)
	if show(32, 30) != nil || g.frame.RGBAAt(9, 9) != green {
		t.Fatal("補幀時沒有直接更新像素")
	}
	viewerInterpolation.Store(false)
	g.mlNeeded = true
	if show(32, 30) != nil || g.frame.RGBAAt(9, 9) != blue {
		t.Fatal("超解析度時沒有直接更新像素")
	}
	g.mlNeeded = false
	// 太小的影格由 CPU 處理，恢復一般大小後仍直接採用。
	if show(40, 8) != nil || g.frame.RGBAAt(39, 7) != green || g.surfacesFailed {
		t.Fatal("太小的影格沒有改由 CPU 處理，或之後都不再直接採用")
	}
	// 緩衝失效時不可留下其他內容。
	last := show(32, 30)
	last.Release()
	if g.pixels() != nil || g.hasFrame() || g.frameSize() != (image.Point{}) {
		t.Fatal("無法讀取後仍視為有影格")
	}
}
