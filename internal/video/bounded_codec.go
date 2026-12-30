package video

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"yourdesk/internal/nativeframe"
	"yourdesk/internal/optimization"
	"yourdesk/internal/ownedworker"
)

const nativeCodecTimeout = 5 * time.Second

type codecOutput struct {
	image         image.Image
	data          []byte
	backend, mode string
	err           error
}
type codecReport struct{ backend, mode string }
type codecResource interface{ Close() error }

// 輸入先移交獨立副本，資源僅由原生工作者操作與回收；逾時後不強制
// 銷毀仍在驅動內的 session，也不在同一後端反覆建立停滯執行緒。
type boundedCodec[T codecResource] struct {
	worker  *ownedworker.Worker[T, codecOutput]
	stalled *atomic.Bool
	report  atomic.Pointer[codecReport]
}

func newBoundedCodec[T codecResource](stalled *atomic.Bool, create func() (T, error)) (*boundedCodec[T], error) {
	if stalled.Load() {
		return nil, fmt.Errorf("原生影音後端已因逾時停用，本次程序使用其他編解碼備援")
	}
	ctx, cancel := context.WithTimeout(context.Background(), nativeCodecTimeout)
	defer cancel()
	w, err := ownedworker.New[T, codecOutput](ctx, create, func(resource T) { _ = resource.Close() })
	if err != nil {
		if errors.Is(err, ownedworker.ErrStalled) {
			stalled.Store(true)
		}
		return nil, err
	}
	return &boundedCodec[T]{worker: w, stalled: stalled}, nil
}
func (c *boundedCodec[T]) call(run func(T) codecOutput) codecOutput {
	ctx, cancel := context.WithTimeout(context.Background(), nativeCodecTimeout)
	defer cancel()
	r, err := c.worker.Call(ctx, run)
	if err != nil {
		if errors.Is(err, ownedworker.ErrStalled) {
			c.stalled.Store(true)
		}
		return codecOutput{err: err}
	}
	if r.backend != "" || r.mode != "" {
		c.report.Store(&codecReport{r.backend, r.mode})
	}
	return r
}
func (c *boundedCodec[T]) Close() error {
	if errors.Is(c.worker.Err(), ownedworker.ErrStalled) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := c.worker.Close(ctx)
	if err != nil {
		c.stalled.Store(true)
	}
	return err
}
func (c *boundedCodec[T]) Backend() string {
	if r := c.report.Load(); r != nil {
		return r.backend
	}
	return "unknown"
}
func (c *boundedCodec[T]) DecodingMode() string {
	if r := c.report.Load(); r != nil {
		return r.mode
	}
	return "unknown"
}

type boundedDecoder struct{ *boundedCodec[IntraDecoder] }

func boundDecoder(stalled *atomic.Bool, create func() (IntraDecoder, error)) (IntraDecoder, error) {
	c, err := newBoundedCodec(stalled, create)
	if err != nil {
		return nil, err
	}
	return &boundedDecoder{c}, nil
}
func (d *boundedDecoder) Decode(payload []byte) (image.Image, error) {
	return d.decode(payload, IntraDecoder.Decode)
}

func (d *boundedDecoder) DecodeNative(payload []byte) (image.Image, error) {
	return d.decode(payload, func(resource IntraDecoder, payload []byte) (image.Image, error) {
		if value, ok := resource.(nativeDecoder); ok {
			return value.DecodeNative(payload)
		}
		return resource.Decode(payload)
	})
}

func (d *boundedDecoder) decode(payload []byte, run func(IntraDecoder, []byte) (image.Image, error)) (image.Image, error) {
	if len(payload) == 0 || len(payload) > 32<<20 {
		return nil, ErrVideoUnavailable
	}
	payload = slices.Clone(payload)
	r := d.call(func(resource IntraDecoder) codecOutput {
		img, err := run(resource, payload)
		backend, mode := "unknown", "unknown"
		if value, ok := resource.(BackendReporter); ok {
			backend = value.Backend()
		}
		if value, ok := resource.(interface{ DecodingMode() string }); ok {
			mode = value.DecodingMode()
		}
		return codecOutput{image: img, backend: backend, mode: mode, err: err}
	})
	return r.image, r.err
}
func (d *boundedDecoder) SetDecodePolicy(p optimization.Policy) {
	p.Decoders = slices.Clone(p.Decoders)
	d.call(func(resource IntraDecoder) codecOutput {
		if value, ok := resource.(interface{ SetDecodePolicy(optimization.Policy) }); ok {
			value.SetDecodePolicy(p)
		}
		return codecOutput{}
	})
}

type boundedEncoder struct {
	*boundedCodec[IntraEncoder]
	// 工作者與呼叫端常在不同 P；sync.Pool 的私有槽無法跨 P 取回，會反覆配置整張影格。
	pixels atomic.Pointer[image.RGBA]

	// 設定隨下一次編碼一起套用。呼叫端每張影格都會重設，逐項交給工作者要各切換一次執行緒。
	mu      sync.Mutex
	wanted  encoderSettings
	applied encoderSettings // 只由工作者存取。
}

// encoderSettings 的 interval 與 fps 為零代表尚未設定，沿用編碼器的預設值。
type encoderSettings struct {
	interval, rate, fps int
	still               bool
}

func (e *boundedEncoder) apply(resource IntraEncoder, s encoderSettings) {
	if value, ok := resource.(GOPEncoder); ok && s.interval != e.applied.interval {
		value.SetKeyframeInterval(s.interval)
	}
	if value, ok := resource.(RateEncoder); ok && (s.rate != e.applied.rate || s.fps != e.applied.fps) {
		value.SetRate(s.rate, s.fps)
	}
	if value, ok := resource.(StillEncoder); ok && s.still != e.applied.still {
		value.SetStill(s.still)
	}
	e.applied = s
}

func (e *boundedEncoder) change(update func(*encoderSettings)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	update(&e.wanted)
}

func boundEncoder(stalled *atomic.Bool, create func() (IntraEncoder, error)) (IntraEncoder, error) {
	c, err := newBoundedCodec(stalled, create)
	if err != nil {
		return nil, err
	}
	return &boundedEncoder{boundedCodec: c}, nil
}
func (e *boundedEncoder) Encode(src image.Image, quality int) ([]byte, error) {
	if src == nil {
		return nil, ErrVideoUnavailable
	}
	b := src.Bounds()
	if b.Dx() < 1 || b.Dy() < 1 || b.Dx() > 8192 || b.Dy() > 8192 || int64(b.Dx())*int64(b.Dy()) > 32<<20 {
		return nil, ErrVideoUnavailable
	}
	// 原生影格由工作者持有自己的參考；其他影像才需要複製整張像素。
	input, release := nativeframe.Share(src)
	if input == nil {
		copy := e.pixels.Swap(nil)
		if copy == nil || copy.Bounds().Size() != b.Size() {
			copy = image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		}
		draw.Draw(copy, copy.Bounds(), src, b.Min, draw.Src)
		input, release = copy, func() { e.pixels.Store(copy) }
	}
	e.mu.Lock()
	settings := e.wanted
	e.mu.Unlock()
	r := e.call(func(resource IntraEncoder) codecOutput {
		defer release()
		e.apply(resource, settings)
		data, err := resource.Encode(input, quality)
		backend := "unknown"
		if value, ok := resource.(BackendReporter); ok {
			backend = value.Backend()
		}
		return codecOutput{data: data, backend: backend, err: err}
	})
	return r.data, r.err
}
func (e *boundedEncoder) RequestKeyframe() bool {
	r := e.call(func(resource IntraEncoder) codecOutput {
		value, ok := resource.(KeyframeEncoder)
		if !ok || !value.RequestKeyframe() {
			return codecOutput{err: ErrVideoUnavailable}
		}
		return codecOutput{}
	})
	return r.err == nil
}
func (e *boundedEncoder) SetStill(still bool) {
	e.change(func(s *encoderSettings) { s.still = still })
}
func (e *boundedEncoder) SetRate(rate, fps int) {
	e.change(func(s *encoderSettings) { s.rate, s.fps = rate, fps })
}
func (e *boundedEncoder) SetKeyframeInterval(gop int) {
	e.change(func(s *encoderSettings) { s.interval = gop })
}
