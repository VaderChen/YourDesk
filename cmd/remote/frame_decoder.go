package main

import (
	"context"
	"errors"
	"image"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"yourdesk/internal/authlog"
	"yourdesk/internal/nativeframe"
	"yourdesk/internal/video"
)

type videoDecoder interface {
	Decode(video.WireCodec, []byte) (image.Image, error)
	Interrupt()
	Close()
	Backend() string
	DecodingMode() string
}

var errNativePixels = errors.New("無法讀取解碼後的影像緩衝區")

// nativeSession 讓解碼器直接交出系統影像緩衝區，由 show 更新目前的影格。
type nativeSession struct{ *video.DecodeSession }

func (s nativeSession) Decode(codec video.WireCodec, payload []byte) (image.Image, error) {
	return s.DecodeNative(codec, payload)
}

// frameDecoder 依序解碼收到的影格並更新 game 的畫面。decode 只由佇列的工作者呼叫；
// 其餘方法可由任何 goroutine 呼叫。
type frameDecoder struct {
	ctx      context.Context
	game     *game
	jpeg     video.JPEGDecoder
	video    videoDecoder
	recovery *frameRecovery
	stats    viewerPipelineStats
	load     decodeLoad
	refresh  chan struct{} // 停用過慢的格式後，不等下一秒就重新公告。
	shown    func()        // 第一張影格已可顯示。

	videoFailed  atomic.Bool // 影片格式無法解碼，本次連線只接受 JPEG。
	jpegFrames   jpegContinuity
	lastSequence uint64 // 上一張影片影格；0 表示沒有可延續的影格。
	lastDisplay  int
	backend      string

	status struct {
		sync.Mutex
		wire    byte
		codec   string
		mode    string
		sources map[byte]string
	}
}

func newFrameDecoder(ctx context.Context, g *game, jpeg video.JPEGDecoder, shown func()) *frameDecoder {
	d := &frameDecoder{ctx: ctx, game: g, jpeg: jpeg, video: nativeSession{new(video.DecodeSession)}, recovery: newFrameRecovery(), refresh: make(chan struct{}, 1), shown: shown}
	d.status.mode, d.status.sources = "unknown", map[byte]string{}
	return d
}

func (d *frameDecoder) close() {
	d.video.Close()
	d.jpeg.Close()
}

// decode 處理一張影格。無法延續時要求完整影格，在此之前保留原本的畫面。
func (d *frameDecoder) decode(f receivedFrame) {
	d.game.mu.RLock()
	ignored := d.ignored(f)
	d.game.mu.RUnlock()
	if ignored || d.load.blocked(f.Codec) {
		return
	}
	started := time.Now()
	defer func() {
		d.stats.decodeNanos.Add(uint64(time.Since(started)))
		d.stats.attempts.Add(1)
	}()
	var img image.Image
	var mode string
	if f.Codec == 0 {
		img, mode = d.decodeJPEG(f)
	} else {
		img, mode = d.decodeVideo(f)
	}
	if img == nil {
		return
	}
	d.stats.decoded.Add(1)
	d.status.Lock()
	d.status.wire, d.status.mode = f.Codec, mode
	d.status.codec = map[byte]string{0: "JPEG", 1: "H.264", 2: "HEVC", 3: "AV1"}[f.Codec]
	d.status.Unlock()
	if native, ok := img.(nativePicture); ok {
		defer native.Release()
	}
	if d.show(f, img) {
		d.shown()
	} else {
		d.jpegFrames.valid = false // 這一塊沒有疊上，後面的區塊也不可再疊。
	}
}

// ignored 判斷影格是否不屬於目前的視野，呼叫端須持有 game.mu。切換視野期間一律不顯示，
// 但切換可能失敗而沿用原本的視野，新視野的完整影格也可能比回覆早到；先記下需要補送，
// 切換結束後才要求，否則桌面靜止時會停在舊畫面。
func (d *frameDecoder) ignored(f receivedFrame) bool {
	g := d.game
	if g.agentViewChanging && f.ViewID >= g.agentViewID {
		d.recovery.request()
	}
	return d.ctx.Err() != nil || g.agentViewChanging || g.agentPaused || f.ViewID != g.agentViewID
}

func (d *frameDecoder) decodeJPEG(f receivedFrame) (image.Image, string) {
	d.video.Close()
	d.lastSequence = 0
	allow, gap := d.jpegFrames.accept(f.Frame, d.recovery.pending())
	if gap {
		d.stats.gaps.Add(1)
	}
	if !allow {
		d.stats.waiting.Add(1)
		d.recovery.request()
		return nil, ""
	}
	started := time.Now()
	img, err := d.jpeg.Decode(f.JPEG)
	cost := time.Since(started)
	d.measure(cost)
	if err != nil {
		d.jpegFrames.valid = false
		d.recovery.request()
		d.reportFailure(err)
		return nil, ""
	}
	mode := "software"
	if d.jpeg.Hardware() {
		mode = "hardware"
	}
	d.observe(f.Codec, mode, cost)
	return img, mode
}

func (d *frameDecoder) decodeVideo(f receivedFrame) (image.Image, string) {
	d.jpegFrames = jpegContinuity{}
	if d.lastSequence != 0 && int(f.Display) != d.lastDisplay {
		d.video.Close()
		d.stats.gaps.Add(1)
	} else if d.lastSequence != 0 && f.Sequence != d.lastSequence+1 {
		d.video.Interrupt()
		d.stats.gaps.Add(1)
	}
	d.lastSequence, d.lastDisplay = f.Sequence, int(f.Display)
	started := time.Now()
	img, err := d.video.Decode(video.WireCodec(f.Codec), f.JPEG)
	cost := time.Since(started)
	d.measure(cost)
	if err != nil {
		keyframe, _ := video.IsKeyframe(video.WireCodec(f.Codec), f.JPEG)
		if errors.Is(err, video.ErrNeedKeyframe) || !keyframe {
			d.stats.waiting.Add(1)
			d.recovery.request()
			return nil, ""
		}
		d.videoFailed.Store(true)
		d.reportFailure(err)
		return nil, ""
	}
	if backend := d.video.Backend(); backend != d.backend {
		d.backend = backend
		slog.Info("遠端顯示 實際影片解碼後端", "backend", backend)
	}
	mode := d.video.DecodingMode()
	d.observe(f.Codec, mode, cost)
	return img, mode
}

func (d *frameDecoder) measure(cost time.Duration) {
	d.stats.codecNanos.Add(uint64(cost))
	d.stats.codecCalls.Add(1)
}

func (d *frameDecoder) reportFailure(err error) {
	d.stats.failed.Add(1)
	slog.Warn("decode frame", "error", err)
}

// observe 記錄解碼方式，並在持續過慢時停用該格式。
func (d *frameDecoder) observe(codec byte, mode string, cost time.Duration) {
	d.stats.decodeMode.Store(map[string]uint32{"software": 1, "hardware": 2}[mode])
	if !d.load.observe(codec, mode, cost) {
		return
	}
	d.stats.overloads.Add(1)
	authlog.Event("viewer-codec-overload", map[string]any{"codec": codec, "decodeMode": mode, "decodeMs": cost.Milliseconds()})
	slog.Warn("遠端顯示 持續解碼過慢且佇列滿載，本次連線切換其他編碼", "codec", codec, "mode", mode, "decodeMs", cost.Milliseconds())
	d.recovery.request()
	select {
	case d.refresh <- struct{}{}:
	default:
	}
}

// show 將解碼結果合成到畫面；解碼期間視野或螢幕可能已經改變，沒有採用時回傳 false。
func (d *frameDecoder) show(f receivedFrame, img image.Image) bool {
	g := d.game
	g.mu.Lock()
	if d.ignored(f) {
		g.mu.Unlock()
		return false
	}
	if !f.Keyframe && g.frameSize() != image.Pt(int(f.Width), int(f.Height)) {
		g.mu.Unlock()
		d.recovery.request()
		return false
	}
	if skip, missed := g.skipDisplayFrame(f.Frame); skip {
		g.mu.Unlock()
		if missed {
			d.recovery.request()
		}
		return false
	}
	if f.Keyframe {
		g.displayPending, g.skippedDisplay = false, 0
	}
	// 繪圖、截圖、補幀與超解析度都在 g.mu 內複製像素，換下的影格可交還重用。
	bounds := image.Rect(0, 0, int(f.Width), int(f.Height))
	var changed changedRows
	if native, ok := img.(nativePicture); ok && f.X == 0 && f.Y == 0 && img.Bounds() == bounds {
		if g.holdPicture(native) {
			changed = allRows(bounds.Dy())
		} else if changed, ok = g.mergePicture(native, bounds); !ok {
			g.mu.Unlock()
			d.reportFailure(errNativePixels)
			if f.Keyframe {
				d.videoFailed.Store(true) // 再要求關鍵影格也讀不到像素，改收 JPEG。
			}
			d.recovery.request()
			return false
		}
	} else {
		g.frame, changed = replaceDecodedFrame(g.pixels(), nativeframe.Pixels(img), bounds, int(f.X), int(f.Y), f.Keyframe)
	}
	g.changed |= changed
	g.dirty = g.dirty || changed != 0 || g.frameDisplay != f.Display || g.frameViewID != f.ViewID
	g.frameViewID = f.ViewID
	g.frameDisplay = f.Display
	g.width, g.height = int(f.Width), int(f.Height)
	g.mu.Unlock()
	g.frameArrived()
	if f.Keyframe {
		restored := d.recovery.complete(f.recoveryEpoch)
		if f.Codec == 0 {
			d.jpegFrames.valid = restored
		}
	}
	return true
}

// decoders 回傳目前可接收的影片格式；unknown 為真時探測尚未完成。
func (d *frameDecoder) decoders(softwareOnly bool) (codecs []byte, unknown bool) {
	if !softwareOnly {
		codecs, unknown = probedCodecs()
	}
	if d.videoFailed.Load() {
		codecs = nil
	}
	return d.load.available(codecs), unknown
}

// sourceMode 記錄被控端某種格式的編碼方式。
func (d *frameDecoder) sourceMode(codec byte, mode string) {
	if codec <= byte(video.WireAV1) && (mode == "hardware" || mode == "software") {
		d.status.Lock()
		d.status.sources[codec] = mode
		d.status.Unlock()
	}
}

// codecStatus 回傳正在接收的格式、來源的編碼方式與這一端的解碼方式。
func (d *frameDecoder) codecStatus() (codec, source, mode string) {
	d.status.Lock()
	defer d.status.Unlock()
	return d.status.codec, sourceEncodingMode(d.status.wire, d.status.sources[d.status.wire]), d.status.mode
}
