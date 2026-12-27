package hostsession

import (
	"context"
	"image"
	"math/rand"
	"testing"
	"time"

	"yourdesk/internal/desktop"
	"yourdesk/internal/framepool"
	"yourdesk/internal/p2p"
	"yourdesk/internal/streamconfig"
)

// noiseScreen 固定不變，但內容難以壓縮，整張 JPEG 約 1 MB。
type noiseScreen struct{ pixels []byte }

func (*noiseScreen) Count() int                 { return 1 }
func (*noiseScreen) Bounds(int) image.Rectangle { return image.Rect(0, 0, 1280, 720) }
func (*noiseScreen) Close()                     {}
func (s *noiseScreen) Capture(int) (image.Image, error) {
	img := framepool.Get(1280, 720)
	copy(img.Pix, s.pixels)
	return img, nil
}

// 連線端看不到視窗時會降低張數與流量，重新看到時恢復；兩者都不可重送整張畫面，
// 恢復時也不可等待先前的影格以舊上限送完。
func TestRateChangesApplyImmediately(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	screen := &noiseScreen{make([]byte, 1280*720*4)}
	random := rand.New(rand.NewSource(1))
	for i := range screen.pixels {
		if screen.pixels[i] = byte(random.Intn(256)); i%4 == 3 {
			screen.pixels[i] = 255
		}
	}
	capturer, permissions := newCapturer, inputPermissions
	newCapturer = func() desktop.LiveCapturer { return screen }
	inputPermissions = func() error { return nil }
	hostSignal, viewerSignal := filesSmokeSignals(t, ctx)
	finished := make(chan error, 1)
	go func() {
		finished <- Stream(ctx, hostSignal, Options{Transport: filesSmokeMode, DisableRemoteData: true, DisableClipboard: true, FPS: 20, Quality: 80, Codec: "software-jpeg"})
	}()
	full := make(chan int, 64)
	session := make(chan string, 64)
	viewer, err := p2p.NewViewerWithTransport(ctx, viewerSignal, filesSmokeMode, func(f p2p.Frame) {
		if f.Keyframe {
			full <- len(f.JPEG)
		}
	}, func(c p2p.Control) {
		if c.StreamCapabilities != nil && c.StreamCapabilities.LiveRate {
			select {
			case session <- c.StreamCapabilities.SessionID:
			default:
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = viewer.Close()
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Error("連線結束後工作階段沒有停止")
		}
		newCapturer, inputPermissions = capturer, permissions
	}()
	arrives := func(within time.Duration) (int, bool) {
		select {
		case size := <-full:
			return size, true
		case <-time.After(within):
			return 0, false
		}
	}
	var id string
	select {
	case id = <-session:
	case <-ctx.Done():
		t.Fatal("沒有公告可立即調整速度")
	}
	var revision uint64
	configure := func(fps, rate, scale int) {
		revision++
		r := streamconfig.Compose("standard", 1280, 720, false)
		r.SessionID, r.Revision = id, revision
		r.Source.Resolution = streamconfig.Resolution{Mode: "scale", ScalePercent: scale}
		r.Source.FPS = streamconfig.FPS{Mode: "limit", Limit: fps}
		r.Source.Rate = streamconfig.Rate{Mode: "cbr", TargetBps: rate}
		if err := viewer.SendControl(p2p.Control{Type: "stream-config", StreamConfig: &r}); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := arrives(10 * time.Second); !ok {
		t.Fatal("沒有第一張完整影格")
	}
	configure(20, 50_000_000, 100)
	size, ok := arrives(4 * time.Second)
	if !ok || size < 600_000 {
		t.Fatal("首次設定後沒有完整影格，或影格太小而無法驗證流量上限", size)
	}
	// 上限仍高時才看得出有沒有重送；上限很低時，整張畫面要數秒才會送達。
	configure(5, 40_000_000, 100)
	if _, ok := arrives(2 * time.Second); ok {
		t.Fatal("只調整張數與流量卻重送整張畫面")
	}
	configure(5, 1_000_000, 100)
	time.Sleep(300 * time.Millisecond)
	if _, err := viewer.CallCommand(ctx, "video.keyframe"); err != nil {
		t.Fatal(err)
	}
	if _, ok := arrives(time.Second); ok {
		t.Fatal("沒有套用較低的流量上限")
	}
	configure(20, 50_000_000, 100)
	if _, ok := arrives(2 * time.Second); !ok {
		t.Fatal("恢復後仍以舊上限傳送")
	}
	configure(20, 50_000_000, 50)
	if _, ok := arrives(3 * time.Second); !ok {
		t.Fatal("改變解析度後沒有重送整張畫面")
	}
}
