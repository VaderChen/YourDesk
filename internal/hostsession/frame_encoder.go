package hostsession

import (
	"image"
	"log/slog"
	"time"
	"yourdesk/internal/desktop"
	"yourdesk/internal/framepool"
	"yourdesk/internal/optimization"
	"yourdesk/internal/p2p"
	"yourdesk/internal/streamconfig"
	"yourdesk/internal/streampipeline"
	"yourdesk/internal/video"
)

const (
	// 送出第一張畫面前，等待連線端公告解碼能力的時間。
	codecAnnounceWait = 500 * time.Millisecond
	// 切換螢幕或視野後隔這麼久多送一次完整影格。舊版連線端可能略過第一張，而且不會自行要求。
	viewConfirm = 2 * time.Second
)

// frameEncoder 是串流的編碼階段：套用連線端的設定、縮放、選擇編碼器並產生待送影格。
// 除了 settings，所有狀態都只由編碼工作者使用。
type frameEncoder struct {
	settings *viewerSettings
	options  Options
	policy   optimization.Policy
	jpeg     video.JPEGEncoder
	baseFPS  int
	control  func(p2p.Control) error
	setFPS   func(int) // 通知擷取階段改變速度。
	// 測試以模擬編碼器替換。
	create   func(video.Codec) (video.IntraEncoder, error)
	supports func(video.Codec) bool

	config  streamconfig.Request
	fps     int
	quality int
	scaler  desktop.StreamScaler
	size    image.Point // 縮放後的影像尺寸。
	source  image.Point // 上一張來源畫面的尺寸。

	// 以下由 restart 一起重設；video 為 nil 時使用 JPEG。
	video    video.IntraEncoder
	wire     video.WireCodec
	jpegKeys jpegKeyframes

	codec           video.Codec // video 使用的編碼器。
	failures        codecFailures
	still           bool   // 已告知 video 內容沒有變動。
	content         uint64 // 上一張影片影格的內容編號。
	delta           desktop.DeltaEncoder
	epoch, recovery uint64
	confirmAt       time.Time // 切換螢幕後多送一次完整影格的時間；零值表示不需要。
	sequence        uint64

	report  p2p.EnhancementReport
	backend string // 最近記錄的影片編碼後端。
	status  struct {
		at     time.Time
		codec  video.WireCodec
		mode   string
		report p2p.EnhancementReport
		repeat p2p.Repeat
	}
}

func newFrameEncoder(settings *viewerSettings, options Options, policy optimization.Policy, jpeg video.JPEGEncoder, control func(p2p.Control) error, setFPS func(int)) *frameEncoder {
	baseFPS := max(minimumStreamFPS, options.FPS)
	e := &frameEncoder{
		settings: settings, options: options, policy: policy, jpeg: jpeg, baseFPS: baseFPS, control: control, setFPS: setFPS,
		create: video.NewIntraEncoder, supports: video.SupportsIntra,
		config: streamconfig.Compose("standard", 8192, 8192, false), fps: baseFPS, quality: clamp(options.Quality, 1, 100),
		failures: codecFailures{},
	}
	e.resetDelta()
	return e
}

func (e *frameEncoder) close() {
	e.restart()
	e.scaler.Close()
}

func (e *frameEncoder) resetDelta() {
	e.delta = desktop.DeltaEncoder{TileSize: desktop.DefaultTileSize, Quality: e.quality, Encoder: e.jpeg, CompareBytes: e.policy.CompareBytes}
}

// restart 關閉影片編碼器，由 negotiate 依目前設定重新建立；下一張必定是完整影格。
func (e *frameEncoder) restart() {
	if e.video != nil {
		e.video.Close()
		e.video = nil
	}
	e.wire = video.WireJPEG
	e.jpegKeys = jpegKeyframes{}
}

// encode 產生一張畫面的待送影格。recovery 改變表示連線端遺失影格；沒有內容可送時返回 streampipeline.Skip。
func (e *frameEncoder) encode(raw capturedFrame, recovery uint64) (encodedFrames, error) {
	if e.epoch == raw.Epoch && e.recovery != recovery && (e.video == nil || requestKeyframe(e.video)) {
		// 只是遺失影格：下一張改送關鍵影格，不重建編碼器與差分緩衝。
		e.recovery = recovery
		e.jpegKeys = jpegKeyframes{}
	}
	if e.epoch != raw.Epoch || e.recovery != recovery {
		if e.sequence > 0 && e.epoch != raw.Epoch {
			e.confirmAt = time.Now().Add(viewConfirm)
		}
		e.epoch, e.recovery = raw.Epoch, recovery
		e.resetDelta()
		e.restart()
	}
	e.configure()
	source := raw.Image.Bounds().Size()
	if source != e.source {
		e.source = source
		framepool.Drain() // 切換到較小的螢幕後，舊尺寸的影格不會再用到；5K 一張約 59 MB。
	}
	img := e.scale(raw.Image)
	e.negotiate()
	batch := encodedFrames{ViewID: raw.ViewID, Epoch: raw.Epoch, Recovery: recovery}
	if !e.confirmAt.IsZero() && !time.Now().Before(e.confirmAt) {
		e.confirmAt = time.Time{}
		if e.video != nil {
			requestKeyframe(e.video)
		}
	}
	if e.video != nil {
		frame, err := e.encodeVideo(img, source, raw.Content)
		if err == nil {
			batch.Frames = []p2p.Frame{e.frame(raw.Display, frame)}
			return batch, nil
		}
		slog.Warn("此編碼配置失敗，本張退回 JPEG，後續嘗試下一候選", "error", err)
		e.failures.failed(e.attempt(), time.Now())
		e.restart()
	}
	patches, err := e.delta.EncodeWithRefresh(img, e.jpegKeys.due(time.Now()), raw.Refresh)
	if err != nil {
		slog.Warn("delta encode failed", "error", err)
		e.jpegKeys = jpegKeyframes{}
		return encodedFrames{}, streampipeline.Skip
	}
	e.reportStatus(e.jpeg.Hardware())
	keyframe := false
	for _, patch := range patches {
		batch.Frames = append(batch.Frames, e.frame(raw.Display, p2p.Frame{X: uint32(patch.X), Y: uint32(patch.Y), Keyframe: patch.Keyframe, JPEG: patch.JPEG}))
		keyframe = keyframe || patch.Keyframe
	}
	e.jpegKeys.encoded(time.Now(), keyframe, e.delta.Unchanged())
	if len(batch.Frames) == 0 {
		return encodedFrames{}, streampipeline.Skip
	}
	return batch, nil
}

// configure 套用連線端最新的設定。
func (e *frameEncoder) configure() {
	select {
	case request := <-e.settings.pending:
		// 能沿用編碼器時不重建，避免多送一張完整影格。
		// 視窗大小改變時，實際影像尺寸的變動由 scale 處理。
		rebuild := !request.KeepsEncoder(e.config)
		e.config = request
		e.quality = request.EncodeQuality(e.options.Quality)
		e.fps = max(minimumStreamFPS, request.FrameRate(e.baseFPS))
		e.setFPS(e.fps)
		if rebuild {
			e.delta.Quality = e.quality
			e.restart()
		}
	default:
	}
}

func (e *frameEncoder) scale(img image.Image) image.Image {
	source := img.Bounds().Size()
	if target := e.config.Dimensions(source); target != source {
		img = e.scaler.Scale(img, target.X, target.Y)
	} else {
		e.scaler.Reset()
	}
	size := img.Bounds().Size()
	mode := e.config.Source.Resolution.Mode
	e.report = p2p.EnhancementReport{ConfigRevision: e.config.Revision, Enabled: mode != "inherit" && mode != "native", SourceWidth: source.X, SourceHeight: source.Y, StreamWidth: size.X, StreamHeight: size.Y}
	if size != e.size {
		e.size = size
		e.restart()
	}
	return img
}

// attempt 是目前編碼器與尺寸的組合，用來記錄成敗。
func (e *frameEncoder) attempt() codecAttempt {
	return codecAttempt{e.codec, (e.size.X + 1) &^ 1, (e.size.Y + 1) &^ 1}
}

// negotiate 選擇兩端都支援的編碼器。未收到連線端的能力前維持 JPEG，避免舊版黑畫面。
func (e *frameEncoder) negotiate() {
	now := time.Now()
	unavailable := func(a codecAttempt) bool { return e.failures.unavailable(a, now) }
	plan := codecPlan(e.policy, video.Codec(e.options.Codec), e.size.X, e.size.Y, e.settings.codecs.Load(), e.settings.hardwareCodecs.Load(), unavailable, e.supports, e.options.CodecGoal)
	codec, wire := plan[0], video.WireForCodec(plan[0])
	if wire == e.wire && (wire == video.WireJPEG || codec == e.codec) {
		return
	}
	e.restart()
	if wire == video.WireJPEG {
		return
	}
	e.codec = codec
	encoder, err := e.create(codec)
	if err != nil {
		e.failures.failed(e.attempt(), time.Now())
	} else {
		e.video, e.wire, e.still = encoder, wire, false
	}
	slog.Info("影像編碼協商", "codec", e.wire)
}

// keyframeInterval 只有在連線端能連續解碼時才使用參考影格。
func (e *frameEncoder) keyframeInterval() int {
	if !e.settings.references.Load() {
		return 1
	}
	if n := e.config.Source.KeyframeInterval; n > 0 {
		return n
	}
	return streamconfig.DefaultKeyframeInterval
}

func (e *frameEncoder) encodeVideo(img image.Image, source image.Point, content uint64) (p2p.Frame, error) {
	if value, ok := e.video.(video.GOPEncoder); ok {
		value.SetKeyframeInterval(e.keyframeInterval())
	}
	if value, ok := e.video.(video.RateEncoder); ok {
		e.report.Bitrate = e.config.Bitrate(source, e.baseFPS)
		value.SetRate(e.report.Bitrate, e.fps)
	}
	if still := content == e.content; still != e.still {
		e.still = still
		if value, ok := e.video.(video.StillEncoder); ok {
			value.SetStill(still)
		}
	}
	payload, err := e.video.Encode(img, e.quality)
	if err != nil {
		return p2p.Frame{}, err
	}
	keyframe, err := video.IsKeyframe(e.wire, payload)
	if err != nil {
		return p2p.Frame{}, err
	}
	e.content = content
	e.failures.succeeded(e.attempt())
	e.delta.Release()
	e.reportStatus(e.codec != video.CodecSoftwareAV1)
	if value, ok := e.video.(video.BackendReporter); ok {
		if backend := value.Backend(); backend != e.backend {
			e.backend = backend
			slog.Info("實際影片編碼後端", "backend", backend)
		}
	}
	return p2p.Frame{Codec: byte(e.wire), Keyframe: keyframe, JPEG: payload}, nil
}

// frame 補上每張影格共同的欄位。
func (e *frameEncoder) frame(display int, f p2p.Frame) p2p.Frame {
	e.sequence++
	f.Display, f.Sequence = display, e.sequence
	f.Width, f.Height = uint32(e.size.X), uint32(e.size.Y)
	return f
}

// reportStatus 向連線端回報實際採用的設定與編碼方式。
func (e *frameEncoder) reportStatus(hardware bool) {
	mode := "hardware"
	if !hardware {
		mode = "software"
	}
	if e.config.Revision > 0 {
		effective := streamconfig.Effective{Width: e.report.StreamWidth, Height: e.report.StreamHeight, FPS: e.fps, Quality: e.quality}
		if hardware && e.wire != video.WireJPEG {
			effective.KeyframeInterval = e.keyframeInterval()
		}
		// 編碼器即使退回 JPEG，傳送階段仍會執行相同流量上限。
		effective.Bitrate = e.config.TransmitLimit()
		e.settings.applied(&streamconfig.Result{Revision: e.config.Revision, Effective: effective})
	}
	if !hardware {
		e.report.Bitrate = 0
	}
	now, report := time.Now(), e.report
	switched := e.wire != e.status.codec || mode != e.status.mode
	changed := report != e.status.report && now.Sub(e.status.at) >= time.Second
	if !e.status.repeat.Due(now, switched || changed) {
		return
	}
	if e.control(p2p.Control{Type: "video-status", VideoCodec: byte(e.wire), EncodingMode: mode, EnhancementReport: &report}) == nil {
		e.status.at, e.status.codec, e.status.mode, e.status.report = now, e.wire, mode, report
	}
}
