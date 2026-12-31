//go:build darwin && cgo

package main

import (
	"image"
	"testing"

	"yourdesk/internal/nativeframe"
	"yourdesk/internal/video"
)

// 測速只計數，不應把每張解碼結果複製成像素。
func TestDiagnosticKeepsSystemBuffers(t *testing.T) {
	encoder, err := video.NewIntraEncoder(video.CodecHardwareHEVC)
	if err != nil {
		t.Skip("沒有 HEVC 硬體編碼", err)
	}
	defer encoder.Close()
	data, err := encoder.Encode(image.NewRGBA(image.Rect(0, 0, 640, 368)), 80)
	if err != nil {
		t.Skip("沒有 HEVC 硬體編碼", err)
	}
	decoder := newDiagnosticDecoder(nil)
	defer decoder.video.Close()
	img, err := decoder.video.Decode(video.WireHEVC, data)
	if err != nil {
		t.Fatal(err)
	}
	frame, ok := img.(*nativeframe.Frame)
	if !ok {
		t.Fatalf("測速的解碼結果是 %T，不是系統緩衝區", img)
	}
	frame.Release()
}
