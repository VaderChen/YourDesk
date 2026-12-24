package desktop

import (
	"image"
	"image/color"
	"testing"
)

type recordingJPEGEncoder struct {
	calls   int
	quality int
	bounds  image.Rectangle
}

func (e *recordingJPEGEncoder) Encode(img image.Image, quality int) ([]byte, error) {
	e.calls++
	e.quality = quality
	e.bounds = img.Bounds()
	return []byte("encoded-by-injected-codec"), nil
}

func TestDeltaEncoderOnlySendsChangedRegion(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 256, 256))
	e := DeltaEncoder{TileSize: 128, Quality: 70}
	first, err := e.Encode(img, false)
	if err != nil || len(first) != 1 || !first[0].Keyframe {
		t.Fatalf("first=%d err=%v", len(first), err)
	}
	none, err := e.Encode(img, false)
	if err != nil || len(none) != 0 {
		t.Fatalf("unchanged=%d err=%v", len(none), err)
	}
	img.Set(10, 10, color.White)
	changed, err := e.Encode(img, false)
	if err != nil || len(changed) != 1 || changed[0].Keyframe {
		t.Fatalf("changed=%d err=%v", len(changed), err)
	}
}

func TestDeltaEncoderUsesInjectedJPEGEncoder(t *testing.T) {
	codec := &recordingJPEGEncoder{}
	e := DeltaEncoder{TileSize: 128, Quality: 73, Encoder: codec}
	patches, err := e.Encode(image.NewRGBA(image.Rect(0, 0, 32, 24)), false)
	if err != nil {
		t.Fatal(err)
	}
	if codec.calls != 1 || codec.quality != 73 || codec.bounds != image.Rect(0, 0, 32, 24) {
		t.Fatalf("codec calls=%d quality=%d bounds=%v", codec.calls, codec.quality, codec.bounds)
	}
	if len(patches) != 1 || string(patches[0].JPEG) != "encoded-by-injected-codec" {
		t.Fatalf("patches = %+v", patches)
	}
}

func TestDeltaReleaseDropsBaselineAndResendsFullFrame(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 512, 256))
	e := DeltaEncoder{TileSize: 128, Quality: 80, CompareBytes: 1 << 20}
	if _, err := e.Encode(src, true); err != nil {
		t.Fatal(err)
	}
	if patches, err := e.Encode(src, false); err != nil || len(patches) != 0 || e.previousRGBA == nil {
		t.Fatal("測試前提不成立", len(patches), err)
	}
	e.Release()
	if e.previousRGBA != nil || e.previous != nil {
		t.Fatal("改用影片編碼後仍保留整張比較基準")
	}
	patches, err := e.Encode(src, false)
	if err != nil || len(patches) != 1 || !patches[0].Keyframe || patches[0].Width != 512 || patches[0].Height != 256 {
		t.Fatal("退回 JPEG 後未重送完整影格", len(patches), err)
	}
}

// 沒有前一張快照預算時以雜湊比對；單一位元組的變動也必須送出，且只送該區塊。
func TestHashModeDetectsSingleByteChange(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 512, 384))
	for i := range img.Pix {
		img.Pix[i] = byte(i*13 + i/511)
	}
	e := DeltaEncoder{TileSize: 128, Quality: 80}
	if patches, err := e.Encode(img, false); err != nil || len(patches) != 1 || !patches[0].Keyframe {
		t.Fatal("第一張應為完整影格", len(patches), err)
	}
	if patches, err := e.Encode(img, false); err != nil || len(patches) != 0 {
		t.Fatal("未變動的畫面不應傳送", len(patches), err)
	}
	for _, at := range []image.Point{{0, 0}, {127, 127}, {128, 127}, {511, 383}} {
		img.Pix[img.PixOffset(at.X, at.Y)+1] ^= 1
		patches, err := e.Encode(img, false)
		if err != nil || len(patches) != 1 || patches[0].X != at.X/128*128 || patches[0].Y != at.Y/128*128 || patches[0].Width != 128 {
			t.Fatalf("%v 的變動沒有只送出所在區塊：%d %v", at, len(patches), err)
		}
	}
}
