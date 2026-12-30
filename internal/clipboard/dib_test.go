package clipboard

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"testing"
)

// 逐像素計算的對照版本：直接搬移的路徑必須得到完全相同的內容。
func referenceDIB(img image.Image) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	data := make([]byte, w*h*4)
	for y := range h {
		for x := range w {
			c := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			pos, a := ((h-1-y)*w+x)*4, uint32(c.A)
			data[pos] = byte((uint32(c.B)*a + 255*(255-a)) / 255)
			data[pos+1] = byte((uint32(c.G)*a + 255*(255-a)) / 255)
			data[pos+2] = byte((uint32(c.R)*a + 255*(255-a)) / 255)
		}
	}
	return data
}

func TestEncodeDIBMatchesPixelConversion(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	for _, size := range []image.Point{{1, 1}, {3, 2}, {17, 9}, {64, 31}} {
		area := image.Rectangle{Max: size}
		transparent, opaque, premultiplied := image.NewNRGBA(area), image.NewRGBA(area), image.NewRGBA(area)
		gray, deep := image.NewGray(area), image.NewNRGBA64(area)
		for y := range size.Y {
			for x := range size.X {
				c := color.NRGBA{uint8(random.Uint32()), uint8(random.Uint32()), uint8(random.Uint32()), uint8(random.Uint32())}
				if random.IntN(3) == 0 {
					c.A = 255
				}
				transparent.SetNRGBA(x, y, c)
				premultiplied.Set(x, y, c)
				deep.Set(x, y, c)
				gray.Set(x, y, c)
				opaque.SetRGBA(x, y, color.RGBA{c.R, c.G, c.B, 255})
			}
		}
		sources := map[string]image.Image{"透明": transparent, "不透明": opaque, "預乘": premultiplied, "灰階": gray, "16 位元": deep}
		if size.X > 3 {
			inner := image.Rect(1, 1, size.X-1, size.Y-1)
			sources["子圖"], sources["不透明子圖"] = transparent.SubImage(inner), opaque.SubImage(inner)
		}
		for name, source := range sources {
			data := encodeDIB(source)
			if !bytes.Equal(data[40:], referenceDIB(source)) {
				t.Errorf("%s %v 的點陣圖內容不同", name, size)
			}
			decoded, err := decodeDIB(data)
			if err != nil {
				t.Fatal(err)
			}
			if again := encodeDIB(decoded); !bytes.Equal(again, data) {
				t.Errorf("%s %v 讀回後內容不同", name, size)
			}
		}
	}
}

func TestDecodeDIBLayouts(t *testing.T) {
	random := rand.New(rand.NewPCG(5, 6))
	for _, test := range []struct {
		name        string
		depth       int
		compression uint32
		header      int
		masks       [4]uint32
	}{
		{"24 位元", 24, 0, 40, [4]uint32{0xff0000, 0xff00, 0xff}},
		{"32 位元", 32, 0, 40, [4]uint32{0xff0000, 0xff00, 0xff}},
		{"32 位元含遮罩", 32, 3, 40, [4]uint32{0xff0000, 0xff00, 0xff}},
		{"V5 透明", 32, 3, 124, [4]uint32{0xff0000, 0xff00, 0xff, 0xff000000}},
		{"V5 透明 24 位元", 24, 3, 124, [4]uint32{0xff0000, 0xff00, 0xff, 0xff000000}},
		{"紅藍對調", 32, 3, 124, [4]uint32{0xff, 0xff00, 0xff0000, 0xff000000}},
		{"10 位元", 32, 3, 40, [4]uint32{0x3ff00000, 0xffc00, 0x3ff}},
	} {
		for _, height := range []int{5, -5} {
			const width, rows = 7, 5
			offset := test.header
			if test.header == 40 && test.compression == 3 {
				offset += 12
			}
			stride := (width*test.depth + 31) / 32 * 4
			data := make([]byte, offset+stride*rows)
			for i := range data[offset:] {
				data[offset+i] = byte(random.Uint32())
			}
			binary.LittleEndian.PutUint32(data, uint32(test.header))
			binary.LittleEndian.PutUint32(data[4:], width)
			binary.LittleEndian.PutUint32(data[8:], uint32(int32(height)))
			binary.LittleEndian.PutUint16(data[12:], 1)
			binary.LittleEndian.PutUint16(data[14:], uint16(test.depth))
			binary.LittleEndian.PutUint32(data[16:], test.compression)
			for i, mask := range test.masks {
				if test.compression == 3 && (i < 3 || test.header >= 56) {
					binary.LittleEndian.PutUint32(data[40+i*4:], mask)
				}
			}
			img, err := decodeDIB(data)
			if err != nil {
				t.Fatalf("%s：%v", test.name, err)
			}
			for y := range rows {
				row := y
				if height > 0 {
					row = rows - 1 - y
				}
				for x := range width {
					var pixel uint32
					for i := range test.depth / 8 {
						pixel |= uint32(data[offset+row*stride+x*test.depth/8+i]) << (8 * i)
					}
					part := func(mask uint32) uint8 {
						if mask == 0 {
							return 255
						}
						low := mask & -mask
						return uint8(uint64(pixel&mask/low) * 255 / uint64(mask/low))
					}
					want := color.NRGBA{part(test.masks[0]), part(test.masks[1]), part(test.masks[2]), part(test.masks[3])}
					if got := img.(*image.NRGBA).NRGBAAt(x, y); got != want {
						t.Fatalf("%s 高度 %d 的 (%d,%d) 為 %v，應為 %v", test.name, height, x, y, got, want)
					}
				}
			}
			if _, err := decodeDIB(data[:len(data)-1]); err == nil {
				t.Fatalf("%s 接受不完整的內容", test.name)
			}
		}
	}
}

// 大圖有上千萬像素；每個像素都配置記憶體時，轉換期間會產生數百萬個小物件。
func TestDIBConversionDoesNotAllocatePerPixel(t *testing.T) {
	for _, source := range []image.Image{image.NewNRGBA(image.Rect(0, 0, 200, 100)), &image.RGBA{Pix: bytes.Repeat([]byte{1, 2, 3, 255}, 20000), Stride: 800, Rect: image.Rect(0, 0, 200, 100)}} {
		if count := testing.AllocsPerRun(5, func() { encodeDIB(source) }); count > 5 {
			t.Errorf("%T 轉成點陣圖配置 %.0f 次", source, count)
		}
	}
	data := encodeDIB(image.NewNRGBA(image.Rect(0, 0, 200, 100)))
	if count := testing.AllocsPerRun(5, func() { _, _ = decodeDIB(data) }); count > 5 {
		t.Errorf("讀取點陣圖配置 %.0f 次", count)
	}
}

func BenchmarkDIB(b *testing.B) {
	_, data := func() (*image.NRGBA, []byte) {
		picture := image.NewNRGBA(image.Rect(0, 0, 2560, 1440))
		for i := range picture.Pix {
			picture.Pix[i] = byte(i*7 + i>>9)
		}
		for i := 3; i < len(picture.Pix); i += 4 {
			picture.Pix[i] = 255
		}
		var out bytes.Buffer
		_ = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, picture)
		return picture, out.Bytes()
	}()
	picture, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		b.Fatal(err)
	}
	dib := encodeDIB(picture)
	b.Run("寫入", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			encodeDIB(picture)
		}
	})
	b.Run("讀取", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _ = decodeDIB(dib)
		}
	})
}
