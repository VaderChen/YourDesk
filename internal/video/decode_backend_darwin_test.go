//go:build darwin && cgo

package video

import (
	"image"
	"testing"

	"yourdesk/internal/optimization"
)

// 解碼器的種類每個工作階段只查詢一次；換解析度後會重新建立工作階段，不可沿用先前的結果。
func TestDecodeBackendFollowsResolution(t *testing.T) {
	encoder, err := NewIntraEncoder(CodecHardwareH264)
	if err != nil {
		t.Skip(err)
	}
	defer encoder.Close()
	frames := map[int][]byte{}
	for _, w := range []int{640, 1280} {
		data, err := encoder.Encode(image.NewRGBA(image.Rect(0, 0, w, 480)), 80)
		if err != nil {
			t.Fatal(err)
		}
		frames[w] = data
	}
	policy := optimization.Policy{Decoders: []optimization.Decoder{
		{Codec: decodePolicyCodec(WireH264), Width: 640, Height: 480, Mode: "software"},
		{Codec: decodePolicyCodec(WireH264), Width: 1280, Height: 480, Mode: "hardware"},
	}}
	fresh := map[int]string{}
	for w, data := range frames {
		d := &platformDecoder{codec: WireH264}
		d.SetDecodePolicy(policy)
		if _, err := d.Decode(data); err != nil {
			t.Fatal(err)
		}
		fresh[w] = d.DecodingMode()
		d.Close()
	}
	if fresh[640] == fresh[1280] {
		t.Skipf("這台電腦的兩種尺寸都使用 %s 解碼", fresh[640])
	}
	d := &platformDecoder{codec: WireH264}
	d.SetDecodePolicy(policy)
	defer d.Close()
	for i, w := range []int{640, 640, 1280, 1280, 640, 1280} {
		if _, err := d.Decode(frames[w]); err != nil {
			t.Fatal(err)
		}
		if d.DecodingMode() != fresh[w] {
			t.Errorf("第 %d 張（寬 %d）回報 %s，應為 %s", i+1, w, d.DecodingMode(), fresh[w])
		}
	}
}
