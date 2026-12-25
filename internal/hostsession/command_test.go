package hostsession

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"yourdesk/internal/p2p"
	"yourdesk/internal/peertransport"
)

// 無桌面的被控端須告知桌面連線一次，之後不再重複占用網路。
func TestHeadlessHostReportsMissingDesktopOnce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	hostSignal, viewerSignal := filesSmokeSignals(t, ctx)
	finished := make(chan error, 1)
	go func() {
		finished <- Stream(ctx, hostSignal, Options{Headless: true, Transport: filesSmokeMode, DisableRemoteData: true})
	}()
	var notices atomic.Int32
	viewer, err := p2p.NewViewerWithTransport(ctx, viewerSignal, filesSmokeMode, nil, func(c p2p.Control) {
		if c.Type == "desktop-unavailable" {
			notices.Add(1)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFilesSmoke(t, ctx, func() bool { return notices.Load() > 0 })
	time.Sleep(time.Second)
	if n := notices.Load(); n != 1 {
		t.Fatalf("一秒內重複通知 %d 次", n)
	}
	_ = viewer.Close()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("連線結束後工作階段沒有停止")
	}
}

const queuedSmokeMode peertransport.Mode = "hostsession-queued-loopback-test"

var registerQueuedSmoke = sync.OnceValue(func() error { return peertransport.Register(queuedSmokeMode, queuedSmokeBackend{}) })

// queuedSmokeLink 仿照 Tailcat：WriteTo 只排入佇列，稍後才送出；關閉時丟棄尚未送出的封包。
type queuedSmokeLink struct{ filesSmokeLink }

func (l queuedSmokeLink) WriteTo(data []byte, address net.Addr) (int, error) {
	packet := append([]byte(nil), data...)
	time.AfterFunc(5*time.Millisecond, func() { _, _ = l.filesSmokeLink.WriteTo(packet, address) })
	return len(data), nil
}

type queuedSmokeBackend struct{ filesSmokeBackend }

func (b queuedSmokeBackend) Host(ctx context.Context) (peertransport.Link, error) {
	link, err := b.filesSmokeBackend.Host(ctx)
	if err != nil {
		return nil, err
	}
	return queuedSmokeLink{link.(filesSmokeLink)}, nil
}

func (b queuedSmokeBackend) Viewer(ctx context.Context, offer string) (peertransport.Link, error) {
	link, err := b.filesSmokeBackend.Viewer(ctx, offer)
	if err != nil {
		return nil, err
	}
	return queuedSmokeLink{link.(filesSmokeLink)}, nil
}

// 結束連線時須先讓通知離開本機才能關閉傳輸，否則對端約 30 秒後才會發現。
func TestClosingNoticeLeavesBeforeTransportCloses(t *testing.T) {
	for _, closing := range []string{"檢視端", "被控端"} {
		t.Run(closing+"結束", func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			hostSignal, viewerSignal := filesSmokeSignals(t, ctx)
			if err := registerQueuedSmoke(); err != nil {
				t.Fatal(err)
			}
			hostCtx, stopHost := context.WithCancel(ctx)
			defer stopHost()
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				_ = Stream(hostCtx, hostSignal, Options{Headless: true, Transport: queuedSmokeMode, DisableRemoteData: true})
			}()
			viewer, err := p2p.NewViewerWithTransport(ctx, viewerSignal, queuedSmokeMode, nil)
			if err != nil {
				t.Fatal(err)
			}
			waitFilesSmoke(t, ctx, func() bool { return viewer.SupportsCommand("session.capabilities") })
			noticed := (<-chan struct{})(finished)
			if closing == "檢視端" {
				_ = viewer.Close()
			} else {
				noticed = viewer.Done()
				stopHost()
			}
			select {
			case <-noticed:
			case <-time.After(3 * time.Second):
				t.Fatal("另一端沒有立刻得知連線已結束")
			}
			_ = viewer.Close()
			<-finished
		})
	}
}
