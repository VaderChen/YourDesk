package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"
	"yourdesk/internal/diagnostics"
	"yourdesk/internal/p2p"
	"yourdesk/internal/parentlink"
	"yourdesk/internal/peertransport"
	"yourdesk/internal/signaling"
	"yourdesk/internal/streamconfig"
	"yourdesk/internal/streampipeline"
	"yourdesk/internal/video"
)

// 背景診斷只驗證串流及解碼，不建立 遠端顯示、不注入輸入、不同步剪貼簿。
func runBackgroundDiagnostic(url, room, codec string, mode peertransport.Mode) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	passwords := parentlink.NewInput()
	passwords.ProbeFPS = probeFPS
	go func() {
		select {
		case <-passwords.Quit:
			cancel()
		case <-ctx.Done():
		}
	}()
	softwareOnly := softwareCodecOnly(codec)
	if !softwareOnly {
		video.StartDecodeProbe()
	}
	secret, err := passwords.Read(ctx, false)
	if err != nil {
		return err
	}
	var sig *signaling.Client
	if address, direct := signaling.DirectAddress(room); direct {
		sig, err = signaling.DialDirect(ctx, address, secret)
	} else {
		sig, err = signaling.Dial(ctx, url, room, signaling.RoleViewer, secret)
	}
	if err != nil {
		return err
	}
	defer sig.Close()
	sig.ResolveSecret = passwords.Resolver()
	refreshViewerLanguage("")
	jpeg, _ := video.NewJPEGDecoderForCodec(codec)
	decoder := newDiagnosticDecoder(jpeg)
	defer decoder.close()
	stats := &decoder.stats
	var settings diagnosticSettings
	var capabilities atomic.Pointer[streamconfig.Capabilities]
	var applied atomic.Pointer[streamconfig.Result]
	var remoteVersion atomic.Value
	worker := streampipeline.NewBurstConsumer(ctx, decodeBurstSlots, decodeBurstDelay, decoder.decode)
	defer worker.Close()
	// 隨回覆公告可接收的格式。沒有公告時，被控端會等待 0.5 秒並先送 JPEG，再以影片格式重送。
	decodable := func() (p2p.VideoCapabilities, bool) { return decoder.announcement(softwareOnly) }
	peer, err := p2p.NewDesktopViewer(ctx, sig, mode, decodable, func(f p2p.Frame) { decoder.receive(f, worker.TrySubmit) }, func(c p2p.Control) {
		if c.Type == "desktop-unavailable" {
			fatal(fmt.Errorf("此裝置沒有桌面環境，請改用命令列連線。"))
			return
		}
		if c.Type == "keyboard-capabilities" {
			remoteVersion.Store(c.AppVersion)
		}
		if c.Type == "keyboard-capabilities" && c.StreamCapabilities != nil {
			capabilities.Store(c.StreamCapabilities)
		}
		if c.Type == "stream-config-result" && c.StreamResult != nil {
			applied.Store(c.StreamResult)
		}
	})
	if err != nil {
		return err
	}
	defer func() { worker.Close(); peer.Close() }()
	go decoder.recover(ctx, peer)
	parentlink.Emit("authenticated", "")
	announce := func() {
		if capabilities, ok := decodable(); ok {
			_ = peer.SendControl(capabilities.Control())
		}
	}
	opened, probed := peer.Opened(), video.DecodeCapabilitiesReady()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	life := time.NewTimer(45 * time.Second)
	defer life.Stop()
	var connected bool
	at := time.Now()
	_, lastBytes := peer.TrafficBytes()
	var lastReceived, lastDecoded, lastErrors, lastGaps, lastNanos, lastAttempts uint64
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-peer.Done():
			return endedBeforePicture(peer.DisconnectReason())
		case <-life.C:
			return nil
		case <-decoder.first:
			if !connected {
				connected = true
				parentlink.Emit("frame", "")
			}
		case <-opened:
			opened = nil
			announce()
		case <-probed: // 剛確認可解碼的格式，不等下一秒才公告。
			probed = nil
			announce()
		case <-ticker.C:
			announce()
			if cap := capabilities.Load(); cap != nil {
				_ = peer.SendControl(p2p.Control{Type: "stream-config", StreamConfig: settings.next(cap)})
			}
			now := time.Now()
			elapsed := now.Sub(at).Seconds()
			if elapsed < 5 {
				continue
			}
			_, receivedBytes := peer.TrafficBytes()
			received, decoded, failures, gaps, nanos, attempts := stats.received.Load(), stats.decoded.Load(), stats.failed.Load(), stats.gaps.Load(), stats.decodeNanos.Load(), stats.attempts.Load()
			sample := diagnostics.Sample{Transport: peer.TransportMode(), Background: true, StartedAt: at.UnixMilli(), Seconds: elapsed, RTTMS: peer.RoundTripMS(), ReceiveMbps: float64(receivedBytes-lastBytes) * 8 / elapsed / 1e6, DecodedPerSec: float64(decoded-lastDecoded) / elapsed, ReceivedPerSec: float64(received-lastReceived) / elapsed, Received: received - lastReceived, Errors: failures - lastErrors, Gaps: gaps - lastGaps, Codec: map[uint32]string{0: "JPEG（可能為區塊）", 1: "H.264", 2: "HEVC", 3: "AV1"}[stats.wire.Load()]}
			if version, ok := remoteVersion.Load().(string); ok {
				sample.RemoteVersion = version
			}
			if attempts > lastAttempts {
				sample.CallbackMS = float64(nanos-lastNanos) / float64(attempts-lastAttempts) / 1e6
			}
			if result := applied.Load(); result != nil && result.Accepted {
				sample.FPSLimit = result.Effective.FPS
			}
			emitSample(sample)
			at, lastBytes = now, receivedBytes
			lastReceived, lastDecoded, lastErrors, lastGaps, lastNanos, lastAttempts = received, decoded, failures, gaps, nanos, attempts
		}
	}
}
