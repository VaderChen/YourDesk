package video

import (
	"errors"
	"image"
	"testing"
)

func testPattern(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = byte(i*7 + i/w)
		if i%4 == 3 {
			m.Pix[i] = 255
		}
	}
	return m
}

// 一張損壞的影格不可讓整個連線改用較慢的解碼器。
func TestDamagedJPEGKeepsFastDecoder(t *testing.T) {
	encoder, _ := NewJPEGEncoder(false)
	defer encoder.Close()
	good, err := encoder.Encode(testPattern(320, 200), 70)
	if err != nil {
		t.Fatal(err)
	}
	decoder, _ := NewJPEGDecoder(false)
	defer decoder.Close()
	backend := decoder.Backend()
	damaged := append([]byte(nil), good...)
	for i := len(damaged) / 2; i < len(damaged); i++ {
		damaged[i] = 0xff
	}
	for _, bad := range [][]byte{good[:len(good)/2], good[:20], damaged, {0xff}} {
		if _, err := decoder.Decode(bad); err == nil {
			t.Fatal("損壞的影格被接受")
		}
		for range 2 {
			if img, err := decoder.Decode(good); err != nil || img.Bounds().Dx() != 320 {
				t.Fatal("損壞影格之後無法解碼正常影格", err)
			}
		}
		if decoder.Backend() != backend {
			t.Fatalf("改用較慢的解碼器：%s → %s", backend, decoder.Backend())
		}
	}
}

type stubJPEGDecoder struct {
	name string
	err  error
}

func (d *stubJPEGDecoder) Decode([]byte) (image.Image, error) {
	return image.NewRGBA(image.Rect(0, 0, 1, 1)), d.err
}
func (d *stubJPEGDecoder) Backend() string { return d.name }
func (d *stubJPEGDecoder) Hardware() bool  { return false }
func (d *stubJPEGDecoder) Close() error    { return nil }

// 只有備援能解碼時，問題在原本的後端，後續影格直接使用備援。
func TestBrokenJPEGBackendIsReplaced(t *testing.T) {
	broken := &stubJPEGDecoder{name: "a", err: errors.New("失敗")}
	d := &fallbackDecoder{current: broken, fallback: &stubJPEGDecoder{name: "b"}}
	if _, err := d.Decode([]byte{1}); err != nil || d.Backend() != "b" {
		t.Fatal(d.Backend(), err)
	}
}

func TestHardwareRetryLimits(t *testing.T) {
	var h hardwareRetry
	if h.failed() {
		t.Fatal("從未成功的硬體不應重試")
	}
	for range maxHardwareRetries {
		h.succeeded()
		if !h.failed() {
			t.Fatal("原本正常的硬體應重建一次")
		}
		if h.failed() {
			t.Fatal("剛重建就失敗時不應再試")
		}
	}
	h.succeeded()
	if h.failed() {
		t.Fatal("重試次數沒有上限")
	}
}
