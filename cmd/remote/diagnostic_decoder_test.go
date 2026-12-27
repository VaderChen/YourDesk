package main

import (
	"image"
	"testing"

	"yourdesk/internal/p2p"
	"yourdesk/internal/streamconfig"
	"yourdesk/internal/video"
)

// chainDecoder 只有在收到完整影格後才能解碼後續影格，中斷後須重新開始；內容的第一個位元組為 1 表示完整影格。
type chainDecoder struct{ usable bool }

func (d *chainDecoder) Decode(_ video.WireCodec, payload []byte) (image.Image, error) {
	d.usable = d.usable || payload[0] == 1
	if !d.usable {
		return nil, video.ErrNeedKeyframe
	}
	return image.NewRGBA(image.Rect(0, 0, 2, 2)), nil
}
func (d *chainDecoder) Interrupt()         { d.usable = false }
func (d *chainDecoder) Close()             { d.usable = false }
func (*chainDecoder) Backend() string      { return "model" }
func (*chainDecoder) DecodingMode() string { return "software" }

// 測速期間遺失影格時須要求完整影格；否則健康的連線也會量到每秒 0 張。
func TestDiagnosticRequestsKeyframeAfterLoss(t *testing.T) {
	for name, full := range map[string]bool{"網路遺失": false, "佇列滿載": true} {
		d := newDiagnosticDecoder(nil)
		d.video = new(chainDecoder)
		sequence := uint64(0)
		next := func(key bool) p2p.Frame {
			sequence++
			f := p2p.Frame{Codec: 2, Sequence: sequence, Keyframe: key, JPEG: []byte{0}}
			if key {
				f.JPEG[0] = 1
			}
			return f
		}
		receive := func(f p2p.Frame) {
			d.receive(f, func(r receivedFrame) bool { d.decode(r); return true })
		}
		receive(next(true))
		receive(next(false))
		if d.recovery.pending() || d.stats.decoded.Load() != 2 {
			t.Fatalf("%s：沒有遺失就要求重送", name)
		}
		if lost := next(false); full {
			d.receive(lost, func(receivedFrame) bool { return false })
			if !d.recovery.pending() {
				t.Fatalf("%s：沒有立即要求完整影格", name)
			}
		}
		receive(next(false))
		if !d.recovery.pending() || d.stats.decoded.Load() != 2 || d.stats.gaps.Load() != 1 {
			t.Fatalf("%s：遺失後沒有要求完整影格", name)
		}
		receive(next(true))
		receive(next(false))
		if d.recovery.pending() || d.stats.decoded.Load() != 4 {
			t.Fatalf("%s：收到完整影格後沒有恢復", name)
		}
	}
}

// 被控端忽略序號相同的設定，因此自動設定提高上限時必須使用新的序號。
func TestDiagnosticSettingsReachHost(t *testing.T) {
	defer probeFPS(0)
	var settings diagnosticSettings
	capabilities := &streamconfig.Capabilities{SessionID: "session", FPSModes: []string{"limit"}, RateModes: []string{"cbr"}}
	first := *settings.next(capabilities)
	if first.Revision != 1 || first.SessionID != "session" || *settings.next(capabilities) != first {
		t.Fatal("內容相同時應重送同一份設定", first.Revision)
	}
	probeFPS(30)
	raised := *settings.next(capabilities)
	if raised.Revision != 2 || raised.Source.FPS.Limit != 30 || *settings.next(capabilities) != raised {
		t.Fatal("提高上限後沒有送出新的設定", raised.Revision, raised.Source.FPS)
	}
	probeFPS(0)
	if restored := settings.next(capabilities); restored.Revision != 3 || restored.Source.FPS != first.Source.FPS {
		t.Fatal("結束後沒有恢復原本的上限", restored.Revision, restored.Source.FPS)
	}
}
