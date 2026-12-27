package hostsession

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"yourdesk/internal/desktop"
	"yourdesk/internal/framepool"
	"yourdesk/internal/p2p"
	"yourdesk/internal/video"
)

// stillScreen 與靜止桌面的持續擷取相同：只有第一次擷取有畫面（亮），之後等待一段時間仍沒有更新；
// 重新截圖得到的是之後的畫面（暗）。
type stillScreen struct {
	noiseScreen
	captured atomic.Bool
	at       time.Time // 第一次擷取的時間。
}

func shade(value byte) image.Image {
	img := framepool.Get(1280, 720)
	for i := range img.Pix {
		img.Pix[i] = value
	}
	return img
}

func (s *stillScreen) Capture(int) (image.Image, error) {
	if s.captured.Swap(true) {
		time.Sleep(100 * time.Millisecond)
		return nil, desktop.ErrNoNewFrame
	}
	s.at = time.Now()
	return shade(255), nil
}

func (s *stillScreen) Snapshot(int) (image.Image, error) { return shade(0), nil }

// failingScreen 一直無法擷取。
type failingScreen struct{ noiseScreen }

func (*failingScreen) Capture(int) (image.Image, error) {
	return nil, errors.New("測試用的擷取失敗")
}

// delayedSession 以有延遲的網路執行完整的桌面工作階段，測試結束時停止。codecs 為空時不公告解碼能力。
func delayedSession(t *testing.T, screen desktop.LiveCapturer, options Options, codecs []byte, onFrame func(p2p.Frame)) (context.Context, *p2p.Peer) {
	t.Helper()
	if err := registerDelayed(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	capturer, permissions := newCapturer, inputPermissions
	newCapturer = func() desktop.LiveCapturer { return screen }
	inputPermissions = func() error { return nil }
	hostSignal, viewerSignal := filesSmokeSignals(t, ctx)
	options.Transport, options.DisableClipboard, options.FPS, options.Quality, options.Codec = delayedMode, true, 20, 80, "software-jpeg"
	finished := make(chan error, 1)
	go func() { finished <- Stream(ctx, hostSignal, options) }()
	t.Cleanup(func() {
		cancel()
		<-finished
		newCapturer, inputPermissions = capturer, permissions
	})
	viewer, err := p2p.NewDesktopViewer(ctx, viewerSignal, delayedMode, func() (p2p.VideoCapabilities, bool) {
		return p2p.VideoCapabilities{Codecs: codecs, KeyframeInterval: 10}, codecs != nil
	}, onFrame)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = viewer.Close() })
	return ctx, viewer
}

// 第一張畫面在通道開啟前就準備好；等待期間的變動由下一張補上。
func TestFirstPictureIsPreparedBeforeChannelOpens(t *testing.T) {
	pictures := make(chan bool, 256)
	screen := &stillScreen{}
	ctx, _ := delayedSession(t, screen, Options{DisableRemoteData: true}, []byte{byte(video.WireAV1)}, func(f p2p.Frame) {
		img, err := jpeg.Decode(bytes.NewReader(f.JPEG))
		if err != nil {
			t.Error(err)
			return
		}
		red, _, _, _ := img.At(0, 0).RGBA()
		select {
		case pictures <- red > 0x8000:
		default:
		}
	})
	next := func() bool {
		select {
		case bright := <-pictures:
			return bright
		case <-ctx.Done():
			t.Fatal("沒有收到畫面")
		}
		return false
	}
	if !next() {
		t.Error("準備好的畫面沒有送出")
	}
	// 建立通道至少需要兩次來回；通道開啟後才擷取的話，畫面只需一次單程就會送達。
	if waited := time.Since(screen.at); waited < 3*delayedOneWay {
		t.Errorf("通道開啟後才擷取，%v 後就送達", waited)
	}
	for next() {
	}
}

// 通道開啟前就擷取失敗時，須在回報已連線之後才回報，否則介面會顯示一切正常。
func TestCaptureFailureIsReportedAfterConnected(t *testing.T) {
	var mu sync.Mutex
	var states []string
	reported := make(chan struct{})
	ctx, _ := delayedSession(t, &failingScreen{}, Options{DisableRemoteData: true, OnState: func(state string) {
		mu.Lock()
		defer mu.Unlock()
		if states = append(states, state); state == "capture-unavailable" {
			close(reported)
		}
	}}, nil, func(p2p.Frame) {})
	select {
	case <-reported:
	case <-ctx.Done():
		t.Fatal("沒有回報擷取失敗")
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(states, []string{"connected", "capture-unavailable"}) {
		t.Errorf("回報順序為 %q", states)
	}
}

// 命令列不顯示畫面，不可占用它的頻寬。
func TestTerminalSessionReceivesNoPictures(t *testing.T) {
	register := registerTerminal
	defer func() { registerTerminal = register }()
	registerTerminal = func(peer *p2p.Peer, _ func() bool, active func(bool)) {
		_ = peer.RegisterCommand("terminal.open", func(context.Context) (any, error) {
			active(true)
			return nil, nil
		})
	}
	var pictures atomic.Int32
	ctx, viewer := delayedSession(t, &stillScreen{}, Options{}, nil, func(p2p.Frame) { pictures.Add(1) })
	waitFilesSmoke(t, ctx, func() bool { return viewer.SupportsCommand("terminal.open") })
	if _, err := viewer.CallCommand(ctx, "terminal.open"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(codecAnnounceWait + 5*delayedOneWay)
	if n := pictures.Load(); n != 0 {
		t.Errorf("命令列收到 %d 張畫面", n)
	}
}
