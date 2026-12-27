//go:build darwin && cgo

package video

import (
	"bytes"
	"fmt"
	"image"
	"testing"

	"yourdesk/internal/nativeframe"
)

func colorBars(w, h, shift int) *image.RGBA {
	colors := [][3]byte{{255, 255, 255}, {235, 40, 40}, {40, 200, 60}, {40, 70, 220}, {240, 210, 30}, {120, 120, 120}, {0, 0, 0}, {20, 190, 200}}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := colors[((x+shift)*len(colors)/w)%len(colors)]
			copy(img.Pix[y*img.Stride+x*4:], []byte{c[0], c[1], c[2], 255})
		}
	}
	return img
}

func parameterSets(t *testing.T, payload []byte) []byte {
	t.Helper()
	pos := 1
	for range int(payload[0]) {
		pos += 4 + int(payload[pos])<<24 + int(payload[pos+1])<<16 + int(payload[pos+2])<<8 + int(payload[pos+3])
	}
	return payload[:pos]
}

// 零複製路徑只能改變搬運方式：位元流參數（含色彩描述）與解碼後的顏色都須與 RGBA 路徑相同。
func TestNativeFrameEncodesSameStreamAsRGBA(t *testing.T) {
	for _, size := range []image.Point{{640, 368}, {1024, 576}, {1920, 1080}} {
		testNativeFrameStream(t, size.X, size.Y)
	}
}

func testNativeFrameStream(t *testing.T, w, h int) {
	for _, codec := range []Codec{CodecHardwareH264, CodecHardwareHEVC} {
		t.Run(fmt.Sprintf("%s/%dx%d", codec, w, h), func(t *testing.T) {
			wire := WireForCodec(codec)
			var streams [2][]byte
			var decoded [2]*image.RGBA
			for i := range 2 {
				encoder, err := NewIntraEncoder(codec)
				if err != nil {
					t.Fatal(err)
				}
				var src image.Image = colorBars(w, h, 0)
				if i == 1 {
					frame, err := nativeframe.New(w, h)
					if err != nil {
						t.Fatal(err)
					}
					if err := frame.Write(src.(*image.RGBA)); err != nil {
						t.Fatal(err)
					}
					defer frame.Release()
					src = frame
				}
				if streams[i], err = encoder.Encode(src, 90); err != nil {
					t.Fatal(err)
				}
				encoder.Close()
				decoder, err := newIntraDecoder(wire)
				if err != nil {
					t.Fatal(err)
				}
				img, err := decoder.Decode(streams[i])
				_ = decoder.Close()
				if err != nil {
					t.Fatal(err)
				}
				decoded[i] = img.(*image.RGBA)
			}
			if !bytes.Equal(parameterSets(t, streams[0]), parameterSets(t, streams[1])) {
				t.Fatal("零複製改變了位元流參數或色彩描述")
			}
			want := colorBars(w, h, 0)
			for i, img := range decoded {
				for bar := range 8 {
					x := bar*w/8 + w/16
					got, src := img.RGBAAt(x, h/2), want.RGBAAt(x, h/2)
					for _, d := range []int{int(got.R) - int(src.R), int(got.G) - int(src.G), int(got.B) - int(src.B)} {
						if d < -4 || d > 4 {
							t.Fatalf("路徑 %d 色塊 %d：得到 %v，預期 %v", i, bar, got, src)
						}
					}
				}
			}
		})
	}
}

// 奇數尺寸仍須補邊；混用原生與一般影像時串流不可中斷。
func TestNativeFrameFallbackAndMixing(t *testing.T) {
	encoder, err := NewIntraEncoder(CodecHardwareHEVC)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	encoder.(GOPEncoder).SetKeyframeInterval(100)
	var decoder DecodeSession
	defer decoder.Close()
	const w, h = 321, 201
	for i := range 6 {
		var src image.Image = colorBars(w, h, i*3)
		if i%2 == 1 {
			frame, err := nativeframe.New(w, h)
			if err != nil {
				t.Fatal(err)
			}
			if err := frame.Write(src.(*image.RGBA)); err != nil {
				t.Fatal(err)
			}
			defer frame.Release()
			src = frame
		}
		data, err := encoder.Encode(src, 80)
		if err != nil {
			t.Fatal(err)
		}
		if key, _ := IsKeyframe(WireHEVC, data); key != (i == 0) {
			t.Fatalf("第 %d 張關鍵影格狀態錯誤", i)
		}
		img, err := decoder.Decode(WireHEVC, data)
		if err != nil {
			t.Fatal(err)
		}
		if size := img.Bounds().Size(); size != image.Pt(322, 202) {
			t.Fatal("補邊尺寸錯誤", size)
		}
	}
}

func BenchmarkEncodeHEVC(b *testing.B) {
	for _, native := range []bool{false, true} {
		name := "rgba"
		if native {
			name = "native"
		}
		b.Run(name, func(b *testing.B) {
			encoder, err := NewIntraEncoder(CodecHardwareHEVC)
			if err != nil {
				b.Skip(err)
			}
			defer encoder.Close()
			encoder.(GOPEncoder).SetKeyframeInterval(300)
			var sources [4]image.Image
			for i := range sources {
				img := colorBars(1920, 1080, i*8)
				sources[i] = img
				if native {
					frame, _ := nativeframe.New(1920, 1080)
					frame.Write(img)
					defer frame.Release()
					sources[i] = frame
				}
			}
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				if _, err := encoder.Encode(sources[i%4], 80); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
