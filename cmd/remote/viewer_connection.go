package main

import (
	"context"
	"log/slog"
	"reflect"
	"sync"
	"time"
	"yourdesk/internal/clipboard"
	"yourdesk/internal/framepool"
	"yourdesk/internal/p2p"
	"yourdesk/internal/parentlink"
	"yourdesk/internal/peertransport"
	"yourdesk/internal/signaling"
	"yourdesk/internal/streamconfig"
	"yourdesk/internal/streampipeline"
	"yourdesk/internal/video"
)

// 一次連線擁有獨立解碼器、剪貼簿與取消範圍；重連前等待舊資源結束。
type viewerConnection struct {
	peer      *p2p.Peer
	signal    *signaling.Client
	clipboard *clipboard.Sync
	cancel    context.CancelFunc
	cleanup   func()
	once      sync.Once
	readyOnce sync.Once
	ready     chan struct{}
	done      chan struct{}
	workers   sync.WaitGroup
}

func (c *viewerConnection) Close() {
	c.once.Do(func() {
		c.cancel()
		go func() {
			defer close(c.done)
			if c.peer != nil {
				_ = c.peer.Close()
			}
			if c.signal != nil {
				_ = c.signal.Close()
			}
			c.workers.Wait()
			if c.cleanup != nil {
				c.cleanup()
			}
		}()
	})
}

// 程序結束時可限制等候時間。逾時不釋放仍在使用的資源，清理仍由原
// 工作者完成；重連則繼續等待 done，避免重用尚未回收的工作階段。
func (c *viewerConnection) CloseAndWait(ctx context.Context) error {
	c.Close()
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// 重傳補齊後，影格與 JPEG 區塊會成批抵達；以等待時間而非張數限制延遲。
const (
	decodeBurstSlots = 256 // 可容納一張 4K 桌面最分散的 JPEG 區塊。
	decodeBurstDelay = 250 * time.Millisecond
)

// softwareCodecOnly 表示使用者選擇只接受 JPEG。
func softwareCodecOnly(codec string) bool { return codec == "software" || codec == "software-jpeg" }

// canAnnounce 判斷是否公告可解碼的格式。空的清單表示只接受 JPEG，因此探測期間還沒有
// 可公告的格式時先不送；探測完成後會再公告。
func canAnnounce(codecs []byte, probing bool) bool { return !probing || len(codecs) > 0 }

// probedCodecs 回傳本機可解碼的格式；probing 表示探測尚未完成，清單可能不完整。
func probedCodecs() (codecs []byte, probing bool) {
	select {
	case <-video.DecodeCapabilitiesReady(): // 必須先確認已完成，再讀取清單。
	default:
		probing = true
	}
	return video.ReceiverCodecs(), probing
}

// videoAnnouncement 產生可接收格式的公告；第二個值為 false 時還不能公告。
func videoAnnouncement(codecs []byte, probing bool) (p2p.VideoCapabilities, bool) {
	return p2p.VideoCapabilities{Codecs: codecs, Hardware: video.ReceiverHardwareCodecs(codecs), KeyframeInterval: 10}, canAnnounce(codecs, probing)
}

func openViewerConnection(parent, handshakeCtx context.Context, sig *signaling.Client, g *game, codec string, mode peertransport.Mode, silent bool) (*viewerConnection, error) {
	softwareOnly := softwareCodecOnly(codec)
	ctx, cancel := context.WithCancel(parent)
	connection := &viewerConnection{signal: sig, clipboard: clipboard.NewViewer(), cancel: cancel, ready: make(chan struct{}), done: make(chan struct{})}
	jpegDecoder, selection := video.NewJPEGDecoderForCodec(codec)
	slog.Info("video decoder selected", "backend", selection.Backend, "codec", selection.Codec)
	decoder := newFrameDecoder(ctx, g, jpegDecoder, func() { connection.readyOnce.Do(func() { close(connection.ready) }) })
	decodeFrames := streampipeline.NewBurstConsumer(ctx, decodeBurstSlots, decodeBurstDelay, decoder.decode)
	connection.cleanup = func() {
		decodeFrames.Close()
		decoder.close()
		framepool.Drain()
	}
	decodable := func() (p2p.VideoCapabilities, bool) { return videoAnnouncement(decoder.decoders(softwareOnly)) }
	peer, err := p2p.NewDesktopViewer(handshakeCtx, sig, mode, decodable, func(f p2p.Frame) {
		decoder.stats.received.Add(1)
		decoder.stats.wire.Store(uint32(f.Codec))
		if decoder.load.blocked(f.Codec) {
			return
		}
		// 封包已重組為獨立記憶體，交給解碼 worker 後即可接收下一幀。
		// 網路回呼不可等待解碼 worker；滿載時略過影格，讓
		// DataChannel read loop 持續消費 SCTP。
		if !decoder.recovery.submit(f, decodeFrames.TrySubmit) {
			decoder.stats.queueDrops.Add(1)
			decoder.load.dropped(f.Codec)
			slog.Debug("遠端顯示 解碼佇列滿載，略過影格")
		}
	}, func(c p2p.Control) {
		if ctx.Err() == nil && g.receiveDisplays(c) {
			decoder.recovery.request()
		}
	}, func(c p2p.Control) {
		if ctx.Err() != nil {
			return
		}
		if c.Type == "desktop-unavailable" {
			if !silent {
				fatal(parentlink.Error("此裝置沒有桌面環境，請改用命令列連線。"))
			}
			cancel()
			return
		}
		if connection.clipboard.Handle(c) {
			return
		}
		if c.Type == "video-status" {
			g.remoteEnhancement.Store(c.EnhancementReport)
			decoder.sourceMode(c.VideoCodec, c.EncodingMode)
			return
		}
		if c.Type == "stream-config-result" {
			if c.StreamResult != nil {
				g.streamResult.Store(c.StreamResult)
			}
			return
		}
		if c.Type == "keyboard-capabilities" {
			g.remoteVersion.Store(c.AppVersion)
			g.remoteKeyboardPlatform.Store(c.Platform)
			if cap := c.StreamCapabilities; cap != nil && cap.SchemaVersion == streamconfig.Version && cap.SessionID != "" {
				g.streamCapabilities.Store(cap)
			}
			g.rawSupported.Store(true)
			g.enhancementSupported.Store(c.EnhancementSupported)
			g.pixelScroll.Store(c.PixelScroll)
			return
		}
	})
	if err != nil {
		connection.Close()
		return connection, err
	}
	connection.peer = peer
	connection.startAudio(ctx, g)
	connection.workers.Add(1)
	go func() {
		defer connection.workers.Done()
		decoder.recovery.run(ctx, func(requestCtx context.Context) {
			g.mu.RLock()
			paused := g.agentPaused || g.agentViewChanging
			g.mu.RUnlock()
			if !paused && peer.SupportsCommand("video.keyframe") {
				_, _ = peer.CallCommand(requestCtx, "video.keyframe")
			}
		})
	}()
	// 通道一開啟就公告可接收的格式，否則被控端會先以 JPEG 傳送整張畫面，再以影片格式重送。
	// 之後定期公告，並每秒取樣流量。
	connection.workers.Add(1)
	go func() {
		defer connection.workers.Done()
		select {
		case <-ctx.Done():
			return
		case <-peer.Done():
			return
		case <-peer.Opened():
		}
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		// 背景每秒取樣，避免統計收集阻塞繪圖；以實際間隔計算速度。
		lastSent, lastReceived := peer.TrafficBytes()
		lastSample := time.Now()
		diagnostic := newPipelineSample(&decoder.stats, g)
		_, diagnostic.bytes = peer.TrafficBytes()
		lastFrames := g.presentedFrames.Load()
		lastRendered := g.renderedFrames.Load()
		probed := video.DecodeCapabilitiesReady()
		var announcement p2p.Repeat
		var announced p2p.VideoCapabilities
		select {
		case <-probed:
			probed = nil // 開頭就會公告完整清單，不必再補一次。
		default:
		}
		for {

			diagnostic.report(&decoder.stats, g, peer)
			now := time.Now()
			if elapsed := now.Sub(lastSample).Seconds(); elapsed >= 0.5 {
				sent, received := peer.TrafficBytes()
				tx, rx := 0.0, 0.0
				if sent >= lastSent {
					tx = float64(sent-lastSent) / elapsed
				}
				if received >= lastReceived {
					rx = float64(received-lastReceived) / elapsed
				}
				frames := g.presentedFrames.Load()
				rendered := g.renderedFrames.Load()
				renderMode := viewerInterpolation.Load()
				fps := float64(frames-lastFrames) / elapsed
				if renderMode {
					fps = float64(rendered-lastRendered) / elapsed
				}
				nativeSetTraffic(tx, rx, fps)
				lastRendered = rendered
				nativeSetCodecStatus(decoder.codecStatus())
				lastFrames = frames
				lastSent, lastReceived, lastSample = sent, received, now
			}
			if capabilities, ok := decodable(); ok && announcement.Due(now, !reflect.DeepEqual(capabilities, announced)) {
				if peer.SendControl(capabilities.Control()) == nil {
					announced = capabilities
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-peer.Done():
				return
			case <-ticker.C:
			case <-decoder.refresh:
			case <-probed: // 剛確認可解碼的格式，不等下一秒才公告。
				probed = nil
			}
		}
	}()
	connection.workers.Add(1)
	go func() { defer connection.workers.Done(); connection.clipboard.Run(ctx, peer) }()
	connection.workers.Add(1)
	go func() {
		defer connection.workers.Done()
		select {
		case <-ctx.Done():
		case <-peer.Done():
			wakeEventWait() // 立即顯示中斷或開始重新連線。
		}
		connection.Close()
	}()
	return connection, nil
}
