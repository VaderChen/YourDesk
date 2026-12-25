//go:build darwin && cgo

package video

/*
#cgo LDFLAGS: -framework VideoToolbox -framework CoreMedia -framework CoreVideo -framework CoreFoundation
#include "intra_darwin.h"
*/
import "C"

import (
	"fmt"
	"image"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
	"yourdesk/internal/framepool"
	"yourdesk/internal/nativeframe"
	"yourdesk/internal/optimization"
	_ "yourdesk/internal/pixelconv" // 將共用原生標頭納入 Go 建置相依性。
)

var macEncoderStalled, macDecoderStalled [4]atomic.Bool

type nativeIntraEncoder struct {
	mu                         sync.Mutex
	session                    C.VTCompressionSessionRef
	av1Sequence                []byte
	codec                      C.CMVideoCodecType
	width, height              int
	pixels                     *image.RGBA
	converted                  *nativeframe.Frame // 僅在來源不是原生影格時使用。
	sequence                   int64
	keyframes                  keyframeSchedule
	closed                     bool
	bitrate, fps               int
	appliedBitrate, appliedFPS int
	appliedQuality             int
}

func (e *nativeIntraEncoder) Backend() string { return "VideoToolbox 硬體編碼" }

func NewIntraEncoder(codec Codec) (IntraEncoder, error) {
	if codec == CodecSoftwareAV1 {
		return newSoftwareAV1Encoder()
	}
	var kind C.CMVideoCodecType
	switch codec {
	case CodecHardwareAV1:
		kind = C.kCMVideoCodecType_AV1
	case CodecHardwareH264:
		kind = C.kCMVideoCodecType_H264
	case CodecHardwareHEVC:
		kind = C.kCMVideoCodecType_HEVC
	default:
		return nil, ErrVideoUnavailable
	}
	return boundEncoder(&macEncoderStalled[WireForCodec(codec)], func() (IntraEncoder, error) {
		return &nativeIntraEncoder{codec: kind, keyframes: keyframeSchedule{interval: 1}}, nil
	})
}
func (e *nativeIntraEncoder) SetKeyframeInterval(n int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	n = max(1, min(300, n))
	before := e.keyframes.nativeInterval()
	e.keyframes.interval = n
	// 間隔由 keyframes 控制，只有切換逐張關鍵影格時才需要不同的原生工作階段。
	if before != e.keyframes.nativeInterval() && e.session != 0 {
		C.yd_intra_close(e.session)
		e.session = 0
	}
}
func (e *nativeIntraEncoder) RequestKeyframe() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.keyframes.restart(time.Now())
	return true
}
func (e *nativeIntraEncoder) SetRate(bitsPerSecond, fps int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.bitrate, e.fps = max(0, bitsPerSecond), max(1, fps)
}
func (e *nativeIntraEncoder) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	e.pixels = nil
	e.releaseConverted()
	if e.session != 0 {
		C.yd_intra_close(e.session)
		e.session = 0
	}
	return nil
}
func (e *nativeIntraEncoder) Encode(src image.Image, quality int) ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || src == nil {
		return nil, ErrVideoUnavailable
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || w > 8192 || h > 8192 || int64(w)*int64(h) > 32*1024*1024 {
		return nil, fmt.Errorf("影像尺寸不支援")
	}
	// 4:2:0 硬體編碼採偶數尺寸，畫面顯示時依原始尺寸裁切。
	pw, ph := (w+1)&^1, (h+1)&^1
	if e.session == 0 || e.width != pw || e.height != ph {
		e.releaseConverted()
		if e.session != 0 {
			C.yd_intra_close(e.session)
			e.session = 0
		}
		status := C.yd_intra_create(C.int(pw), C.int(ph), e.codec, C.int(e.keyframes.nativeInterval()), &e.session)
		if status != 0 {
			return nil, fmt.Errorf("VideoToolbox 建立硬體編碼器失敗：%d", status)
		}
		e.sequence = 0
		e.keyframes.restart(time.Now())
		e.width, e.height = pw, ph
		e.appliedBitrate, e.appliedFPS, e.appliedQuality = 0, 0, 0
	}
	if e.bitrate > 0 && (e.bitrate != e.appliedBitrate || e.fps != e.appliedFPS) {
		if status := C.yd_intra_rate(e.session, C.int(e.bitrate), C.int(e.fps)); status != 0 {
			return nil, fmt.Errorf("VideoToolbox 設定碼率失敗：%d", status)
		}
		e.appliedBitrate, e.appliedFPS = e.bitrate, e.fps
	}
	fps := e.fps
	if fps < 1 {
		fps = 30
	}
	quality = max(1, min(100, quality))
	if quality != e.appliedQuality {
		C.yd_intra_quality(e.session, C.int(quality))
		e.appliedQuality = quality
	}
	frame, err := e.input(src, pw, ph)
	if err != nil {
		return nil, err
	}
	var output *C.uchar
	var size C.size_t
	e.sequence++
	now := time.Now()
	keyframe, force := e.keyframes.due(now), C.int(0)
	if keyframe {
		force = 1
	}
	status := C.yd_intra_encode(e.session, C.uintptr_t(frame.Handle()), C.int64_t(e.sequence), C.int(fps), force, &output, &size)
	runtime.KeepAlive(frame)
	e.keyframes.encoded(now, keyframe, int(size))
	if output != nil {
		defer C.free(unsafe.Pointer(output))
	}
	if status != 0 || output == nil || size == 0 || uint64(size) > 32*1024*1024 {
		return nil, fmt.Errorf("VideoToolbox 硬體編碼失敗：%d", status)
	}
	data := C.GoBytes(unsafe.Pointer(output), C.int(size))
	if e.codec == C.kCMVideoCodecType_AV1 {
		return packAV1(data, nil, &e.av1Sequence)
	}
	return data, nil
}

// input 返回硬體可直接讀取的緩衝區。擷取影格原樣使用；其他來源補成偶數尺寸後轉換一次。
func (e *nativeIntraEncoder) input(src image.Image, pw, ph int) (*nativeframe.Frame, error) {
	if frame, ok := src.(*nativeframe.Frame); ok && frame.Bounds().Size() == image.Pt(pw, ph) {
		// 持續收到原生影格時不保留轉換用緩衝區。
		e.releaseConverted()
		return frame, nil
	}
	if e.converted == nil {
		var err error
		if e.converted, err = nativeframe.New(pw, ph); err != nil {
			return nil, err
		}
	}
	if err := e.converted.Write(evenPixels(src, &e.pixels)); err != nil {
		return nil, err
	}
	return e.converted, nil
}

func (e *nativeIntraEncoder) releaseConverted() {
	if e.converted != nil {
		e.converted.Release()
		e.converted = nil
	}
}

func DecodeIntra(codec WireCodec, payload []byte) (image.Image, error) {
	d, err := newIntraDecoder(codec)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	img, err := d.Decode(payload)
	return img, err
}

type platformDecoder struct {
	native C.yd_decoder
	codec  WireCodec
	mode   string
	policy []C.yd_decode_policy
}

func (d *platformDecoder) SetDecodePolicy(p optimization.Policy) {
	d.policy = nil
	for _, entry := range p.Decoders {
		if entry.Codec != decodePolicyCodec(d.codec) {
			continue
		}
		mode := 0
		switch entry.Mode {
		case "hardware":
			mode = 1
		case "software":
			mode = -1
		case "unavailable":
			mode = -2
		}
		d.policy = append(d.policy, C.yd_decode_policy{width: C.int(entry.Width), height: C.int(entry.Height), mode: C.int(mode)})
	}
}

func newIntraDecoder(codec WireCodec) (IntraDecoder, error) {
	if codec != WireH264 && codec != WireHEVC && codec != WireAV1 {
		return nil, ErrVideoUnavailable
	}
	return boundDecoder(&macDecoderStalled[codec], func() (IntraDecoder, error) {
		if codec == WireAV1 {
			return &macAV1Decoder{}, nil
		}
		return &platformDecoder{codec: codec}, nil
	})
}
func (d *platformDecoder) Close() error         { C.yd_decoder_close(&d.native); return nil }
func (d *platformDecoder) Backend() string      { return "VideoToolbox / " + d.mode }
func (d *platformDecoder) DecodingMode() string { return d.mode }
func (d *platformDecoder) Decode(payload []byte) (image.Image, error) {
	im, mode, err := d.decode(payload)
	d.mode = mode
	return im, err
}
func decodeIntraStatus(codec WireCodec, payload []byte) (image.Image, string, error) {
	if codec == WireAV1 {
		d, err := newIntraDecoder(codec)
		if err != nil {
			return nil, "unknown", err
		}
		defer d.Close()
		im, err := d.Decode(payload)
		return im, "software", err
	}
	d := &platformDecoder{codec: codec}
	defer d.Close()
	return d.decode(payload)
}
func (d *platformDecoder) decode(payload []byte) (image.Image, string, error) {
	codec := d.codec
	if len(payload) == 0 || len(payload) > 32*1024*1024 {
		return nil, "unknown", fmt.Errorf("無效壓縮影格")
	}
	var kind C.CMVideoCodecType
	switch codec {
	case WireH264:
		kind = C.kCMVideoCodecType_H264
	case WireHEVC:
		kind = C.kCMVideoCodecType_HEVC
	default:
		return nil, "unknown", ErrVideoUnavailable
	}
	var output C.CVPixelBufferRef
	var w, h, hardware C.int
	var policy *C.yd_decode_policy
	if len(d.policy) > 0 {
		policy = &d.policy[0]
	}
	status := C.yd_intra_decode(&d.native, kind, (*C.uchar)(unsafe.Pointer(&payload[0])), C.size_t(len(payload)), policy, C.int(len(d.policy)), &output, &w, &h, &hardware)
	if output != 0 {
		defer C.yd_pixel_close(C.uintptr_t(output))
	}
	if status != 0 || output == 0 {
		return nil, "unknown", fmt.Errorf("VideoToolbox 解碼失敗：%d", status)
	}
	mode := "unknown"
	if hardware == 1 {
		mode = "hardware"
	} else if hardware == 0 {
		mode = "software"
	}
	frame := framepool.Get(int(w), int(h))
	if status = C.yd_decoded_copy(C.uintptr_t(output), (*C.uchar)(unsafe.Pointer(&frame.Pix[0])), C.size_t(len(frame.Pix))); status != 0 {
		return nil, "unknown", fmt.Errorf("VideoToolbox 像素轉換失敗：%d", status)
	}
	return frame, mode, nil
}
