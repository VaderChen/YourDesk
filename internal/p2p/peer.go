package p2p

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
	"yourdesk/internal/eventqueue"
	"yourdesk/internal/peertransport"
	"yourdesk/internal/rawkey"
	"yourdesk/internal/signaling"
	"yourdesk/internal/streamconfig"
)

const (
	ScreenChannel    = "screen"
	ControlChannel   = "control"
	ClipboardChannel = "clipboard"
	AudioChannel     = "audio-v1"
	chunkSize        = 28 * 1024
	frameHeaderSize  = 44
	maxScreenBuffer  = 2 * 1024 * 1024
	tailProbes       = 1 // 傳輸層收到一次較晚資料的確認即可判定遺失。
)

type Frame struct {
	ViewID   uint64 // 只在對端主動啟用 Agent 視野協定後使用。
	Display  int    // -1 表示舊版未提供螢幕資訊。
	Codec    byte   // 0=JPEG、1=H.264、2=HEVC；沿用保留的標頭位元組。
	Sequence uint64
	Width    uint32
	Height   uint32
	X        uint32
	Y        uint32
	Keyframe bool
	JPEG     []byte
}

// EnhancementReport 回報來源實際使用的尺寸及影片目標碼率；零碼率表示品質控制。
type EnhancementReport struct {
	ConfigRevision uint64 `json:"configRevision,omitempty"`
	Enabled        bool   `json:"enabled"`
	SourceWidth    int    `json:"sourceWidth"`
	SourceHeight   int    `json:"sourceHeight"`
	StreamWidth    int    `json:"streamWidth"`
	StreamHeight   int    `json:"streamHeight"`
	Bitrate        int    `json:"bitrate"`
}
type Control struct {
	Text                      string                     `json:"text,omitempty"`
	ClipboardPriorityConsumed uint64                     `json:"clipboardPriorityConsumed,omitempty"`
	ClipboardConsumed         uint64                     `json:"clipboardConsumed,omitempty"`
	ViewID                    uint64                     `json:"viewID,omitempty"`
	CommandCapabilities       *CommandCapabilities       `json:"commandCapabilities,omitempty"`
	CommandRequest            *CommandRequest            `json:"commandRequest,omitempty"`
	CommandResponse           *CommandResponse           `json:"commandResponse,omitempty"`
	AppVersion                string                     `json:"appVersion,omitempty"`
	KeyframeInterval          int                        `json:"keyframeInterval,omitempty"`
	StreamConfig              *streamconfig.Request      `json:"streamConfig,omitempty"`
	StreamCapabilities        *streamconfig.Capabilities `json:"streamCapabilities,omitempty"`
	StreamResult              *streamconfig.Result       `json:"streamResult,omitempty"`
	EnhancementReport         *EnhancementReport         `json:"enhancementReport,omitempty"`
	ImageEnhancement          bool                       `json:"imageEnhancement,omitempty"`
	EnhancementSupported      bool                       `json:"enhancementSupported,omitempty"`
	DisableMapping            bool                       `json:"disableMapping,omitempty"`
	Platform                  string                     `json:"platform,omitempty"`
	VideoCodec                byte                       `json:"videoCodec,omitempty"`
	EncodingMode              string                     `json:"encodingMode,omitempty"`
	RawKey                    *rawkey.Event              `json:"rawKey,omitempty"`
	Profile                   string                     `json:"profile,omitempty"`
	ViewWidth                 int                        `json:"viewWidth,omitempty"`
	ViewHeight                int                        `json:"viewHeight,omitempty"`
	Clipboard                 []byte                     `json:"clipboard,omitempty"`
	DisplayRequest            uint64                     `json:"displayRequest,omitempty"`
	Display                   *int                       `json:"display,omitempty"`
	DisplayCount              int                        `json:"displayCount,omitempty"`
	HardwareDecodeCodecs      []byte                     `json:"hardwareDecodeCodecs,omitempty"`
	Codecs                    []byte                     `json:"codecs,omitempty"`
	Type                      string                     `json:"type"`
	X                         float64                    `json:"x,omitempty"`
	Y                         float64                    `json:"y,omitempty"`
	Button                    int                        `json:"button,omitempty"`
	Down                      bool                       `json:"down,omitempty"`
	Key                       string                     `json:"key,omitempty"`
	Delta                     float64                    `json:"delta,omitempty"`
	DeltaX                    float64                    `json:"deltaX,omitempty"`
	Pixels                    bool                       `json:"pixels,omitempty"`      // Delta、DeltaX 為像素而非行數
	PixelScroll               bool                       `json:"pixelScroll,omitempty"` // 被控端支援 Pixels 與 DeltaX
}

type Peer struct {
	negotiation         negotiation
	transportSamples    transportSampler
	transportFlushed    chan struct{} // 只有虛擬傳輸使用；結束通知送出後關閉。
	closeOnce           sync.Once
	closeErr            error // 由 closeOnce 保護
	clipboardFlow       clipboardFlowState
	clipboardPacer      clipboardPacer // 由 clipboardWriteMu 保護
	controlDispatchOnce sync.Once
	controlInbox        *eventqueue.Queue[Control]
	controlStarted      atomic.Pointer[time.Time]
	controlOverflowOnce sync.Once
	clipboardSendOnce   sync.Once
	clipboardSendGate   [2]chan struct{}
	clipboardWake       [2]chan struct{} // 可能已有空間；等待中的傳送重新檢查。
	clipboardWriteMu    sync.Mutex
	livenessOnce        sync.Once
	sentBytes           atomic.Uint64
	receivedBytes       atomic.Uint64
	receivedMessages    atomic.Uint64
	transportMode       peertransport.Mode
	filesOnly           atomic.Bool
	commandsOnce        sync.Once
	commands            commandState
	pc                  *webrtc.PeerConnection
	screen              *webrtc.DataChannel
	screenQueue         screenQueue
	screenLink          screenLink
	screenWakeOnce      sync.Once
	screenWake          chan struct{} // 影像已確認到需要再次檢查的量；由 screenWakeOnce 建立。
	lossPause           lossPause     // 只由影像的傳送工作者使用。
	arrivals            arrivals
	screenPacer         screenPacer
	audioQueue          screenQueue
	audioSent           time.Time // 最近一次送出聲音；以下三項由 audioWriteMu 保護。
	audioResume         time.Time // 在此之前先保留聲音。
	audioHeld           [][]byte
	pathDelay           networkDelay
	paths               *pathFailover // 建立連線時設定，之後不變。
	pathMoves           atomic.Uint32 // 檢視端改道的次數。
	tail                tailProbe
	stall               stallProbe
	audioPath           audioPath
	control             *webrtc.DataChannel
	audio               *webrtc.DataChannel
	audioInbox          chan []byte
	audioWriteMu        sync.Mutex
	clipboard           *webrtc.DataChannel
	clipboardInbox      chan []byte
	clipboardDone       chan struct{}
	clipboardOnce       sync.Once
	mu                  sync.RWMutex
	closed              bool
	disconnectReason    string
	done                chan struct{}
	doneOnce            sync.Once
	opened              chan struct{} // 控制通道開啟後關閉。
	openOnce            sync.Once
	setupOnce           sync.Once
	controlSender       orderedControlSender
	controlCongested    atomic.Bool
	lastBusyMove        atomic.Int64
}

// 測試時清空，不連線到外部。
var iceServers = []webrtc.ICEServer{{URLs: []string{"stun:stun.l.google.com:19302", "stun:stun.cloudflare.com:3478"}}}

func config() webrtc.Configuration {
	return webrtc.Configuration{
		ICEServers:         iceServers,
		ICETransportPolicy: webrtc.ICETransportPolicyAll,
	}
}

func NewHost(ctx context.Context, signal *signaling.Client, onControl func(Control)) (*Peer, error) {
	return NewHostWithTransport(ctx, signal, peertransport.Native, onControl)
}
func NewHostWithTransport(ctx context.Context, signal *signaling.Client, mode peertransport.Mode, onControl func(Control), options ...HostOptions) (*Peer, error) {
	filesSupported := len(options) > 0 && options[0].FilesOnly
	// 待機範圍於收到 answer 或返回時結束；先記錄位址，再收集 ICE 候選。
	waiting, stopWaiting := context.WithCancelCause(ctx)
	defer stopWaiting(nil)
	offered, addressErr := readLocalAddresses()
	paths := newPathFailover()
	pc, link, err := newTransportPC(ctx, waiting, signal, mode, true, "", paths)
	if err != nil {
		return nil, err
	}
	p := &Peer{pc: pc, paths: paths, done: make(chan struct{}), opened: make(chan struct{}), audioInbox: make(chan []byte, 8), clipboardInbox: make(chan []byte, 128), clipboardDone: make(chan struct{})}
	p.bindTransport(link, mode)
	p.watchPath(pc)
	p.bindConnectionStates(pc)

	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		switch dc.Label() {
		case AudioChannel:
			p.bindAudio(dc)
		case ClipboardChannel:
			p.bindClipboard(dc)
		case ScreenChannel:
			p.mu.Lock()
			p.screen = dc
			p.mu.Unlock()
			p.onMessage(dc, nil)
		case ControlChannel:
			p.bindControl(dc, onControl)
		}
	})
	// Host creates channels so their semantics are explicit on both peers.
	if p.screen, err = pc.CreateDataChannel(ScreenChannel, screenChannelOptions()); err != nil {
		_ = pc.Close()
		return nil, err
	}
	p.onMessage(p.screen, nil)
	control, err := pc.CreateDataChannel(ControlChannel, &webrtc.DataChannelInit{Ordered: boolPtr(true)})
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	dc, err := pc.CreateDataChannel(ClipboardChannel, &webrtc.DataChannelInit{Ordered: boolPtr(true)})
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	p.bindClipboard(dc)
	audio, err := pc.CreateDataChannel(AudioChannel, audioChannelOptions())
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	p.bindAudio(audio)
	// This channel is created locally by the host, so OnDataChannel is not
	// invoked for it. Bind the callbacks explicitly.
	p.bindControl(control, onControl)
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	gathered := watchGather(pc)
	if err = pc.SetLocalDescription(offer); err != nil {
		_ = pc.Close()
		return nil, err
	}
	if err = gathered.wait(ctx, hostGatherLimit); err != nil {
		_ = pc.Close()
		return nil, err
	}
	if err := rejectRelay(pc.LocalDescription().SDP); err != nil {
		_ = pc.Close()
		return nil, err
	}
	description := transportDescription{SessionDescription: *pc.LocalDescription(), NegotiationVersion: 1, Capabilities: peertransport.Modes()}
	if filesSupported {
		description.FilesVersion = 1
	}
	if link != nil {
		sealed, sealErr := signal.SealTransport(description.SDP, link.Offer())
		if sealErr != nil {
			_ = pc.Close()
			return nil, sealErr
		}
		description.Transport = &transportOffer{Version: 1, Mode: mode, Secret: sealed}
	}
	// 直連已有 Viewer 等候；虛擬傳輸自行處理網路切換。
	if link == nil && !signal.IsDirect() && addressErr == nil {
		go watchNetwork(waiting, offered, readLocalAddresses, networkWatchInterval, func() { stopWaiting(ErrNetworkChanged) })
	}
	reply, replied := directReply(waiting, signal, link != nil)
	e, err := signal.OfferAndReceive(reply, description)
	for err == nil && answersOther(e, description) {
		e, err = signal.OfferAndReceive(reply, description) // 重新送出 offer，讓對端改用它。
	}
	replied()
	stopWaiting(nil)
	if err != nil {
		_ = pc.Close()
		if errors.Is(context.Cause(waiting), ErrNetworkChanged) {
			return nil, ErrNetworkChanged
		}
		return nil, err
	}
	if selected, ok := requestedTransport(e, description); ok {
		// 先關閉尚未連上的原生 Peer，保持單一通道；最多升級一次。
		_ = p.Close()
		negotiation, cancel := context.WithTimeout(ctx, 75*time.Second)
		defer cancel()
		return NewHostWithTransport(negotiation, signal, selected, onControl, options...)
	}
	if e.Kind != signaling.KindAnswer {
		_ = pc.Close()
		return nil, fmt.Errorf("預期 answer，收到 %s", e.Kind)
	}
	var answer transportDescription
	if err := e.DecodePayload(&answer); err != nil {
		_ = pc.Close()
		return nil, err
	}
	if err := validateTransport(answer, mode); err != nil {
		_ = pc.Close()
		return nil, err
	}
	if err := validateSessionMode(answer, filesSupported); err != nil {
		_ = pc.Close()
		return nil, err
	}
	// The authenticated answer is validated before ICE can connect or deliver
	// control callbacks. This mode never changes during the peer's lifetime.
	p.filesOnly.Store(answer.SessionMode == "files")
	if err := rejectRelay(answer.SDP); err != nil {
		_ = pc.Close()
		return nil, err
	}
	if len(options) > 0 && options[0].Admit != nil {
		if reason, err := options[0].Admit(p.FilesOnly()); err != nil {
			_ = pc.Close()
			refuse(signal, reason)
			return nil, err
		}
	}
	if answer.Video != nil && onControl != nil {
		onControl(answer.Video.Control())
	}
	if answer.PathFailover {
		paths.allowSwitch()
	}
	if err := remoteDescription(pc, answer.SessionDescription); err != nil {
		_ = pc.Close()
		return nil, err
	}
	go hastenPath(pc, p.Done())
	contended := signal.Contended()
	if !signal.IsDirect() {
		contended = p.watchContenders(signal, e)
	}
	if contended != nil {
		go p.yieldWhenStale(contended)
	}
	return p, nil
}

func NewViewer(ctx context.Context, signal *signaling.Client, onFrame func(Frame), onControl ...func(Control)) (*Peer, error) {
	return NewViewerWithTransport(ctx, signal, peertransport.Native, onFrame, onControl...)
}
func NewViewerWithTransport(ctx context.Context, signal *signaling.Client, mode peertransport.Mode, onFrame func(Frame), onControl ...func(Control)) (*Peer, error) {
	return newViewerWithTransport(ctx, signal, mode, viewerOptions{}, onFrame, onControl...)
}

// NewDesktopViewer 另外在 answer 中附上可接收的影片格式。
func NewDesktopViewer(ctx context.Context, signal *signaling.Client, mode peertransport.Mode, video func() (VideoCapabilities, bool), onFrame func(Frame), onControl ...func(Control)) (*Peer, error) {
	return newViewerWithTransport(ctx, signal, mode, viewerOptions{video: video}, onFrame, onControl...)
}

// NewFilesViewerWithTransport fails closed against older Hosts: silently
// falling back to a desktop peer would capture and transmit their screen.
func NewFilesViewerWithTransport(ctx context.Context, signal *signaling.Client, mode peertransport.Mode) (*Peer, error) {
	return newViewerWithTransport(ctx, signal, mode, viewerOptions{filesOnly: true}, nil)
}

var errFilesUnsupported = errors.New("對端不支援獨立檔案傳輸工作階段，請更新遠端程式")

func newViewerWithTransport(ctx context.Context, signal *signaling.Client, mode peertransport.Mode, options viewerOptions, onFrame func(Frame), onControl ...func(Control)) (*Peer, error) {
	filesOnly := options.filesOnly
	description, selected, err := receiveTransportDescription(ctx, signal, mode)
	if err != nil {
		return nil, err
	}
	if filesOnly && description.FilesVersion != 1 {
		return nil, errFilesUnsupported
	}
	mode = selected
	transportAddress := ""
	if description.Transport != nil {
		transportAddress, err = signal.OpenTransport(description.SDP, description.Transport.Secret)
		if err != nil {
			return nil, err
		}
	}
	p := &Peer{paths: newPathFailover(), done: make(chan struct{}), opened: make(chan struct{}), audioInbox: make(chan []byte, 8), clipboardInbox: make(chan []byte, 128), clipboardDone: make(chan struct{})}
	p.filesOnly.Store(filesOnly)
	// connect 依 offer 建立連線並回覆。第一次以外，準備好回覆後才取代原本的連線。
	connect := func(offer transportDescription, first bool) error {
		pc, link, err := newTransportPC(ctx, nil, signal, mode, false, transportAddress, p.paths)
		if err != nil {
			return err
		}
		if first {
			p.pc = pc
			p.bindTransport(link, mode)
		}
		p.watchPath(pc)
		p.bindConnectionStates(pc)
		p.bindViewerChannels(pc, onFrame, onControl)
		if err := prepareAnswer(ctx, pc, offer.SessionDescription); err != nil {
			_ = pc.Close()
			return err
		}
		if !first && !p.replace(pc) {
			return pc.Close()
		}
		answer := transportDescription{SessionDescription: *pc.LocalDescription(), OfferHash: offerHash(offer.SDP)}
		if filesOnly {
			answer.FilesVersion = 1
			answer.SessionMode = "files"
		}
		if mode != peertransport.Native {
			answer.Transport = &transportOffer{Version: 1, Mode: mode}
		} else {
			answer.PathFailover = true
		}
		if options.video != nil {
			if capabilities, ok := options.video(); ok {
				answer.Video = &capabilities
			}
		}
		// 對端收到後可能在傳送完成前就已接通；這時訊號連線已釋放，傳送的錯誤不影響工作階段。
		if err := signal.Send(ctx, signaling.KindAnswer, answer); err != nil && !p.reachedWith(pc) {
			_ = pc.Close()
			return err
		}
		return nil
	}
	if err := connect(description, true); err != nil {
		return nil, err
	}
	var renegotiate func(transportDescription) error
	if mode == peertransport.Native && !signal.IsDirect() { // 直連沒有保存的 offer。
		renegotiate = func(offer transportDescription) error {
			if filesOnly && offer.FilesVersion != 1 {
				return errFilesUnsupported
			}
			return connect(offer, false)
		}
	}
	p.followOffers(ctx, signal, description.SDP, renegotiate)
	return p, nil
}

func (p *Peer) bindViewerChannels(pc *webrtc.PeerConnection, onFrame func(Frame), onControl []func(Control)) {
	var assembler frameAssembler
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		switch dc.Label() {
		case AudioChannel:
			p.bindAudio(dc)
		case ClipboardChannel:
			p.bindClipboard(dc)
		case ScreenChannel:
			p.mu.Lock()
			p.screen = dc
			p.mu.Unlock()
			p.onMessage(dc, func(m webrtc.DataChannelMessage) {
				if p.FilesOnly() {
					return
				}
				if f, ok := assembler.add(m.Data); ok && onFrame != nil {
					onFrame(f)
				}
			})
		case ControlChannel:
			p.bindControl(dc, func(c Control) {
				for _, handler := range onControl {
					if handler != nil {
						handler(c)
					}
				}
			})
		}
	})
}

// prepareAnswer 套用 offer 並收集本機位址，完成後可由 LocalDescription 取得回覆。
func prepareAnswer(ctx context.Context, pc *webrtc.PeerConnection, offer webrtc.SessionDescription) error {
	if err := rejectRelay(offer.SDP); err != nil {
		return err
	}
	if err := remoteDescription(pc, offer); err != nil {
		return err
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return err
	}
	gathered := watchGather(pc)
	if err = pc.SetLocalDescription(answer); err != nil {
		return err
	}
	if err = gathered.wait(ctx, viewerGatherLimit); err != nil {
		return err
	}
	return rejectRelay(pc.LocalDescription().SDP)
}

var ErrFrameDropped = errors.New("畫面傳輸壅塞，影格已捨棄")

func (p *Peer) SendFrame(f Frame) error {
	err := p.SendFrameChecked(f)
	if f.Codec == 0 && errors.Is(err, ErrFrameDropped) {
		return nil
	}
	return err
}

// SendFrameChecked 對 JPEG 也回報丟幀，供管線重建差異基底。壅塞時立即返回。
func (p *Peer) SendFrameChecked(f Frame) error {
	return p.sendFrame(f, func(dc *webrtc.DataChannel, _ int) error {
		if p.controlBackpressure() || dc.ReadyState() != webrtc.DataChannelStateOpen || dc.BufferedAmount() > maxScreenBuffer {
			return ErrFrameDropped
		}
		return nil
	})
}

// SendFrameLimited 依應用層位元率逐片傳送，包含影格標頭。每片重新取得上限，調整後立即生效。
// 每片先等待其傳輸預算與傳輸佇列排空；控制與剪貼簿通道不共用此等待。
// 佇列停滯超過 screenStallLimit 才回報 ErrFrameDropped。
// 呼叫端須依影格順序由單一傳送工作者呼叫，以保留編碼參考關係。
func (p *Peer) SendFrameLimited(ctx context.Context, f Frame, limit func() int) error {
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	return p.sendFrame(f, func(dc *webrtc.DataChannel, size int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.waitScreenPace(ctx, dc, size, limit(), timer); err != nil {
			return err
		}
		if err := p.waitLossRecovery(ctx, dc); err != nil {
			return err
		}
		return p.waitScreenWritable(ctx, dc)
	})
}

func (p *Peer) sendFrame(f Frame, beforeSend func(*webrtc.DataChannel, int) error) error {
	if p.FilesOnly() {
		return errors.New("檔案工作階段不傳送桌面影像")
	}
	p.mu.RLock()
	dc := p.screen
	closed := p.closed
	p.mu.RUnlock()
	if closed || dc == nil {
		return errors.New("screen channel 尚未連線")
	}
	if len(f.JPEG) == 0 {
		return errors.New("空白影格")
	}
	total := (len(f.JPEG) + chunkSize - 1) / chunkSize
	headerSize := frameHeaderSize
	if f.ViewID != 0 {
		headerSize += 8
	}
	var msg []byte
	for i := 0; i < total; i++ {
		start, end := i*chunkSize, (i+1)*chunkSize
		if end > len(f.JPEG) {
			end = len(f.JPEG)
		}
		if err := beforeSend(dc, headerSize+end-start); err != nil {
			return err
		}
		if msg == nil {
			// Pion SCTP 在 Send 返回前複製 payload；同張影格的後續分片
			// 可重用暫存。緩衝僅屬於這次呼叫，不跨影格或並行傳送共用。
			msg = make([]byte, headerSize+min(chunkSize, len(f.JPEG)))
		}
		msg = msg[:headerSize+end-start]
		binary.BigEndian.PutUint64(msg[0:8], f.Sequence)
		binary.BigEndian.PutUint32(msg[8:12], f.Width)
		binary.BigEndian.PutUint32(msg[12:16], f.Height)
		binary.BigEndian.PutUint32(msg[16:20], uint32(i))
		binary.BigEndian.PutUint32(msg[20:24], uint32(total))
		binary.BigEndian.PutUint64(msg[24:32], uint64(time.Now().UnixNano()))
		binary.BigEndian.PutUint32(msg[32:36], f.X)
		binary.BigEndian.PutUint32(msg[36:40], f.Y)
		if f.Keyframe {
			msg[40] = 1
		}
		msg[41] = f.Codec
		binary.BigEndian.PutUint16(msg[42:44], uint16(f.Display+1))
		if f.ViewID != 0 {
			msg[40] |= 2
			binary.BigEndian.PutUint64(msg[44:52], f.ViewID)
		}
		copy(msg[headerSize:], f.JPEG[start:end])
		if err := p.sendData(dc, msg); err != nil {
			return err
		}
		buffered, now := dc.BufferedAmount(), time.Now()
		p.screenQueue.add(len(msg), buffered, now)
		p.screenLink.add(len(msg), buffered, p.pasting(), uint64(p.rtc().SCTP().Stats().CongestionWindow), now)
	}
	return nil
}

func (p *Peer) SendControl(c Control) error { return p.sendControlData(c, nil) }

// sendControlData 的 data 只能送給已公告 RawData 的對端。
func (p *Peer) sendControlData(c Control, data []byte) error {
	p.mu.RLock()
	dc := p.control
	closed := p.closed
	p.mu.RUnlock()
	if closed || dc == nil {
		return errors.New("control channel 尚未連線")
	}
	// 持續操作時緩衝可能始終未低於低水位，仍定期傳遞目前座標。
	if c.Type == "move" && p.controlBackpressure() && !p.allowBusyMove(dc.BufferedAmount(), time.Now()) {
		return nil
	}
	b, err := encodeRawControl(c, data)
	if err != nil {
		return err
	}
	return p.controlSender.send(func() bool {
		return dc.ReadyState() == webrtc.DataChannelStateOpen
	}, func(b []byte) error { return p.sendData(dc, b) }, b)
}

func (p *Peer) allowBusyMove(buffered uint64, now time.Time) bool {
	if buffered >= 2*controlHighWater {
		return false
	}
	last := p.lastBusyMove.Load()
	return now.UnixMilli()-last >= 100 && p.lastBusyMove.CompareAndSwap(last, now.UnixMilli())
}

func (p *Peer) flushControl() {
	p.mu.RLock()
	dc := p.control
	p.mu.RUnlock()
	if dc == nil {
		return
	}
	_ = p.controlSender.flush(func() bool {
		return dc.ReadyState() == webrtc.DataChannelStateOpen
	}, func(b []byte) error { return p.sendData(dc, b) })
}

// bindControl 處理控制通道的開啟與訊息。
func (p *Peer) bindControl(dc *webrtc.DataChannel, handle func(Control)) {
	p.mu.Lock()
	p.control = dc
	p.mu.Unlock()
	// 被控端建立的通道送出開啟訊息後就能傳送，不必等對端確認，少一次網路來回。
	// 控制通道依序送達，對端必定先收到開啟訊息。對端建立的通道只有 OnOpen。
	var announce sync.Once
	ready := func() {
		announce.Do(func() {
			p.flushControl()
			p.announceCommands()
		})
	}
	dc.OnDial(ready)
	dc.OnOpen(func() {
		ready()
		p.startLiveness()
		p.openOnce.Do(func() { close(p.opened) })
	})
	p.onMessage(dc, func(m webrtc.DataChannelMessage) {
		if c, err := receiveControl(m.Data); err == nil && !p.handleCommand(c) && handle != nil {
			p.dispatchControl(c, handle)
		}
	})
}

// Opened 在控制通道開啟、可以收發訊息時關閉。建立 Peer 之後還要數次網路來回才會開啟；
// 沒有開啟就結束的連線不會關閉它，須同時等待 Done。
func (p *Peer) Opened() <-chan struct{} { return p.opened }

// Done 在 P2P 工作階段失敗或結束時關閉，供上層統一處理生命週期。
func (p *Peer) Done() <-chan struct{} { return p.done }
func (p *Peer) markClosed()           { p.markClosedReason("") }
func (p *Peer) Close() error          { p.markClosed(); return p.closeConnection() }

func rejectRelay(sdp string) error {
	for _, line := range strings.Split(sdp, "\n") {
		if strings.Contains(line, " typ relay") {
			return errors.New("偵測到 relay candidate；YourDesk 僅允許 direct UDP P2P")
		}
	}
	return nil
}

func boolPtr(v bool) *bool       { return &v }
func uint16Ptr(v uint16) *uint16 { return &v }

// 區域網路直連不依赖外部 STUN，離線也可完成 ICE。
func connectionConfig(signal *signaling.Client) webrtc.Configuration {
	if signal.IsDirect() {
		return webrtc.Configuration{}
	}
	return config()
}

// sendData 僅累計成功交給通道的資料；尚在應用程式佇列與傳送失敗不計入。
func (p *Peer) sendData(dc *webrtc.DataChannel, data []byte) error {
	if err := dc.Send(data); err != nil {
		return err
	}
	p.sentBytes.Add(uint64(len(data)))
	now := time.Now()
	label := dc.Label()
	audio := label == AudioChannel
	if label != ScreenChannel {
		p.arrivals.add(label, len(data), now)
	}
	p.tail.sent(audio, now, p.tailProbeDelay(now), p.sendTailProbe)
	if !audio {
		p.stall.add(len(data), now, p.checkStall)
	}
	return nil
}

// onMessage 在解析、重組與佇列處理之前計數，避免丟幀或拒收漏算已收到的資料。
func (p *Peer) onMessage(dc *webrtc.DataChannel, handler func(webrtc.DataChannelMessage)) {
	dc.OnMessage(func(m webrtc.DataChannelMessage) {
		p.receivedBytes.Add(uint64(len(m.Data)))
		p.receivedMessages.Add(1)
		if handler != nil {
			handler(m)
		}
	})
}

// TrafficBytes 回傳此連線影像、控制與剪貼簿通道的累計應用層資料量。
// 包含應用層影格標頭，不包含網路封包標頭、重傳與其他程式的流量。
// 直接使用收送計數，不依賴第三方統計 ID 的唯一性；每個 Peer 獨立累計。
func (p *Peer) TrafficBytes() (sent, received uint64) {
	return p.sentBytes.Load(), p.receivedBytes.Load()
}

// RoundTripMS 只採用被選用的 ICE 連線；沒有有效量測時保留未知。
func (p *Peer) RoundTripMS() *float64 {
	for _, stat := range p.rtc().GetStats() {
		if pair, ok := stat.(webrtc.ICECandidatePairStats); ok && pair.Nominated && pair.State == webrtc.StatsICECandidatePairStateSucceeded && pair.CurrentRoundTripTime > 0 {
			ms := pair.CurrentRoundTripTime * 1000
			return &ms
		}
	}
	return nil
}

// Connected 回報已建立的 P2P 連線，不把僅完成認證視為已連線。
func (p *Peer) Connected() bool {
	return p.rtc().ConnectionState() == webrtc.PeerConnectionStateConnected
}
