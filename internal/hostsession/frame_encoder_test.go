package hostsession

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"slices"
	"testing"
	"testing/synctest"
	"time"
	"yourdesk/internal/framepool"
	"yourdesk/internal/optimization"
	"yourdesk/internal/p2p"
	"yourdesk/internal/streamconfig"
	"yourdesk/internal/streampipeline"
	"yourdesk/internal/video"
)

// fakeVideo 產生只有標頭的 H.264 影格，並記錄收到的設定。
type fakeVideo struct {
	sessions   *fakeVideos
	key        bool
	keepsAlive bool // 可在不重建的情況下補送關鍵影格。
	closed     bool
	still      bool
	rate, fps  int
	interval   int
}

func (f *fakeVideo) Encode(image.Image, int) ([]byte, error) {
	if f.closed {
		return nil, errors.New("編碼器已關閉")
	}
	if err := f.sessions.failure; err != nil {
		return nil, err
	}
	kind := byte(1)
	if f.key {
		kind, f.key = 5, false
	}
	data := []byte{2}
	for _, nal := range [][]byte{{7}, {8}, {kind}} {
		data = append(binary.BigEndian.AppendUint32(data, uint32(len(nal))), nal...)
	}
	return data, nil
}
func (f *fakeVideo) Close() error              { f.closed = true; return nil }
func (f *fakeVideo) SetRate(rate, fps int)     { f.rate, f.fps = rate, fps }
func (f *fakeVideo) SetKeyframeInterval(n int) { f.interval = n }
func (f *fakeVideo) SetStill(still bool)       { f.still = still }
func (f *fakeVideo) RequestKeyframe() bool {
	if f.keepsAlive {
		f.key = true
	}
	return f.keepsAlive
}

type fakeVideos struct {
	created    []*fakeVideo
	refuse     error // 建立編碼器時失敗。
	failure    error // 編碼時失敗。
	keepsAlive bool
}

func (f *fakeVideos) current() *fakeVideo { return f.created[len(f.created)-1] }

type fakeJPEG struct{}

func (fakeJPEG) Encode(image.Image, int) ([]byte, error) { return []byte{0xff, 0xd8}, nil }
func (fakeJPEG) Backend() string                         { return "測試" }
func (fakeJPEG) Hardware() bool                          { return false }
func (fakeJPEG) Close() error                            { return nil }

type encoderTest struct {
	*testing.T
	*frameEncoder
	videos   *fakeVideos
	raw      capturedFrame
	recovery uint64
	results  []streamconfig.Result
	status   []p2p.Control
	captured int // 要求擷取階段採用的速度。
	revision uint64
}

func newEncoderTest(t *testing.T) *encoderTest {
	e := &encoderTest{T: t, videos: &fakeVideos{keepsAlive: true}}
	settings := newViewerSettings(func(r *streamconfig.Result) { e.results = append(e.results, *r) })
	e.frameEncoder = newFrameEncoder(settings, Options{FPS: 20, Quality: 80, Codec: "auto"}, optimization.Policy{}, fakeJPEG{},
		func(c p2p.Control) error { e.status = append(e.status, c); return nil }, func(fps int) { e.captured = fps })
	e.create = func(video.Codec) (video.IntraEncoder, error) {
		if e.videos.refuse != nil {
			return nil, e.videos.refuse
		}
		e.videos.created = append(e.videos.created, &fakeVideo{sessions: e.videos, key: true, keepsAlive: e.videos.keepsAlive})
		return e.videos.current(), nil
	}
	e.supports = func(codec video.Codec) bool { return codec == video.CodecHardwareH264 }
	e.raw = capturedFrame{Image: image.NewRGBA(image.Rect(0, 0, 320, 200)), Epoch: 1}
	return e
}

func (e *encoderTest) announce(codecs ...video.WireCodec) {
	c := p2p.Control{Type: "video-capabilities", KeyframeInterval: 10}
	for _, codec := range codecs {
		c.Codecs = append(c.Codecs, byte(codec))
	}
	e.settings.announce(c)
}

// next 編碼下一張內容有變動的畫面。
func (e *encoderTest) next() p2p.Frame {
	e.Helper()
	e.raw.Content++
	e.raw.Image.(*image.RGBA).Pix[0]++
	return e.same()
}

func (e *encoderTest) same() p2p.Frame {
	e.Helper()
	batch, err := e.encode(e.raw, e.recovery)
	if err != nil || len(batch.Frames) == 0 {
		e.Fatalf("沒有產生影格：%v", err)
	}
	return batch.Frames[0]
}

func (e *encoderTest) request(change func(*streamconfig.Request)) {
	e.revision++
	r := streamconfig.Compose("standard", 800, 600, false)
	r.SessionID, r.Revision = e.settings.session, e.revision
	r.Source.FPS = streamconfig.FPS{Mode: "limit", Limit: 20}
	r.Source.Rate = streamconfig.Rate{Mode: "cbr", TargetBps: 12_000_000}
	change(&r)
	e.settings.configure(p2p.Control{Type: "stream-config", StreamConfig: &r})
}

func TestFrameEncoderWaitsForViewerCodecs(t *testing.T) {
	e := newEncoderTest(t)
	if f := e.next(); f.Codec != byte(video.WireJPEG) || !f.Keyframe || f.Sequence != 1 || f.Width != 320 || f.Height != 200 {
		t.Fatalf("連線端尚未公告能力時應送出完整 JPEG：%+v", f)
	}
	e.announce(video.WireH264)
	if f := e.next(); f.Codec != byte(video.WireH264) || !f.Keyframe || f.Sequence != 2 {
		t.Fatalf("公告後沒有改用影片：%+v", f)
	}
	if f := e.next(); f.Keyframe || f.Sequence != 3 || len(e.videos.created) != 1 {
		t.Fatalf("後續影格不應重建編碼器：%+v", f)
	}
	if n := e.videos.current().interval; n != streamconfig.DefaultKeyframeInterval {
		t.Fatal("完整影格間隔", n)
	}
	// 連線端解碼失敗時會撤回能力。
	e.announce()
	if f := e.next(); f.Codec != byte(video.WireJPEG) || !f.Keyframe || !e.videos.current().closed {
		t.Fatalf("撤回後沒有改回 JPEG：%+v", f)
	}
}

func TestFrameEncoderRecoversWithoutRebuilding(t *testing.T) {
	for _, keepsAlive := range []bool{true, false} {
		e := newEncoderTest(t)
		e.videos.keepsAlive = keepsAlive
		e.announce(video.WireH264)
		e.next()
		e.recovery++
		if f := e.next(); !f.Keyframe {
			t.Fatal("遺失影格後沒有補送完整影格")
		}
		if rebuilt := len(e.videos.created) > 1; rebuilt == keepsAlive {
			t.Fatalf("可沿用=%t，重建=%t", keepsAlive, rebuilt)
		}
		if f := e.next(); f.Keyframe {
			t.Fatal("同一次要求重複補送")
		}
		// 切換螢幕或視野後，先前的影格不可再作為參考。
		before := len(e.videos.created)
		e.raw.Epoch++
		if f := e.next(); !f.Keyframe || len(e.videos.created) != before+1 {
			t.Fatal("切換螢幕後沒有重建")
		}
	}
}

func TestFrameEncoderAppliesSettings(t *testing.T) {
	synctest.Test(t, frameEncoderAppliesSettings)
}

func frameEncoderAppliesSettings(t *testing.T) {
	e := newEncoderTest(t)
	e.announce(video.WireH264)
	e.request(func(*streamconfig.Request) {})
	e.next()
	first := e.videos.current()
	e.request(func(r *streamconfig.Request) { r.Source.KeyframeInterval = 30 })
	if e.next(); e.videos.current() != first || first.interval != 30 {
		t.Fatal("改變完整影格間隔時應沿用編碼器")
	}
	if first.fps != 20 || first.rate != 12_000_000 || e.captured != 20 {
		t.Fatalf("首次設定沒有套用：%+v %d", first, e.captured)
	}
	e.request(func(r *streamconfig.Request) {
		r.Source.FPS.Limit, r.Source.Rate.TargetBps = 5, 1_500_000
	})
	if f := e.next(); f.Keyframe || e.videos.current() != first || first.fps != 5 || first.rate != 1_500_000 || e.captured != 5 || e.settings.transmitLimit() != 1_500_000 {
		t.Fatalf("只調整速度時應沿用編碼器：%+v %+v", f, first)
	}
	if last := e.results[len(e.results)-1]; !last.Accepted || last.Revision != 3 || last.SessionID != e.settings.session || last.Effective != (streamconfig.Effective{KeyframeInterval: 10, Width: 320, Height: 200, FPS: 5, Bitrate: 1_500_000, Quality: 80}) {
		t.Fatalf("回報的設定不符：%+v", last)
	}
	count := len(e.results)
	e.next()
	if len(e.results) != count {
		t.Fatal("設定沒有改變卻重複回報")
	}
	e.request(func(r *streamconfig.Request) {
		r.Source.Resolution = streamconfig.Resolution{Mode: "scale", ScalePercent: 50}
	})
	if f := e.next(); !f.Keyframe || f.Width != 160 || f.Height != 100 || e.videos.current() == first || !first.closed {
		t.Fatalf("改變解析度時應重建：%+v", f)
	}
	time.Sleep(time.Second) // 編碼方式沒有改變時，每秒回報一次。
	e.next()
	if status := e.status[len(e.status)-1]; status.EncodingMode != "hardware" || status.EnhancementReport.StreamWidth != 160 || status.EnhancementReport.SourceWidth != 320 || !status.EnhancementReport.Enabled {
		t.Fatalf("回報的狀態不符：%+v", status.EnhancementReport)
	}
}

func TestFrameEncoderReportsStillContent(t *testing.T) {
	e := newEncoderTest(t)
	e.announce(video.WireH264)
	e.next()
	for _, want := range []bool{true, true, false, true} {
		if want {
			e.same()
		} else {
			e.next()
		}
		if e.videos.current().still != want {
			t.Fatal("內容是否變動沒有正確告知編碼器，應為", want)
		}
	}
	// 新的編碼器必須重新告知。
	e.raw.Epoch++
	e.same()
	if !e.videos.current().still {
		t.Fatal("重建後沒有告知")
	}
}

func TestFrameEncoderFallsBackOnFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEncoderTest(t)
		e.announce(video.WireH264)
		e.next()
		e.videos.failure = errors.New("驅動程式重設")
		if f := e.next(); f.Codec != byte(video.WireJPEG) || !f.Keyframe || !e.videos.current().closed {
			t.Fatalf("失敗的這一張應改送完整 JPEG：%+v", f)
		}
		e.videos.failure = nil
		if f := e.next(); f.Codec != byte(video.WireH264) || !f.Keyframe || len(e.videos.created) != 2 {
			t.Fatalf("原本正常的編碼器應立即重建一次：%+v", f)
		}
		// 連續失敗時先停用，避免每張都重建。
		e.videos.failure = errors.New("仍然失敗")
		e.next()
		e.videos.failure = nil
		e.next()
		if len(e.videos.created) != 2 {
			t.Fatal("連續失敗後沒有暫停使用")
		}
		time.Sleep(codecRetryDelay)
		if f := e.next(); f.Codec != byte(video.WireH264) || len(e.videos.created) != 3 {
			t.Fatal("等待後沒有重試")
		}
	})
	e := newEncoderTest(t)
	e.announce(video.WireH264)
	e.videos.refuse = errors.New("不支援此尺寸")
	for range 3 {
		if f := e.next(); f.Codec != byte(video.WireJPEG) {
			t.Fatal("無法建立編碼器時沒有退回 JPEG")
		}
	}
}

func TestFrameEncoderSkipsUnchangedJPEG(t *testing.T) {
	e := newEncoderTest(t)
	e.next()
	if _, err := e.encode(e.raw, 0); !errors.Is(err, streampipeline.Skip) {
		t.Fatal("內容相同且未到更新期限時不應傳送", err)
	}
	e.raw.Refresh = true
	if f := e.same(); f.Keyframe || f.Sequence != 2 {
		t.Fatalf("到達更新期限時應補送一部分：%+v", f)
	}
	e.recovery++
	if f := e.same(); !f.Keyframe {
		t.Fatal("遺失影格後沒有補送整張畫面")
	}
}

func TestViewerSettingsValidation(t *testing.T) {
	var replies []streamconfig.Result
	s := newViewerSettings(func(r *streamconfig.Result) { replies = append(replies, *r) })
	legacy := p2p.Control{Type: "quality-profile", Profile: "fast", ViewWidth: 640, ViewHeight: 480}
	s.configure(legacy)
	if r := <-s.pending; r.Profile != "fast" || r.Revision != 0 {
		t.Fatalf("舊版設定沒有套用：%+v", r)
	}
	send := func(session string, revision uint64, rate int) {
		r := streamconfig.Compose("standard", 640, 480, false)
		r.SessionID, r.Revision = session, revision
		r.Source.Rate = streamconfig.Rate{Mode: "cbr", TargetBps: rate}
		s.configure(p2p.Control{Type: "stream-config", StreamConfig: &r})
	}
	s.configure(p2p.Control{Type: "stream-config"})
	send("其他連線", 1, 1_000_000)
	send(s.session, 0, 1_000_000)
	send(s.session, 1, -1)
	if len(replies) != 3 || slices.ContainsFunc(replies, func(r streamconfig.Result) bool { return r.Accepted || r.Error == "" }) || len(s.pending) != 0 || s.transmitLimit() != streamconfig.DefaultTransmitLimit {
		t.Fatalf("無效設定沒有全部拒絕：%+v", replies)
	}
	send(s.session, 2, 2_000_000)
	send(s.session, 3, 3_000_000)
	if r := <-s.pending; r.Revision != 3 || s.transmitLimit() != 3_000_000 {
		t.Fatal("只應保留最新的設定", r.Revision)
	}
	// 連線端每秒重送相同設定；已套用時只回覆結果。
	replies = nil
	send(s.session, 3, 3_000_000)
	s.applied(&streamconfig.Result{Revision: 3})
	send(s.session, 3, 3_000_000)
	send(s.session, 2, 2_000_000)
	if len(replies) != 2 || !replies[1].Accepted || replies[1].Revision != 3 || len(s.pending) != 0 || s.transmitLimit() != 3_000_000 {
		t.Fatalf("重送或過期的設定處理錯誤：%+v", replies)
	}
	if s.configure(legacy); len(s.pending) != 0 {
		t.Fatal("採用新版設定後仍接受舊版")
	}
	s.announce(p2p.Control{Codecs: []byte{byte(video.WireH264), 77}, HardwareDecodeCodecs: []byte{byte(video.WireH264), byte(video.WireHEVC)}})
	if s.codecs.Load() != 1<<video.WireH264 || s.hardwareCodecs.Load() != 1<<video.WireH264 || s.references.Load() {
		t.Fatal("能力公告沒有正確過濾")
	}
}

func TestFrameEncoderSendsFullFrameAfterChanges(t *testing.T) {
	// 遠端改變解析度時，編碼器與先前的影格都不能沿用。
	e := newEncoderTest(t)
	e.announce(video.WireH264)
	e.next()
	e.raw.Image = image.NewRGBA(image.Rect(0, 0, 200, 320))
	if f := e.next(); !f.Keyframe || f.Width != 200 || f.Height != 320 || len(e.videos.created) != 2 || !e.videos.created[0].closed {
		t.Fatalf("畫面尺寸改變後沒有重建：%+v", f)
	}
	e.close()
	if !e.videos.current().closed {
		t.Fatal("連線結束時沒有關閉編碼器")
	}
	// 使用 JPEG 時改變畫質，靜止的畫面也要以新畫質重送。
	e = newEncoderTest(t)
	e.next()
	e.request(func(r *streamconfig.Request) { r.Source.Quality = 40 })
	if f := e.same(); !f.Keyframe || e.delta.Quality != 40 {
		t.Fatalf("改變畫質後沒有重送整張畫面：%+v", f)
	}
}

// 舊版連線端切換螢幕時可能略過第一張完整影格，而且不會要求補送。
func TestFrameEncoderRepeatsFullFrameAfterSwitching(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEncoderTest(t)
		e.announce(video.WireH264)
		full := func(length time.Duration) (at []time.Duration) {
			for elapsed := time.Duration(0); elapsed < length; elapsed += 100 * time.Millisecond {
				if e.next().Keyframe {
					at = append(at, elapsed)
				}
				time.Sleep(100 * time.Millisecond)
			}
			return at
		}
		if at := full(10 * time.Second); !slices.Equal(at, []time.Duration{0}) {
			t.Fatal("連線開始時應只送一張完整影格", at)
		}
		e.raw.Epoch++
		if at := full(10 * time.Second); !slices.Equal(at, []time.Duration{0, viewConfirm}) {
			t.Fatal("切換螢幕後應多送一次", at)
		}
		e.recovery++
		if at := full(10 * time.Second); !slices.Equal(at, []time.Duration{0}) {
			t.Fatal("要求補送時應只送一張", at)
		}
		if len(e.videos.created) != 2 {
			t.Fatal("多送時不應重建編碼器", len(e.videos.created))
		}
	})
}

func TestViewerSettingsWaitForFirstAnnouncement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opened, ended := make(chan struct{}), make(chan struct{})
		time.AfterFunc(3*time.Second, func() { close(opened) })
		wait := func(s *viewerSettings, ctx context.Context) time.Duration {
			start := time.Now()
			s.awaitCodecs(ctx, opened, ended, codecAnnounceWait)
			return time.Since(start)
		}
		s := newViewerSettings(nil)
		if took := wait(s, t.Context()); took != 3*time.Second+codecAnnounceWait {
			t.Fatal("應由通道開啟後開始計時；舊版連線端不公告能力，等待時間應有上限", took)
		}
		time.AfterFunc(80*time.Millisecond, func() { s.announce(p2p.Control{}); s.announce(p2p.Control{}) })
		if took := wait(s, t.Context()); took != 80*time.Millisecond {
			t.Fatal("收到公告後沒有立即繼續", took)
		}
		if took := wait(s, t.Context()); took != 0 {
			t.Fatal("已收到公告仍等待", took)
		}
		cancelled, cancel := context.WithCancel(t.Context())
		cancel()
		if took := wait(newViewerSettings(nil), cancelled); took != 0 {
			t.Fatal("取消後仍等待", took)
		}
		time.AfterFunc(20*time.Millisecond, func() { close(ended) })
		if took := wait(newViewerSettings(nil), t.Context()); took != 20*time.Millisecond {
			t.Fatal("連線結束後仍等待", took)
		}
		opened, ended = make(chan struct{}), make(chan struct{})
		early := newViewerSettings(nil)
		early.announce(p2p.Control{})
		if took := wait(early, t.Context()); took != 0 {
			t.Fatal("公告已隨交握送達，仍等待通道開啟", took)
		}
		close(ended)
		if took := wait(newViewerSettings(nil), t.Context()); took != 0 {
			t.Fatal("通道沒有開啟就結束時仍等待", took)
		}
	})
}

// 切換到另一個螢幕後，影格池不可保留舊尺寸的影格直到斷線。
func TestFrameEncoderDropsFramesOfOldSize(t *testing.T) {
	framepool.Drain()
	defer framepool.Drain()
	e := newEncoderTest(t)
	e.next()
	old := framepool.Get(320, 200)
	framepool.Put(old)
	e.next()
	if framepool.Get(320, 200) != old {
		t.Fatal("尺寸沒有改變卻釋放了影格")
	}
	framepool.Put(old)
	e.raw.Image, e.raw.Epoch = image.NewRGBA(image.Rect(0, 0, 160, 100)), 2
	e.next()
	if framepool.Get(320, 200) == old {
		t.Fatal("尺寸改變後仍保留舊影格")
	}
}
