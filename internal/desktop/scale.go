package desktop

import (
	"image"
	"log/slog"
	"math"
	"time"

	"golang.org/x/image/draw"

	"yourdesk/internal/framepool"
	"yourdesk/internal/nativeframe"
)

// gpuScaler 是各平台的原生縮圖；macOS 對較小的來源改用 CPU 向量指令，不啟用 GPU。
type gpuScaler interface {
	Scale(*image.RGBA, *image.RGBA) error
	Close()
}

// frameScaler 直接縮放系統影像緩衝區；reuse 是前一次的輸出，尺寸不同時由實作替換。
// 來源不是原生影格時 handled 為 false。
type frameScaler interface {
	ScaleFrame(src, reuse image.Image, width, height int) (out image.Image, handled bool, err error)
}

// StreamScaler 在編碼前等比例縮小，重用輸出緩衝；不放大來源。
type StreamScaler struct {
	buffer  *image.RGBA
	frame   image.Image // 原生縮圖輸出，由本物件持有。
	gpu     gpuScaler
	retryAt time.Time
	warned  bool
}

func (s *StreamScaler) Close() {
	if s.gpu != nil {
		s.gpu.Close()
		s.gpu = nil
	}
	s.Reset()
}

func (s *StreamScaler) Reset() {
	s.buffer = nil
	s.releaseFrame()
}

func (s *StreamScaler) releaseFrame() {
	if s.frame != nil {
		framepool.Put(s.frame)
		s.frame = nil
	}
}

// 前一次輸出已由編碼端用完，可直接覆寫。
func (s *StreamScaler) scaleFrame(src image.Image, w, h int) image.Image {
	scaler, ok := s.gpu.(frameScaler)
	if !ok {
		return nil
	}
	out, handled, err := scaler.ScaleFrame(src, s.frame, w, h)
	if err != nil || !handled {
		return nil // 沿用下方的 RGBA 路徑，它有自己的失敗備援。
	}
	if out != s.frame {
		s.releaseFrame()
		s.frame = out
	}
	s.buffer = nil
	return out
}
func (s *StreamScaler) Scale(src image.Image, width, height int) image.Image {
	bounds := src.Bounds()
	if width < 1 || height < 1 || bounds.Empty() {
		return src
	}
	scale := math.Min(1, math.Min(float64(width)/float64(bounds.Dx()), float64(height)/float64(bounds.Dy())))
	if scale >= 1 {
		s.Reset()
		return src
	}
	w, h := max(1, int(float64(bounds.Dx())*scale)), max(1, int(float64(bounds.Dy())*scale))
	rect := image.Rect(0, 0, w, h)
	s.ensureGPU()
	if out := s.scaleFrame(src, w, h); out != nil {
		return out
	}
	src = nativeframe.Pixels(src)
	if s.buffer == nil || s.buffer.Bounds() != rect {
		s.buffer = image.NewRGBA(rect)
	}
	if rgba, ok := src.(*image.RGBA); ok && s.gpu != nil && len(rgba.Pix) >= rgba.Stride*rgba.Bounds().Dy() {
		err := s.gpu.Scale(rgba, s.buffer)
		if err == nil {
			s.releaseFrame()
			return s.buffer
		}
		s.gpu.Close()
		s.gpu = nil
		s.fallback(err)
	}
	draw.ApproxBiLinear.Scale(s.buffer, rect, src, bounds, draw.Src, nil)
	return s.buffer
}

func (s *StreamScaler) ensureGPU() {
	if s.gpu != nil || !time.Now().After(s.retryAt) {
		return
	}
	gpu, err := newGPUScaler()
	if err != nil {
		s.fallback(err)
		return
	}
	s.gpu, s.warned = gpu, false
	slog.Info("串流縮圖使用系統加速")
}

func (s *StreamScaler) fallback(err error) {
	s.retryAt = time.Now().Add(30 * time.Second)
	if !s.warned {
		slog.Warn("GPU 縮圖不可用，改用 CPU 備援", "error", err)
		s.warned = true
	}
}
