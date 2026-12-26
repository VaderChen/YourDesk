//go:build windows && cgo

package video

import (
	"image"
	"log/slog"
	"sync"
	"yourdesk/internal/optimization"
	"yourdesk/internal/softwarevideo"
	"yourdesk/internal/winmedia"
)

type windowsEncoder struct {
	codec         WireCodec
	sequence      []byte
	hevcSets      hevcParameterSets
	configuration [6]int
	mu            sync.Mutex
	session       *winmedia.Session
	pixels        *image.RGBA
	bitrate, fps  int
	gop           int
	backend       string
	closed        bool
}

func NewIntraEncoder(codec Codec) (IntraEncoder, error) {
	if codec == CodecSoftwareAV1 {
		return newSoftwareAV1Encoder()
	}
	if codec != CodecHardwareH264 && codec != CodecHardwareHEVC && codec != CodecHardwareAV1 {
		return nil, ErrVideoUnavailable
	}
	session, err := winmedia.New(1)
	if err != nil {
		return nil, err
	}
	return &windowsEncoder{codec: WireForCodec(codec), session: session, fps: 30, gop: 1}, nil
}
func (e *windowsEncoder) SetKeyframeInterval(n int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.gop = max(1, min(300, n))
}
func (e *windowsEncoder) SetRate(rate, fps int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.bitrate = rate
	e.fps = min(240, max(1, fps))
}
func (e *windowsEncoder) Backend() string { e.mu.Lock(); defer e.mu.Unlock(); return e.backend }
func (e *windowsEncoder) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.closed {
		e.closed = true
		e.session.Close()
		e.pixels = nil
		e.hevcSets = hevcParameterSets{}
		e.sequence = nil
	}
	return nil
}
func (e *windowsEncoder) Encode(src image.Image, quality int) ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || src == nil {
		return nil, ErrVideoUnavailable
	}
	b := src.Bounds()
	w, h := (b.Dx()+1)&^1, (b.Dy()+1)&^1
	if w < 1 || h < 1 || w > 8192 || h > 8192 || w*h > 32<<20 {
		return nil, ErrVideoUnavailable
	}
	// EncodeCodec 會複製一份交給原生工作者，這裡不必先複製。
	pixels := evenPixels(src, &e.pixels)
	// 零碼率優先使用品質控制；驅動不支援時由同一硬體後端協商備援模式。
	rate := max(0, e.bitrate)
	q := max(1, min(100, quality))
	configuration := [6]int{w, h, rate, e.fps, q, e.gop}
	if configuration != e.configuration {
		e.hevcSets = hevcParameterSets{}
		e.sequence = nil
		e.configuration = configuration
	}
	data, config, backend, err := e.session.EncodeCodec(pixels, rate, e.fps, q, e.gop, int(e.codec))
	if err != nil {
		e.hevcSets = hevcParameterSets{}
		e.sequence = nil
		return nil, err
	}
	e.backend = backend
	if e.codec == WireAV1 {
		return packAV1(data, config, &e.sequence)
	}
	if e.codec == WireHEVC {
		return packHEVC(data, config, &e.hevcSets)
	}
	return packH264(data, config)
}

// hardwareOnly 的 MF session 失敗後由 FFmpeg 接手，避免依賴系統 codec extension。
type windowsDecoder struct {
	session  *winmedia.Session
	cpu      *softwarevideo.Decoder
	mu       sync.Mutex
	backend  string
	policy   optimization.Policy
	codec    WireCodec
	mode     string
	software bool
	hardware hardwareRetry
}

func (d *windowsDecoder) SetDecodePolicy(p optimization.Policy) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.policy = p
}
func newIntraDecoder(codec WireCodec) (IntraDecoder, error) {
	if codec != WireH264 && codec != WireHEVC && codec != WireAV1 {
		return nil, ErrVideoUnavailable
	}
	return &windowsDecoder{codec: codec, mode: "unknown"}, nil
}
func (d *windowsDecoder) Decode(payload []byte) (image.Image, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	key, err := IsKeyframe(d.codec, payload)
	if err != nil {
		return nil, err
	}
	var data []byte
	width, height := 0, 0
	switch d.codec {
	case WireH264:
		data, err = unpackH264(payload)
		if err == nil {
			width, height, err = h264Dimensions(data)
		}
	case WireHEVC:
		data, err = unpackHEVC(payload)
	case WireAV1:
		data = payload
	}
	if err != nil {
		return nil, err
	}
	if d.policy.DecoderDecision(decodePolicyCodec(d.codec), width, height) == "software" {
		d.software = true
	}
	for !d.software {
		if d.session == nil {
			if !key {
				return nil, ErrNeedKeyframe
			}
			d.session, err = winmedia.New(4)
		}
		if err == nil {
			pixels, backend, _, e := d.session.DecodeCodec(data, width, height, int(d.codec))
			if e == nil {
				d.hardware.succeeded()
				d.backend = backend
				d.mode = "hardware"
				return pixels, nil
			}
			err = e
		}
		d.software = !d.hardware.failed()
		if d.software {
			slog.Warn("Windows 硬體解碼失敗，改用軟體解碼", "codec", d.codec, "error", err)
		} else {
			slog.Warn("Windows 硬體解碼中斷，重新建立解碼器", "codec", d.codec, "error", err)
		}
		if d.session != nil {
			d.session.Close()
			d.session = nil
		}
		err = nil
	}
	if d.cpu == nil {
		// 中途切換解碼器沒有先前參考影格，保留退回狀態並要求下一張 key frame。
		if !key {
			return nil, ErrNeedKeyframe
		}
		d.cpu, err = softwarevideo.New(int(d.codec))
		if err != nil {
			return nil, err
		}
	}
	pixels, err := d.cpu.Decode(data)
	if err == nil {
		d.backend = d.cpu.Backend()
		d.mode = "software"
	}
	return pixels, err
}
func (d *windowsDecoder) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.session != nil {
		d.session.Close()
		d.session = nil
	}
	if d.cpu != nil {
		d.cpu.Close()
		d.cpu = nil
	}
	return nil
}
func (d *windowsDecoder) Backend() string { d.mu.Lock(); defer d.mu.Unlock(); return d.backend }
func DecodeIntra(codec WireCodec, payload []byte) (image.Image, error) {
	decoder, err := newIntraDecoder(codec)
	if err != nil {
		return nil, err
	}
	defer decoder.Close()
	return decoder.Decode(payload)
}

func (d *windowsDecoder) DecodingMode() string { d.mu.Lock(); defer d.mu.Unlock(); return d.mode }
