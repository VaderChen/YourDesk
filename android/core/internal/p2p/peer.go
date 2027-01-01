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
	"yourdeskandroid/core/internal/peertransport"
	"yourdeskandroid/core/internal/rawkey"
	"yourdeskandroid/core/internal/signaling"
	"yourdeskandroid/core/internal/streamconfig"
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
	Display  int  // -1 表示舊版未提供螢幕資訊。
	Codec    byte // 0=JPEG、1=H.264、2=HEVC；沿用保留的標頭位元組。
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
	CommandCapabilities  *CommandCapabilities       `json:"commandCapabilities,omitempty"`
	CommandRequest       *CommandRequest            `json:"commandRequest,omitempty"`
	CommandResponse      *CommandResponse           `json:"commandResponse,omitempty"`
	AppVersion           string                     `json:"appVersion,omitempty"`
	KeyframeInterval     int                        `json:"keyframeInterval,omitempty"`
	StreamConfig         *streamconfig.Request      `json:"streamConfig,omitempty"`
	StreamCapabilities   *streamconfig.Capabilities `json:"streamCapabilities,omitempty"`
	StreamResult         *streamconfig.Result       `json:"streamResult,omitempty"`
	EnhancementReport    *EnhancementReport         `json:"enhancementReport,omitempty"`
	ImageEnhancement     bool                       `json:"imageEnhancement,omitempty"`
	EnhancementSupported bool                       `json:"enhancementSupported,omitempty"`
	DisableMapping       bool                       `json:"disableMapping,omitempty"`
	Platform             string                     `json:"platform,omitempty"`
	VideoCodec           byte                       `json:"videoCodec,omitempty"`
	EncodingMode         string                     `json:"encodingMode,omitempty"`
	RawKey               *rawkey.Event              `json:"rawKey,omitempty"`
	Profile              string                     `json:"profile,omitempty"`
	ViewWidth            int                        `json:"viewWidth,omitempty"`
	ViewHeight           int                        `json:"viewHeight,omitempty"`
	Clipboard            []byte                     `json:"clipboard,omitempty"`
	DisplayRequest       uint64                     `json:"displayRequest,omitempty"`
	Display              *int                       `json:"display,omitempty"`
	DisplayCount         int                        `json:"displayCount,omitempty"`
	HardwareDecodeCodecs []byte                     `json:"hardwareDecodeCodecs,omitempty"`
	Codecs               []byte                     `json:"codecs,omitempty"`
	Type                 string                     `json:"type"`
	X                    float64                    `json:"x,omitempty"`
	Y                    float64                    `json:"y,omitempty"`
	Button               int                        `json:"button,omitempty"`
	Down                 bool                       `json:"down,omitempty"`
	Key                  string                     `json:"key,omitempty"`
	Text                 string                     `json:"text,omitempty"`
	Delta                float64                    `json:"delta,omitempty"`
}

type Peer struct {
	public           *publicAddress // 以下三項只有檢視端使用；建立後不變。
	paths            *pathFollower
	heard            *peerHeard
	pathMoves        atomic.Uint32 // 改道的次數。
	livenessOnce     sync.Once
	negotiation      negotiation
	sentBytes        atomic.Uint64
	receivedBytes    atomic.Uint64
	transportMode    peertransport.Mode
	commandsOnce     sync.Once
	commands         commandState
	pc               *webrtc.PeerConnection
	screen           *webrtc.DataChannel
	control          *webrtc.DataChannel
	clipboard        *webrtc.DataChannel
	clipboardInbox   chan []byte
	clipboardDone    chan struct{}
	clipboardOnce    sync.Once
	audio            *webrtc.DataChannel
	audioHandler     atomic.Pointer[func([]byte)]
	mu               sync.RWMutex
	closed           bool
	disconnectReason string
	done             chan struct{}
	doneOnce         sync.Once
	closeOnce        sync.Once
	closeErr         error // 由 closeOnce 保護
	setupOnce        sync.Once
	controlSender    orderedControlSender
	pathDelay        networkDelay
	tail             tailProbe
	stall            stallProbe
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
func NewHostWithTransport(ctx context.Context, signal *signaling.Client, mode peertransport.Mode, onControl func(Control)) (*Peer, error) {
	pc, link, err := newTransportPC(ctx, signal, mode, true, "", nil)
	if err != nil {
		return nil, err
	}
	p := &Peer{pc: pc, done: make(chan struct{}), clipboardInbox: make(chan []byte, 128), clipboardDone: make(chan struct{})}
	p.bindTransport(link, mode)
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
		case ControlChannel:
			p.mu.Lock()
			p.control = dc
			p.mu.Unlock()
			dc.OnOpen(func() { p.flushControl(); p.announceCommands() })
			p.onMessage(dc, func(m webrtc.DataChannelMessage) {
				var c Control
				if decodeControl(m.Data, &c) == nil && !p.handleCommand(c) && onControl != nil {
					onControl(c)
				}
			})
		}
	})
	// Host creates channels so their semantics are explicit on both peers.
	if p.screen, err = pc.CreateDataChannel(ScreenChannel, &webrtc.DataChannelInit{Ordered: boolPtr(false), MaxRetransmits: uint16Ptr(0)}); err != nil {
		_ = pc.Close()
		return nil, err
	}
	if p.control, err = pc.CreateDataChannel(ControlChannel, &webrtc.DataChannelInit{Ordered: boolPtr(true)}); err != nil {
		_ = pc.Close()
		return nil, err
	}
	dc, err := pc.CreateDataChannel(ClipboardChannel, &webrtc.DataChannelInit{Ordered: boolPtr(true)})
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	p.bindClipboard(dc)
	audio, err := pc.CreateDataChannel(AudioChannel, &webrtc.DataChannelInit{Ordered: boolPtr(true), MaxRetransmits: uint16Ptr(0)})
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	p.bindAudio(audio)
	// This channel is created locally by the host, so OnDataChannel is not
	// invoked for it. Bind the receive callback explicitly.
	p.onMessage(p.control, func(m webrtc.DataChannelMessage) {
		var c Control
		if decodeControl(m.Data, &c) == nil && !p.handleCommand(c) && onControl != nil {
			onControl(c)
		}
	})
	p.control.OnOpen(func() { p.flushControl(); p.announceCommands() })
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
	if link != nil {
		sealed, sealErr := signal.SealTransport(description.SDP, link.Offer())
		if sealErr != nil {
			_ = pc.Close()
			return nil, sealErr
		}
		description.Transport = &transportOffer{Version: 1, Mode: mode, Secret: sealed}
	}
	e, err := signal.OfferAndReceive(ctx, description)
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	if selected, ok := requestedTransport(e, description); ok {
		// 先關閉尚未連上的原生 Peer，保持單一通道；最多升級一次。
		_ = p.Close()
		negotiation, cancel := context.WithTimeout(ctx, 75*time.Second)
		defer cancel()
		return NewHostWithTransport(negotiation, signal, selected, onControl)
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
	if err := rejectRelay(answer.SDP); err != nil {
		_ = pc.Close()
		return nil, err
	}
	if err := remoteDescription(pc, answer.SessionDescription); err != nil {
		_ = pc.Close()
		return nil, err
	}
	return p, nil
}

func NewViewer(ctx context.Context, signal *signaling.Client, onFrame func(Frame), onControl ...func(Control)) (*Peer, error) {
	return NewViewerWithTransport(ctx, signal, peertransport.Native, onFrame, onControl...)
}
func NewViewerWithTransport(ctx context.Context, signal *signaling.Client, mode peertransport.Mode, onFrame func(Frame), onControl ...func(Control)) (*Peer, error) {
	return NewDesktopViewer(ctx, signal, mode, nil, onFrame, onControl...)
}

// NewDesktopViewer 另外公告可接收的影片格式：先附在 answer，控制通道開啟時再送一次給舊版被控端。
// video 為 nil 時不公告。
func NewDesktopViewer(ctx context.Context, signal *signaling.Client, mode peertransport.Mode, video *VideoCapabilities, onFrame func(Frame), onControl ...func(Control)) (*Peer, error) {
	description, selected, err := receiveTransportDescription(ctx, signal, mode)
	if err != nil {
		return nil, err
	}
	mode = selected
	transportAddress := ""
	if description.Transport != nil {
		transportAddress, err = signal.OpenTransport(description.SDP, description.Transport.Secret)
		if err != nil {
			return nil, err
		}
	}
	p := &Peer{done: make(chan struct{}), clipboardInbox: make(chan []byte, 128), clipboardDone: make(chan struct{}), public: &publicAddress{}, heard: &peerHeard{}}
	if mode == peertransport.Native {
		p.followPaths()
	}
	// connect 依 offer 建立連線並回覆。第一次以外，準備好回覆後才取代原本的連線。
	connect := func(offer transportDescription, first bool) error {
		pc, link, err := newTransportPC(ctx, signal, mode, false, transportAddress, p)
		if err != nil {
			return err
		}
		if first {
			p.pc = pc
			p.bindTransport(link, mode)
		}
		p.watchPath(pc)
		p.bindConnectionStates(pc)
		p.bindViewerChannels(pc, video, onFrame, onControl)
		if err := prepareAnswer(ctx, pc, offer.SessionDescription); err != nil {
			_ = pc.Close()
			return err
		}
		if !first && !p.replace(pc) {
			return pc.Close()
		}
		answer := transportDescription{SessionDescription: *pc.LocalDescription(), Video: video, OfferHash: offerHash(offer.SDP), PathFailover: p.paths != nil}
		if mode != peertransport.Native {
			answer.Transport = &transportOffer{Version: 1, Mode: mode}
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
		renegotiate = func(offer transportDescription) error { return connect(offer, false) }
	}
	p.followOffers(ctx, signal, description.SDP, renegotiate)
	return p, nil
}

func (p *Peer) bindViewerChannels(pc *webrtc.PeerConnection, video *VideoCapabilities, onFrame func(Frame), onControl []func(Control)) {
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
				if f, ok := assembler.add(m.Data); ok && onFrame != nil {
					onFrame(f)
				}
			})
		case ControlChannel:
			p.mu.Lock()
			p.control = dc
			p.mu.Unlock()
			dc.OnOpen(func() {
				if video != nil {
					_ = p.SendControl(video.Control())
				}
				p.flushControl()
				p.announceCommands()
				p.startLiveness()
			})
			p.onMessage(dc, func(m webrtc.DataChannelMessage) {
				p.heard.note(time.Now())
				var c Control
				if decodeControl(m.Data, &c) == nil && !p.handleCommand(c) {
					for _, handler := range onControl {
						if handler != nil {
							handler(c)
						}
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

// SendFrameChecked 對 JPEG 也回報丟幀，供管線重建差異基底。
func (p *Peer) SendFrameChecked(f Frame) error {
	return p.sendFrame(f, nil)
}

func (p *Peer) sendFrame(f Frame, beforeSend func(int) error) error {
	p.mu.RLock()
	dc, closed := p.screen, p.closed
	p.mu.RUnlock()
	if closed || dc == nil {
		return errors.New("screen channel 尚未連線")
	}
	if len(f.JPEG) == 0 {
		return errors.New("空白影格")
	}
	if dc.ReadyState() != webrtc.DataChannelStateOpen || dc.BufferedAmount() > maxScreenBuffer {
		return ErrFrameDropped
	}
	total := (len(f.JPEG) + chunkSize - 1) / chunkSize
	for i := 0; i < total; i++ {
		start, end := i*chunkSize, (i+1)*chunkSize
		if end > len(f.JPEG) {
			end = len(f.JPEG)
		}
		if beforeSend != nil {
			if err := beforeSend(frameHeaderSize + end - start); err != nil {
				return err
			}
		}
		if dc.ReadyState() != webrtc.DataChannelStateOpen || dc.BufferedAmount() > maxScreenBuffer {
			return ErrFrameDropped
		}
		msg := make([]byte, frameHeaderSize+end-start)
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
		copy(msg[frameHeaderSize:], f.JPEG[start:end])
		if err := p.sendData(dc, msg); err != nil {
			return err
		}
	}
	return nil
}

func (p *Peer) SendControl(c Control) error {
	p.mu.RLock()
	dc := p.control
	closed := p.closed
	p.mu.RUnlock()
	if closed || dc == nil {
		return errors.New("control channel 尚未連線")
	}
	b, err := encodeControl(c)
	if err != nil {
		return err
	}
	return p.controlSender.send(func() bool {
		return dc.ReadyState() == webrtc.DataChannelStateOpen
	}, func(b []byte) error { return p.sendData(dc, b) }, b)
}

// 尚未被對端確認的控制資料超過此量，代表網路已跟不上輸入。
const controlHighWater = 1024

// ControlCongested 回報控制通道是否正在累積資料，供輸入端暫緩可被取代的滑鼠移動。
func (p *Peer) ControlCongested() bool {
	p.mu.RLock()
	dc := p.control
	p.mu.RUnlock()
	return dc != nil && dc.BufferedAmount() >= controlHighWater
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

// Done 在 P2P 工作階段失敗或結束時關閉，供上層統一處理生命週期。
func (p *Peer) Done() <-chan struct{} { return p.done }
func (p *Peer) markClosed()           { p.markClosedReason("") }

// Close 通知對端並結束連線。同時有多個呼叫者時，每一個都等到通知送出才返回，
// 程序隨後結束也不會丟失通知；遺失時，被控端約 7 秒後才會讓下一條連線進來。
func (p *Peer) Close() error {
	p.markClosed()
	p.closeOnce.Do(func() { p.closeErr = p.rtc().Close() })
	return p.closeErr
}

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

func (p *Peer) sendData(dc *webrtc.DataChannel, data []byte) error {
	if err := dc.Send(data); err != nil {
		return err
	}
	p.sentBytes.Add(uint64(len(data)))
	now := time.Now()
	p.tail.sent(dc.Label() == AudioChannel, now, p.tailProbeDelay(now), p.sendTailProbe)
	p.stall.add(len(data), p.reliableBuffered(), now, p.checkStall) // 手機只接收聲音，送出的都是需要送達的資料。
	return nil
}

// measured 以量測到的往返時間更新基準，0 表示沒有。
func (p *Peer) measured(roundTrip time.Duration) { p.pathDelay.raise(roundTrip) }

func (p *Peer) onMessage(dc *webrtc.DataChannel, handler func(webrtc.DataChannelMessage)) {
	dc.OnMessage(func(m webrtc.DataChannelMessage) {
		p.receivedBytes.Add(uint64(len(m.Data)))
		if handler != nil {
			handler(m)
		}
	})
}

// TrafficBytes 回傳此連線各 DataChannel 的累計應用層資料量。
// 不包含網路封包標頭、重傳與尚在佇列中的資料。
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
