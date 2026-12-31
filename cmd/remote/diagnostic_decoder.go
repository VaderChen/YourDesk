package main

import (
	"context"
	"errors"
	"image"
	"sync/atomic"
	"time"

	"yourdesk/internal/framepool"
	"yourdesk/internal/p2p"
	"yourdesk/internal/streamconfig"
	"yourdesk/internal/video"
)

// diagnosticDecoder 解碼測速收到的影格，只計數而不顯示。decode 只由佇列的工作者呼叫。
type diagnosticDecoder struct {
	jpeg     video.JPEGDecoder
	video    videoDecoder
	recovery *frameRecovery
	stats    viewerPipelineStats
	failed   atomic.Bool   // 影片格式無法解碼，之後只接受 JPEG。
	first    chan struct{} // 已成功解碼第一張影格。

	lastSequence uint64 // 上一張影片影格；0 表示沒有可延續的影格。
	lastDisplay  int
}

// 與實際觀看相同，不把解碼結果複製成像素；5K 螢幕每張約 14 MB，測速用不到。
func newDiagnosticDecoder(jpeg video.JPEGDecoder) *diagnosticDecoder {
	return &diagnosticDecoder{jpeg: jpeg, video: nativeSession{new(video.DecodeSession)}, recovery: newFrameRecovery(), first: make(chan struct{}, 1)}
}

func (d *diagnosticDecoder) close() {
	d.video.Close()
	d.jpeg.Close()
}

// announcement 是目前可接收的格式；第二個值為 false 時還不能公告。
func (d *diagnosticDecoder) announcement(softwareOnly bool) (p2p.VideoCapabilities, bool) {
	if softwareOnly || d.failed.Load() {
		return videoAnnouncement(nil, false)
	}
	return videoAnnouncement(probedCodecs())
}

// receive 將收到的影格交給 submit 排入佇列；滿載而略過時，之後的影格無法延續，須要求完整影格。
func (d *diagnosticDecoder) receive(f p2p.Frame, submit func(receivedFrame) bool) {
	d.stats.received.Add(1)
	d.stats.wire.Store(uint32(f.Codec))
	d.recovery.submit(f, submit)
}

func (d *diagnosticDecoder) decode(f receivedFrame) {
	started := time.Now()
	defer func() {
		d.stats.decodeNanos.Add(uint64(time.Since(started)))
		d.stats.attempts.Add(1)
	}()
	var img image.Image
	var err error
	if f.Codec == 0 {
		d.video.Close()
		d.lastSequence = 0
		img, err = d.jpeg.Decode(f.JPEG)
	} else {
		if d.lastSequence != 0 && f.Display != d.lastDisplay {
			d.video.Close()
			d.stats.gaps.Add(1)
		} else if d.lastSequence != 0 && f.Sequence != d.lastSequence+1 {
			d.video.Interrupt()
			d.stats.gaps.Add(1)
		}
		d.lastSequence, d.lastDisplay = f.Sequence, f.Display
		img, err = d.video.Decode(video.WireCodec(f.Codec), f.JPEG)
		key, _ := video.IsKeyframe(video.WireCodec(f.Codec), f.JPEG)
		if errors.Is(err, video.ErrNeedKeyframe) || err != nil && !key {
			// 被控端不會自行重送；沒有要求時，之後約 30 秒都無法解碼，測速結果接近 0。
			d.stats.waiting.Add(1)
			d.recovery.request()
			return
		}
		if err != nil {
			d.failed.Store(true)
		}
	}
	if err != nil {
		d.stats.failed.Add(1)
		return
	}
	d.stats.decoded.Add(1)
	framepool.Put(img)
	d.recovery.complete(f.recoveryEpoch) // 能夠解碼就已可延續；測速不合成畫面，JPEG 區塊之間沒有相依。
	select {
	case d.first <- struct{}{}:
	default:
	}
}

// recover 在需要時向被控端要求完整影格，直到 ctx 結束。
func (d *diagnosticDecoder) recover(ctx context.Context, peer *p2p.Peer) {
	d.recovery.run(ctx, func(ctx context.Context) {
		if peer.SupportsCommand("video.keyframe") {
			_, _ = peer.CallCommand(ctx, "video.keyframe")
		}
	})
}

// diagnosticSettings 產生測速期間定期送出的串流設定。
type diagnosticSettings struct{ last streamconfig.Request }

// next 在內容改變時遞增序號；被控端把相同序號視為重送而忽略，自動設定暫時提高的上限就不會生效。
func (s *diagnosticSettings) next(c *streamconfig.Capabilities) *streamconfig.Request {
	request := streamconfig.Compose("standard", 8192, 8192, false)
	applySourceFPSLimit(&request, c)
	applyKeyframeInterval(&request, c)
	request.SessionID, request.Revision = c.SessionID, s.last.Revision
	if request != s.last {
		request.Revision++
		s.last = request
	}
	return &request
}
