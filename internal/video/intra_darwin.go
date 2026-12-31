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
	job                        *C.yd_encode_job
	waiter                     *nativeWaiter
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
	e.keyframes.request()
	return true
}
func (e *nativeIntraEncoder) SetStill(still bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.keyframes.still = still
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
	if e.job != nil {
		C.free(unsafe.Pointer(e.job))
		e.waiter.close()
		e.job, e.waiter = nil, nil
	}
	return nil
}

// run 在系統執行緒上編碼並等待完成。
func (e *nativeIntraEncoder) run(frame *nativeframe.Frame, fps int, keyframe C.int) (*C.yd_encode_job, error) {
	if e.job == nil {
		var err error
		if e.waiter, err = newNativeWaiter(); err != nil {
			return nil, err
		}
		e.job = (*C.yd_encode_job)(C.calloc(1, C.sizeof_yd_encode_job))
		e.job.signal = C.int(e.waiter.signal.Fd())
	}
	j := e.job
	j.session, j.pixel, j.sequence, j.fps, j.keyframe = e.session, C.uintptr_t(frame.Handle()), C.int64_t(e.sequence), C.int(fps), keyframe
	C.yd_encode_start(j)
	e.waiter.wait()
	runtime.KeepAlive(frame)
	return j, nil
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
		e.keyframes.request()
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
	e.sequence++
	now := time.Now()
	keyframe, force := e.keyframes.due(now), C.int(0)
	if keyframe {
		force = 1
	}
	job, err := e.run(frame, fps, force)
	if err != nil {
		return nil, err
	}
	status, output, size := job.status, job.output, job.size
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

type platformDecoder struct {
	job    *C.yd_decode_job
	waiter *nativeWaiter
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
func (d *platformDecoder) Close() error {
	if d.job != nil {
		C.yd_decoder_close(&d.job.decoder)
		C.free(unsafe.Pointer(d.job))
		d.waiter.close()
		d.job, d.waiter = nil, nil
	}
	return nil
}

// run 在系統執行緒上解碼並等待完成。
func (d *platformDecoder) run(kind C.CMVideoCodecType, payload []byte) (*C.yd_decode_job, error) {
	if d.job == nil {
		var err error
		if d.waiter, err = newNativeWaiter(); err != nil {
			return nil, err
		}
		d.job = (*C.yd_decode_job)(C.calloc(1, C.sizeof_yd_decode_job))
		d.job.signal = C.int(d.waiter.signal.Fd())
	}
	var pinned runtime.Pinner
	defer pinned.Unpin()
	j := d.job
	pinned.Pin(&payload[0])
	j.codec, j.data, j.length = kind, (*C.uchar)(unsafe.Pointer(&payload[0])), C.size_t(len(payload))
	j.policy, j.policyCount = nil, C.int(len(d.policy))
	if len(d.policy) > 0 {
		pinned.Pin(&d.policy[0])
		j.policy = &d.policy[0]
	}
	C.yd_decode_start(j)
	d.waiter.wait()
	j.data, j.policy = nil, nil
	return j, nil
}
func (d *platformDecoder) Backend() string      { return "VideoToolbox / " + d.mode }
func (d *platformDecoder) DecodingMode() string { return d.mode }
func (d *platformDecoder) Decode(payload []byte) (image.Image, error) {
	im, mode, err := d.decode(payload, false)
	d.mode = mode
	return im, err
}
func (d *platformDecoder) DecodeNative(payload []byte) (image.Image, error) {
	im, mode, err := d.decode(payload, true)
	d.mode = mode
	return im, err
}
func (d *platformDecoder) decode(payload []byte, native bool) (image.Image, string, error) {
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
	job, err := d.run(kind, payload)
	if err != nil {
		return nil, "unknown", err
	}
	status, output, w, h, hardware := job.status, job.image, job.width, job.height, job.hardware
	if status != 0 || output == 0 {
		if output != 0 {
			C.yd_pixel_close(C.uintptr_t(output))
		}
		return nil, "unknown", fmt.Errorf("VideoToolbox 解碼失敗：%d", status)
	}
	mode := "unknown"
	if hardware == 1 {
		mode = "hardware"
	} else if hardware == 0 {
		mode = "software"
	}
	if native {
		frame, err := nativeframe.Adopt(uintptr(output))
		if err != nil {
			return nil, "unknown", fmt.Errorf("VideoToolbox 影像格式不符：%w", err)
		}
		return frame, mode, nil
	}
	defer C.yd_pixel_close(C.uintptr_t(output))
	frame := framepool.Get(int(w), int(h))
	if status = C.yd_decoded_copy(C.uintptr_t(output), (*C.uchar)(unsafe.Pointer(&frame.Pix[0])), C.size_t(len(frame.Pix))); status != 0 {
		return nil, "unknown", fmt.Errorf("VideoToolbox 像素轉換失敗：%d", status)
	}
	return frame, mode, nil
}
