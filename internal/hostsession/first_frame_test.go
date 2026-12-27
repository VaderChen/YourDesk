package hostsession

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"yourdesk/internal/desktop"
	"yourdesk/internal/p2p"
	"yourdesk/internal/peertransport"
	"yourdesk/internal/video"
)

const delayedMode peertransport.Mode = "hostsession-delayed-loopback-test"

// 單程延遲。通道要數次來回才會開啟，因此開啟所需的時間超過 codecAnnounceWait。
const delayedOneWay = 100 * time.Millisecond

var registerDelayed = sync.OnceValue(func() error { return peertransport.Register(delayedMode, delayedBackend{}) })

type delayedBackend struct{}

type delayedLink struct{ net.PacketConn }

func (delayedLink) Offer() string { return "delayed-loopback-fixture" }

func (l delayedLink) WriteTo(p []byte, to net.Addr) (int, error) {
	data := append([]byte(nil), p...)
	time.AfterFunc(delayedOneWay, func() { _, _ = l.PacketConn.WriteTo(data, to) })
	return len(p), nil
}

func (delayedBackend) Host(context.Context) (peertransport.Link, error) {
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	return delayedLink{conn}, nil
}

func (b delayedBackend) Viewer(ctx context.Context, _ string) (peertransport.Link, error) {
	return b.Host(ctx)
}

// 第一張就要使用連線端公告的格式，否則同一個畫面會送兩次；通道開啟前也不可白費編碼。
func TestFirstFrameUsesAnnouncedCodec(t *testing.T) {
	if err := registerDelayed(); err != nil {
		t.Fatal(err)
	}
	video.IntraCapabilities() // 先完成編碼能力探測，否則第一張本來就會比公告晚。
	announced := p2p.VideoCapabilities{Codecs: []byte{byte(video.WireAV1)}, KeyframeInterval: 10}
	for name, inAnswer := range map[string]bool{"隨交握公告": true, "通道開啟後才公告的舊版連線端": false} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			screen := &noiseScreen{make([]byte, 1280*720*4)}
			for i := range screen.pixels {
				screen.pixels[i] = 255
			}
			capturer, permissions := newCapturer, inputPermissions
			newCapturer = func() desktop.LiveCapturer { return screen }
			inputPermissions = func() error { return nil }
			hostSignal, viewerSignal := filesSmokeSignals(t, ctx)
			finished := make(chan error, 1)
			go func() {
				finished <- Stream(ctx, hostSignal, Options{Transport: delayedMode, DisableRemoteData: true, DisableClipboard: true, FPS: 20, Quality: 80, Codec: "auto"})
			}()
			first := make(chan p2p.Frame, 1)
			viewer, err := p2p.NewDesktopViewer(ctx, viewerSignal, delayedMode, func() (p2p.VideoCapabilities, bool) { return announced, inAnswer }, func(f p2p.Frame) {
				select {
				case first <- f:
				default:
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = viewer.Close()
				cancel() // 模擬網路關閉後，延遲中的結束通知不會送達。
				select {
				case <-finished:
				case <-time.After(5 * time.Second):
					t.Error("連線結束後工作階段沒有停止")
				}
				newCapturer, inputPermissions = capturer, permissions
			}()
			if !inAnswer {
				select {
				case <-viewer.Opened():
				case <-ctx.Done():
					t.Fatal("控制通道沒有開啟")
				}
				if err := viewer.SendControl(announced.Control()); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case f := <-first:
				if !f.Keyframe || video.WireCodec(f.Codec) != video.WireAV1 {
					t.Fatalf("第一張應為公告的格式，實際為 %d", f.Codec)
				}
				if f.Sequence != 1 {
					t.Fatalf("通道開啟前編碼了 %d 張無法送出的影格", f.Sequence-1)
				}
			case <-ctx.Done():
				t.Fatal("沒有收到畫面")
			}
		})
	}
}

// 交握完成但通道一直沒有開啟時，結束連線須讓整個工作階段停止。
func TestSessionEndsBeforeChannelOpens(t *testing.T) {
	if err := registerDelayed(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	capturer, permissions := newCapturer, inputPermissions
	defer func() { newCapturer, inputPermissions = capturer, permissions }()
	newCapturer = func() desktop.LiveCapturer { return &noiseScreen{make([]byte, 1280*720*4)} }
	inputPermissions = func() error { return nil }
	hostSignal, viewerSignal := filesSmokeSignals(t, ctx)
	session, stop := context.WithCancel(ctx)
	defer stop()
	finished := make(chan error, 1)
	go func() {
		finished <- Stream(session, hostSignal, Options{Transport: delayedMode, DisableRemoteData: true, DisableClipboard: true, FPS: 20, Quality: 80, Codec: "software-jpeg"})
	}()
	viewer, err := p2p.NewViewerWithTransport(ctx, viewerSignal, delayedMode, func(p2p.Frame) {})
	if err != nil {
		t.Fatal(err)
	}
	_ = viewer.Close()
	time.Sleep(delayedOneWay)
	stop()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("通道沒有開啟時，工作階段無法結束")
	}
}
