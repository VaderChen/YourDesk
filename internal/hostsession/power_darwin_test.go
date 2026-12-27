//go:build darwin && cgo

package hostsession

import (
	"context"
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"yourdesk/internal/awake/awaketest"
	"yourdesk/internal/desktop"
	"yourdesk/internal/p2p"
)

func TestFilesSessionKeepsMacAwakeUntilDisconnected(t *testing.T) {
	requests := func() string { return awaketest.Requests(t, "YourDesk remote session") }
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	hostSignal, viewerSignal := filesSmokeSignals(t, ctx)
	finished := make(chan error, 1)
	go func() { finished <- Stream(ctx, hostSignal, Options{Transport: filesSmokeMode}) }()
	viewer, err := p2p.NewFilesViewerWithTransport(ctx, viewerSignal, filesSmokeMode)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	waitFilesSmoke(t, ctx, func() bool { return requests() != "" })
	if got := requests(); got != "PreventUserIdleSystemSleep" {
		t.Errorf("傳檔連線的電源要求為 %q", got)
	}
	_ = viewer.Close()
	<-finished
	waitFilesSmoke(t, ctx, func() bool { return requests() == "" })
}

// watchedScreen 在第一次擷取時執行 first。
type watchedScreen struct {
	noiseScreen
	once  sync.Once
	first func()
}

func (s *watchedScreen) Capture(display int) (image.Image, error) {
	s.once.Do(s.first)
	return s.noiseScreen.Capture(display)
}

// 螢幕關閉時無法擷取；要先要求點亮再開始擷取，不可等到通道開啟。
func TestDesktopSessionLightsScreenBeforeCapture(t *testing.T) {
	if err := registerDelayed(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	held := make(chan string, 1)
	screen := &watchedScreen{noiseScreen: noiseScreen{make([]byte, 1280*720*4)}, first: func() { held <- awaketest.Requests(t, "YourDesk remote session") }}
	capturer, permissions := newCapturer, inputPermissions
	defer func() { newCapturer, inputPermissions = capturer, permissions }()
	newCapturer = func() desktop.LiveCapturer { return screen }
	inputPermissions = func() error { return nil }
	hostSignal, viewerSignal := filesSmokeSignals(t, ctx)
	finished := make(chan error, 1)
	go func() {
		finished <- Stream(ctx, hostSignal, Options{Transport: delayedMode, DisableRemoteData: true, DisableClipboard: true, FPS: 20, Quality: 80, Codec: "software-jpeg"})
	}()
	defer func() { cancel(); <-finished }()
	viewer, err := p2p.NewViewerWithTransport(ctx, viewerSignal, delayedMode, func(p2p.Frame) {})
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	select {
	case got := <-held:
		if !strings.Contains(got, "PreventUserIdleDisplaySleep") || !strings.Contains(got, "UserIsActive") {
			t.Errorf("開始擷取時的電源要求為 %q", got)
		}
	case <-ctx.Done():
		t.Fatal("沒有開始擷取")
	}
}
