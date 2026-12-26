//go:build darwin && cgo && ffmpeg

package video

import (
	"errors"
	"testing"
	"yourdesk/internal/softwarevideo"
)

func TestAV1HardwareSurvivesInterruption(t *testing.T) {
	encoder, err := NewIntraEncoder(CodecSoftwareAV1)
	if err != nil {
		t.Skip(err)
	}
	defer encoder.Close()
	good, err := encoder.Encode(testPattern(320, 200), 60)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := softwarevideo.New(4)
	if err != nil {
		t.Skip("此 Mac 沒有 AV1 硬體解碼")
	}
	_, err = probe.Decode(good)
	probe.Close()
	if err != nil {
		t.Skip("此 Mac 沒有 AV1 硬體解碼")
	}
	d := &macAV1Decoder{}
	defer d.Close()
	for round := range maxHardwareRetries + 1 {
		if _, err := d.Decode(good); err != nil || d.DecodingMode() != "hardware" {
			t.Fatalf("第 %d 次中斷後沒有恢復硬體解碼：%s %v", round, d.DecodingMode(), err)
		}
		// 關閉原生解碼器，等同系統收回硬體工作階段。
		d.decoder.Close()
	}
	if _, err := d.Decode(good); err != nil || d.DecodingMode() != "software" {
		t.Fatal("反覆失敗的硬體應改用軟體", d.DecodingMode(), err)
	}
	// 中斷發生在一般影格時須等待關鍵影格，不可用沒有參考畫面的解碼器繼續。
	d = &macAV1Decoder{}
	defer d.Close()
	if _, err := d.Decode(good); err != nil {
		t.Fatal(err)
	}
	d.decoder.Close()
	inter := append([]byte(nil), good...)
	if key, err := markAV1Inter(inter); err != nil || key {
		t.Skip("無法產生一般影格樣本")
	}
	if _, err := d.Decode(inter); !errors.Is(err, ErrNeedKeyframe) {
		t.Fatal("一般影格中斷後應要求關鍵影格", err)
	}
	if _, err := d.Decode(good); err != nil || d.DecodingMode() != "hardware" {
		t.Fatal("收到關鍵影格後應恢復硬體解碼", d.DecodingMode(), err)
	}
}

// markAV1Inter 將影格標頭改為一般影格；內容不需能解碼。
func markAV1Inter(data []byte) (bool, error) {
	_ = walkAV1OBUs(data, func(obu av1OBU) {
		if obu.kind == 3 || obu.kind == 6 {
			obu.body[0] |= 0x20
		}
	})
	return IsKeyframe(WireAV1, data)
}
