//go:build darwin && cgo

package video

import (
	"errors"
	"image"
	"testing"
)

func keyframeTestImage(n int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 320, 192))
	for i := 0; i < len(img.Pix); i += 4 {
		v := byte(i/4%320 + n*5)
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = v, 255-v, byte(n*9), 255
	}
	return img
}

func TestRequestKeyframeRestoresStreamWithoutRebuild(t *testing.T) {
	for _, codec := range []Codec{CodecHardwareH264, CodecHardwareHEVC} {
		t.Run(string(codec), func(t *testing.T) {
			encoder, err := NewIntraEncoder(codec)
			if err != nil {
				t.Fatal(err)
			}
			defer encoder.Close()
			encoder.(GOPEncoder).SetKeyframeInterval(100)
			wire := WireForCodec(codec)
			var decoder DecodeSession
			defer decoder.Close()
			encode := func(n int) ([]byte, bool) {
				t.Helper()
				data, err := encoder.Encode(keyframeTestImage(n), 80)
				if err != nil {
					t.Fatal(err)
				}
				key, err := IsKeyframe(wire, data)
				if err != nil {
					t.Fatal(err)
				}
				return data, key
			}
			for i := range 4 {
				data, key := encode(i)
				if key != (i == 0) {
					t.Fatalf("第 %d 張關鍵影格狀態錯誤", i)
				}
				if _, err := decoder.Decode(wire, data); err != nil {
					t.Fatal(err)
				}
			}
			encode(4) // 模擬傳輸遺失。
			native := decoder.decoder
			decoder.Interrupt()
			data, _ := encode(5)
			if _, err := decoder.Decode(wire, data); !errors.Is(err, ErrNeedKeyframe) {
				t.Fatal("缺少參考影格仍解碼", err)
			}
			if !encoder.(KeyframeEncoder).RequestKeyframe() {
				t.Fatal("原生編碼器未接受關鍵影格要求")
			}
			data, key := encode(6)
			if !key {
				t.Fatal("要求後的下一張不是關鍵影格")
			}
			if _, err := decoder.Decode(wire, data); err != nil {
				t.Fatal(err)
			}
			if decoder.decoder != native {
				t.Fatal("遺失影格後重建了解碼器")
			}
			// 要求只生效一次，後續相依影格可接續解碼。
			data, key = encode(7)
			if key {
				t.Fatal("關鍵影格要求未清除")
			}
			if _, err := decoder.Decode(wire, data); err != nil {
				t.Fatal(err)
			}
		})
	}
}
