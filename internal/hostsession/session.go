// Package hostsession 共用一般桌面與精簡救援環境的遠端工作階段。
package hostsession

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"log/slog"
	"runtime"
	"sync/atomic"
	"time"
	"yourdesk/internal/agentvideo"
	"yourdesk/internal/awake"
	"yourdesk/internal/clipboard"
	"yourdesk/internal/desktop"
	"yourdesk/internal/filetransfer"
	"yourdesk/internal/framepool"
	"yourdesk/internal/input"
	"yourdesk/internal/optimization"
	"yourdesk/internal/p2p"
	"yourdesk/internal/peertransport"
	"yourdesk/internal/prelogin"
	"yourdesk/internal/remoteaudio"
	"yourdesk/internal/remotedata"
	"yourdesk/internal/signaling"
	"yourdesk/internal/streamconfig"
	"yourdesk/internal/streampipeline"
	"yourdesk/internal/terminal"
	"yourdesk/internal/video"
)

var incomingGeneration atomic.Uint64
var incomingPeer atomic.Pointer[p2p.Peer]
var activeSession atomic.Bool

var errBusy = errors.New("Client 已有遠端工作階段")

// admit 在接通之前確認能否提供連線，檢視端才能立即得知原因，不必等到逾時。
func admit(filesOnly bool) (p2p.Refusal, error) {
	if activeSession.Load() {
		return p2p.RefusedBusy, errBusy
	}
	if !filesOnly {
		if err := inputPermissions(); err != nil {
			return p2p.RefusedPermission, err
		}
	}
	return "", nil
}

// 測試以模擬的螢幕與命令列執行完整的桌面流程，不需要系統權限。
var (
	newCapturer      = desktop.NewLiveCapturer
	inputPermissions = input.EnsurePermissions
	registerTerminal = terminal.Register
)

type Options struct {
	Headless              bool
	Version               string
	DisableClipboard      bool
	DisableRemoteData     bool
	PrimaryDisplayOnly    bool
	OnState               func(string)
	Transport             peertransport.Mode
	Display, FPS, Quality int
	CodecGoal             optimization.Goal
	Codec                 string
}

func Stream(ctx context.Context, sig *signaling.Client, options Options) error {
	if options.Headless {
		return commandSession(ctx, sig, options)
	}
	// 最先登記，於編碼器與擷取器都關閉後才執行。
	defer framepool.Release()
	view := newDesktopView(options)
	var configPeer atomic.Pointer[p2p.Peer]
	settings := newViewerSettings(func(result *streamconfig.Result) {
		if p := configPeer.Load(); p != nil {
			_ = p.SendControl(p2p.Control{Type: "stream-config-result", StreamResult: result})
		}
	})
	var clipboardSync *clipboard.Sync
	var recovery pictureRecovery
	var terminalActive atomic.Bool
	var authorized atomic.Bool
	var closeDesktop func()
	peer, err := p2p.NewHostWithTransport(ctx, sig, options.Transport, func(c p2p.Control) {
		if c.Type == "video-capabilities" {
			settings.announce(c)
			return
		}
		if !authorized.Load() {
			return
		}
		if !options.DisableClipboard && clipboardSync.Handle(c) {
			return
		}
		if c.Type == "quality-profile" || c.Type == "stream-config" {
			settings.configure(c)
			return
		}
		view.handle(c)
	}, p2p.HostOptions{FilesOnly: !options.DisableRemoteData, Admit: admit})
	if err != nil {
		return err
	}
	defer func() {
		authorized.Store(false)
		peer.Close()
		view.close(func() {
			if closeDesktop != nil {
				closeDesktop()
			}
		})
	}()
	if !activeSession.CompareAndSwap(false, true) {
		return errBusy
	}
	defer activeSession.Store(false)
	sessionGeneration := incomingGeneration.Add(1)
	incomingPeer.Store(peer)
	defer incomingPeer.CompareAndSwap(peer, nil)
	// 螢幕關閉時無法擷取，點亮也需要時間，因此不等通道開啟。
	// 部分 Windows 裝置關閉螢幕後會進入待機，傳檔時也維持螢幕開啟。
	defer awake.Hold("remote session", !peer.FilesOnly() || runtime.GOOS == "windows")()
	connected := make(chan struct{}) // 已回報連線；擷取狀態須在其後，否則會被蓋掉。
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-peer.Done():
			return
		case <-peer.Opened():
		}
		if options.OnState != nil {
			options.OnState("connected")
		}
		close(connected)
		fmt.Printf("YOURDESK_UI_EVENT {\"event\":\"host-connected\",\"session\":%d}\n", sessionGeneration)
		select {
		case <-ctx.Done():
		case <-peer.Done():
		}
		if options.OnState != nil {
			options.OnState("disconnected")
		}
		fmt.Printf("YOURDESK_UI_EVENT {\"event\":\"host-disconnected\",\"session\":%d}\n", sessionGeneration)
	}()
	// The signed signaling answer selects file-only mode before any permission
	// prompt, OS capture, encoder or clipboard service is started. Desktop
	// callbacks stay unauthorized for this branch for the entire connection.
	if peer.FilesOnly() {
		return filesSession(ctx, peer)
	}
	defer framepool.LimitGarbage()()
	switch video.Codec(options.Codec) {
	case video.CodecSoftwareAV1, video.CodecHardwareAV1, video.CodecAuto, video.CodecHardwareH264, video.CodecHardwareHEVC:
		// 第一張影片影格會等編碼器探測完成；沒有收到主程式策略的被控端要多等約 0.3 秒。
		video.WarmIntraCapabilities()
	case video.CodecSoftwareH264, video.CodecHardwareJPEG, video.CodecSoftwareJPEG:
	default:
		return fmt.Errorf("不支援的影像編碼：%s", options.Codec)
	}
	// JPEG remains the legacy/failure fallback for desktop sessions only.
	jpegEncoder, jpegSelection := video.NewJPEGEncoderForCodec(video.Codec(options.Codec))
	slog.Info("JPEG 相容編碼器", "selected", jpegSelection.Selected)
	capturer := newCapturer()
	closeDesktop = func() {
		capturer.Close()
		jpegEncoder.Close()
	}
	if !options.DisableClipboard {
		clipboardSync = clipboard.New()
	}
	configPeer.Store(peer)
	authorized.Store(true)
	audioSource := &remoteaudio.Source{}
	audioCtx, stopAudio := context.WithCancel(ctx)
	audioDone := make(chan struct{})
	go func() { defer close(audioDone); audioSource.Run(audioCtx, peer.SendAudio) }()
	defer func() { stopAudio(); <-audioDone }()
	_ = peer.RegisterCommand("audio.capabilities", func(commandCtx context.Context) (any, error) {
		if !authorized.Load() || commandCtx.Err() != nil {
			return nil, fmt.Errorf("聲音連線未授權或已結束")
		}
		return remoteaudio.CachedCapabilities(), nil
	})
	_ = peer.RegisterCommandParams("audio.configure", func(commandCtx context.Context, data json.RawMessage) (any, error) {
		if !authorized.Load() || commandCtx.Err() != nil {
			return nil, fmt.Errorf("聲音連線未授權或已結束")
		}
		var settings remoteaudio.Settings
		if err := json.Unmarshal(data, &settings); err != nil {
			return nil, err
		}
		return audioSource.Configure(settings)
	})

	if runtime.GOOS == "windows" {
		_ = peer.RegisterCommand("input.secure-attention", func(commandCtx context.Context) (any, error) {
			if !authorized.Load() {
				return nil, errors.New("遠端工作階段尚未授權")
			}
			if err := commandCtx.Err(); err != nil {
				return nil, err
			}
			if err := prelogin.SendSecureAttention(commandCtx); err != nil {
				return nil, err
			}
			return map[string]bool{"submitted": true}, nil
		})
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		// IME clients use the existing command advertisement to distinguish older
		// Hosts that only understand physical key events. This command is read-only.
		_ = peer.RegisterCommand("input.text-capabilities", func(commandCtx context.Context) (any, error) {
			if err := commandCtx.Err(); err != nil {
				return nil, err
			}
			return map[string]any{"supported": true, "maxBytes": input.MaxTextBytes}, nil
		})
	}
	if !options.DisableRemoteData {
		filetransfer.Register(peer, authorized.Load)
		remotedata.Register(peer, authorized.Load)
		registerTerminal(peer, authorized.Load, terminalActive.Store)
	}
	_ = peer.RegisterCommand("input.reset", func(commandCtx context.Context) (any, error) {
		if err := commandCtx.Err(); err != nil {
			return nil, err
		}
		if !authorized.Load() {
			return nil, fmt.Errorf("工作階段已結束")
		}
		view.releaseInput()
		return map[string]bool{"released": true}, nil
	})
	_ = peer.RegisterCommand("video.keyframe", func(commandCtx context.Context) (any, error) {
		if err := commandCtx.Err(); err != nil {
			return nil, err
		}
		if !authorized.Load() {
			return nil, fmt.Errorf("工作階段已結束")
		}
		if !recovery.request(time.Now()) {
			return map[string]bool{"accepted": true, "coalesced": true}, nil
		}
		return map[string]bool{"accepted": true}, nil
	})

	view.agent.register(peer, func(commandCtx context.Context, request agentvideo.Request) (agentvideo.State, error) {
		state, err := view.configure(commandCtx, capturer, request)
		if err == nil {
			recovery.restart()
		}
		return state, err
	}, view.snapshot, authorized.Load)
	if !options.DisableClipboard {
		go clipboardSync.Run(ctx, peer)
	}
	fmt.Println(`YOURDESK_UI_EVENT {"event":"host-ready"}`)
	fmt.Println(`YOURDESK_UI_EVENT {"event":"authenticated"}`)
	slog.Info("遠端通道配對完成", "transport", peer.TransportMode())
	// 通道建立後才固定策略，Host 等待配對期間仍可接收背景偵測結果。
	policy := optimization.Snapshot()
	slog.Info("套用本機影像策略", "version", policy.Version, "compareBytes", policy.CompareBytes, "verifiedEncoders", len(policy.Encoders))

	captureTickFPS := max(minimumStreamFPS, options.FPS)
	ticker := time.NewTicker(time.Second / time.Duration(captureTickFPS))
	defer ticker.Stop()
	var captureFPS atomic.Int32
	captureFPS.Store(int32(captureTickFPS))
	encoder := newFrameEncoder(settings, options, policy, jpegEncoder, peer.SendControl, func(fps int) { captureFPS.Store(int32(fps)) })
	defer encoder.close()
	var lastDisplayReport time.Time
	var idleRefresh idleFrameRefresh
	captureUnavailable := false
	captureFailure := "" // 每張影格都會重試，相同的原因只記錄一次。
	var backlog frameBacklog
	var lastCapture time.Time
	// 啟動擷取與編碼器各需要數十到數百毫秒，趁通道尚未開啟時完成。只先準備一張，通道一開啟就送出；
	// 這段期間的變動由緊接著的下一張補上，不必等畫面更新或重新截圖。
	prepared, ready := false, false
	captureStage := func(stageCtx context.Context) (capturedFrame, error) {
		if prepared && !ready {
			if err := peer.WaitScreen(stageCtx); err != nil {
				return capturedFrame{}, err
			}
			ready = true
		}
		if terminalActive.Load() {
			select {
			case <-peer.Done():
				return capturedFrame{}, io.EOF
			case <-stageCtx.Done():
				return capturedFrame{}, stageCtx.Err()
			case <-time.After(100 * time.Millisecond):
				framepool.Drain()
				return capturedFrame{}, streampipeline.Skip
			}
		}
		if prepared {
			select {
			case <-stageCtx.Done():
				return capturedFrame{}, stageCtx.Err()
			case <-peer.Done():
				return capturedFrame{}, io.EOF
			case <-ticker.C:
			}
		}
		prepared = true
		if fps := int(captureFPS.Load()); fps > 0 && fps != captureTickFPS {
			ticker.Reset(time.Second / time.Duration(fps))
			captureTickFPS = fps
		}
		if time.Since(lastCapture) < 100*time.Millisecond && peer.ControlBusy() {
			return capturedFrame{}, streampipeline.Skip
		}
		if backlog.lagging(time.Now()) {
			return capturedFrame{}, streampipeline.Skip
		}
		lastCapture = time.Now()
		shown := view.next(capturer, lastCapture)
		if shown.changed || shown.answer || time.Since(lastDisplayReport) >= time.Second {
			_ = peer.SendControl(p2p.Control{Type: "keyboard-capabilities", Platform: runtime.GOOS, AppVersion: options.Version, EnhancementSupported: true, PixelScroll: input.PixelScroll, StreamCapabilities: streamconfig.Advertise(settings.session)})
			_ = peer.SendControl(p2p.Control{Type: "displays", Display: &shown.index, DisplayCount: shown.count, DisplayRequest: shown.request})
			lastDisplayReport = time.Now()
		}
		unavailable := func() {
			select {
			case <-connected:
			default:
				return // 稍後仍無法擷取時再回報。
			}
			if !captureUnavailable && options.OnState != nil {
				options.OnState("capture-unavailable")
			}
			captureUnavailable = true
		}
		if shown.count == 0 {
			unavailable()
			return capturedFrame{}, streampipeline.Skip
		}
		if shown.view.Mode == "paused" {
			framepool.Drain()
			return capturedFrame{}, streampipeline.Skip
		}
		img, refresh, err := idleRefresh.capture(recovery.capture.Swap(false) || shown.changed || captureTickFPS == minimumStreamFPS,
			func() (image.Image, error) { return capturer.Capture(shown.index) },
			func() (image.Image, error) { return desktop.Snapshot(capturer, shown.index) })
		if err != nil {
			if !errors.Is(err, desktop.ErrNoNewFrame) {
				if reason := err.Error(); reason != captureFailure {
					captureFailure = reason
					slog.Warn("capture failed", "error", err)
				}
				unavailable()
			}
			return capturedFrame{}, streampipeline.Skip
		}

		if captureUnavailable {
			// 桌面重新可用時淘汰舊佇列並重建編碼參考，第一張送完整影格。
			shown.epoch = recoveredCaptureEpoch(&view.epoch, shown.epoch)
			if options.OnState != nil {
				options.OnState("capture-restored")
			}
		}
		captureUnavailable, captureFailure = false, ""
		if region := shown.view.Region; region != agentvideo.Full() {
			cropped := region.Crop(img)
			framepool.Put(img)
			img = cropped
		}
		backlog.add(lastCapture)
		return capturedFrame{Image: img, Refresh: refresh, Display: shown.index, Epoch: shown.epoch, ViewID: shown.view.ViewID, Content: idleRefresh.content}, nil
	}
	encodeStage := func(stageCtx context.Context, raw capturedFrame) (encodedFrames, error) {
		if err := stageCtx.Err(); err != nil {
			return encodedFrames{}, err
		}
		if !view.shows(raw.ViewID) {
			return encodedFrames{}, streampipeline.Skip
		}
		if encoder.sequence == 0 {
			settings.awaitCodecs(stageCtx, peer.Opened(), peer.Done(), codecAnnounceWait)
		}
		if terminalActive.Load() {
			return encodedFrames{}, streampipeline.Skip // 命令列不顯示畫面；整張畫面會占用它的頻寬。
		}
		return encoder.encode(raw, recovery.lost.Load())
	}
	sendStage := func(stageCtx context.Context, batch encodedFrames) error {
		if peer.WaitScreen(stageCtx) != nil {
			return nil // 連線已結束，由擷取階段停止整個流程。
		}
		sendCtx, release := view.agent.beginSend(stageCtx)
		defer release()
		if view.paused() || batch.Epoch != view.epoch.Load() || batch.Recovery != recovery.lost.Load() {
			return nil
		}
		for _, frame := range batch.Frames {
			frame.ViewID = batch.ViewID
			if err := stageCtx.Err(); err != nil {
				return err
			}
			if err := peer.SendFrameLimited(sendCtx, frame, settings.transmitLimit); err != nil {
				if errors.Is(err, p2p.ErrFrameDropped) || stageCtx.Err() == nil && sendCtx.Err() != nil {
					recovery.restart()
					return nil
				}
				return err
			}
		}
		return nil
	}
	err = streampipeline.Run(ctx, streampipeline.Stages[capturedFrame, encodedFrames]{
		Capture: captureStage,
		Encode: func(stageCtx context.Context, raw capturedFrame) (encodedFrames, error) {
			batch, err := encodeStage(stageCtx, raw)
			// 編碼器返回前已讀完或複製來源，擷取端可重用這張像素。
			framepool.Put(raw.Image)
			if err != nil {
				backlog.done()
			}
			return batch, err
		},
		Send: func(stageCtx context.Context, batch encodedFrames) error {
			defer backlog.done()
			return sendStage(stageCtx, batch)
		},
	})
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Disconnect 關閉本次已配對工作階段；接收連線的生命週期由呼叫者管理。
func Disconnect() {
	if peer := incomingPeer.Load(); peer != nil {
		_ = peer.Close()
	}
}
