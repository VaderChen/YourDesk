//go:build darwin && cgo

package video

import (
	"errors"
	"image"
	"testing"
	"testing/synctest"
	"time"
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
	for _, codec := range []Codec{CodecHardwareH264, CodecHardwareHEVC, CodecSoftwareAV1} {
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

// 靜止畫面穩定後不再依間隔重送完整影格，系統編碼器也不可自行插入；
// 遺失影格時仍可要求補送。
func TestStillPictureDefersKeyframes(t *testing.T) {
	for _, codec := range []Codec{CodecHardwareH264, CodecHardwareHEVC, CodecSoftwareAV1} {
		t.Run(string(codec), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				encoder, err := NewIntraEncoder(codec)
				if err != nil {
					t.Fatal(err)
				}
				defer encoder.Close()
				source := detailedTestImage()
				encoder.(GOPEncoder).SetKeyframeInterval(10)
				wire := WireForCodec(codec)
				var decoder DecodeSession
				defer decoder.Close()
				count := func(length time.Duration) (keys int) {
					t.Helper()
					for end := time.Now().Add(length); time.Now().Before(end); time.Sleep(400 * time.Millisecond) {
						data, err := encoder.Encode(source, 80)
						if err != nil {
							t.Fatal(err)
						}
						key, err := IsKeyframe(wire, data)
						if err != nil {
							t.Fatal(err)
						}
						if key {
							keys++
						}
						if _, err := decoder.Decode(wire, data); err != nil {
							t.Fatal(err)
						}
					}
					return keys
				}
				if keys := count(29 * time.Second); keys != 1 {
					t.Fatal("靜止畫面除了第一張仍重送完整影格", keys)
				}
				if !encoder.(KeyframeEncoder).RequestKeyframe() {
					t.Fatal("未接受補送要求")
				}
				if keys := count(time.Second); keys != 1 {
					t.Fatal("未補送完整影格", keys)
				}
				// 先前的變動 30 秒後重送；之後內容相同，隔 30 秒一次，再隔 60 秒才有下一次。
				encoder.(StillEncoder).SetStill(true)
				if keys := count(110 * time.Second); keys != 2 {
					t.Fatal("內容相同時沒有延長間隔", keys)
				}
			})
		})
	}
}
