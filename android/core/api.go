package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"yourdeskandroid/core/internal/p2p"
	"yourdeskandroid/core/internal/peertransport"
	"yourdeskandroid/core/internal/security"
	"yourdeskandroid/core/internal/signaling"
	"yourdeskandroid/core/internal/streamconfig"
	"yourdeskandroid/core/internal/textpack"
)

type FrameInfo struct {
	Sequence      uint64
	Display       int
	Width, Height int
	Codec         int
	Keyframe      bool
	Bytes         int
}
type Viewer struct {
	mu         sync.Mutex
	generation uint64
	peer       *p2p.Peer
	input      *inputSender
	cancel     context.CancelFunc
	onFrame    func(FrameInfo)
	onState    func(string)
	frameMu    sync.Mutex
	// JPEG 模式會把一張桌面拆成多個區塊影格；不能只保留最後一筆，
	// 否則 Android 尚未讀取前面的區塊時，合成基底就會缺塊。
	frames                  []*queuedFrame
	frameHead               int
	frameCount              int
	frameGeneration         uint64
	frameBytes              int
	awaitingKeyframe        bool
	recoveryPending         bool
	streamSendMu            sync.Mutex
	keyboardPlatform        string
	clipOffered, clipActive bool
	pendingClip             *string
	rawKeyboardSupported    bool
	streamCapabilities      *streamconfig.Capabilities
	streamRevision          uint64
	streamRequest           *streamconfig.Request
	streamResult            *streamconfig.Result
	streamError             string
	displaySendMu           sync.Mutex
	displays                displayState
	videoCapabilities       *p2p.VideoCapabilities
	closed                  bool   // Close 之後不可再連線；取消可能早於 Connect。
	refusal                 string // 被控端說明的無法連線原因。
}

func NewViewer() *Viewer {
	return &Viewer{awaitingKeyframe: true, displays: displayState{Current: -1, Requested: -1}}
}
func (v *Viewer) SetFrameHandler(h func(FrameInfo)) { v.mu.Lock(); v.onFrame = h; v.mu.Unlock() }
func (v *Viewer) SetStateHandler(h func(string))    { v.mu.Lock(); v.onState = h; v.mu.Unlock() }
func (v *Viewer) state(s string) {
	v.mu.Lock()
	h := v.onState
	v.mu.Unlock()
	if h != nil {
		h(s)
	}
}

// Connect 等待認證、ICE 與命令列能力完成才回傳。
func (v *Viewer) Connect(url, room, secret string) error {
	// Register the new cancellation before notifying observers or closing the old
	// peer: Close must also cancel a connection still preparing its first dial.
	ctx, cancel, generation := v.beginConnect()
	raw, err := security.DecodeSecret(secret)
	if err != nil {
		cancel()
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	timer := time.AfterFunc(90*time.Second, cancel)
	defer timer.Stop()
	var sig *signaling.Client
	if address, direct := signaling.DirectAddress(room); direct {
		sig, err = signaling.DialDirect(ctx, address, raw)
	} else {
		sig, err = signaling.Dial(ctx, url, room, signaling.RoleViewer, raw)
	}
	if err != nil {
		cancel()
		return err
	}
	v.mu.Lock()
	capabilities := v.videoCapabilities
	v.mu.Unlock()
	p, err := p2p.NewDesktopViewer(ctx, sig, peertransport.Native, capabilities, func(f p2p.Frame) { v.enqueueSessionFrame(f, generation) }, func(c p2p.Control) { v.receiveStreamControl(c, generation) })
	if err != nil {
		sig.Close()
		cancel()
		return err
	}
	ticker := time.NewTicker(10 * time.Millisecond) // 使用者正在等待，且只在連線建立期間執行。
	defer ticker.Stop()
	// 連線完成的判斷只能依賴新版雙端共用的內建能力；桌面模式的 Host
	// 可能沒有註冊 terminal.open，否則 GUI 會在已完成 P2P/ICE 後永遠等待。
	for !p.SupportsCommand("capabilities.get") {
		select {
		case <-ctx.Done():
			p.Close()
			sig.Close()
			return fmt.Errorf("連線逾時或已取消")
		case <-p.Done():
			sig.Close()
			cancel()
			if p.Refused() {
				v.mu.Lock()
				v.refusal = p.DisconnectReason()
				v.mu.Unlock()
			}
			return fmt.Errorf("遠端已斷線")
		case <-ticker.C:
		}
	}
	v.mu.Lock()
	if ctx.Err() != nil || v.generation != generation {
		v.mu.Unlock()
		p.Close()
		sig.Close()
		return context.Canceled
	}
	v.peer = p
	v.input = newInputSender(ctx, p.SendControl, p.ControlCongested)
	v.mu.Unlock()
	go func() {
		select {
		case <-ctx.Done():
			p.Close()
		case <-p.Done():
			cancel()
		}
		sig.Close()
	}()
	return nil
}

// Refusal 在 Connect 失敗後返回被控端說明的原因，可直接顯示；沒有時為空字串。
func (v *Viewer) Refusal() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.refusal
}

func (v *Viewer) beginConnect() (context.Context, context.CancelFunc, uint64) {
	ctx, cancel := context.WithCancel(context.Background())
	v.mu.Lock()
	p, c := v.peer, v.cancel
	v.generation++
	generation := v.generation
	v.peer, v.cancel, v.refusal = nil, cancel, ""
	if v.closed {
		cancel()
	}
	v.input = nil
	v.resetStreamLocked()
	v.clipOffered, v.clipActive, v.pendingClip, v.keyboardPlatform = false, false, nil, ""
	v.resetDisplaysLocked()
	v.frameMu.Lock()
	v.resetFramesLocked(generation)
	v.frameMu.Unlock()
	v.mu.Unlock()
	if c != nil {
		c()
	}
	if p != nil {
		_ = p.Close()
	}
	v.state("closed")
	return ctx, cancel, generation
}

func (v *Viewer) Close() {
	v.mu.Lock()
	p, c := v.peer, v.cancel
	v.generation++
	v.peer = nil
	v.input = nil
	v.cancel = nil
	v.closed = true
	v.resetStreamLocked()
	v.clipOffered, v.clipActive, v.pendingClip, v.keyboardPlatform = false, false, nil, ""
	v.resetDisplaysLocked()
	v.frameMu.Lock()
	v.resetFramesLocked(v.generation)
	v.frameMu.Unlock()
	v.mu.Unlock()
	if c != nil {
		c()
	}
	if p != nil {
		_ = p.Close()
	}
	v.state("closed")
}
func (v *Viewer) Terminal() *TerminalSession { return &TerminalSession{viewer: v} }

const (
	maxQueuedFrames      = 512
	maxQueuedVideoFrames = 2
	// 遺失封包重傳補齊後，影片影格會成批抵達；只要最舊一張等待未超過期限，
	// 就不視為解碼過慢，避免誤丟整條相依鏈。
	maxVideoBurstFrames = 64
	maxVideoQueueDelay  = 250 * time.Millisecond
	maxQueuedFrameBytes = 32 * 1024 * 1024
)

func (v *Viewer) resetFramesLocked(generation uint64) {
	v.frames = nil
	v.frameHead = 0
	v.frameCount = 0
	v.frameBytes = 0
	v.frameGeneration = generation
	v.awaitingKeyframe = true
	v.recoveryPending = false
}

type queuedFrame struct {
	p2p.Frame
	at time.Time
}

// enqueueFrame 保留接收順序。JPEG 差分影格的 x/y 是貼回完整畫面的座標，
// 少掉任何一個區塊都可能留下舊畫面。溢位時丟棄整條相依鏈，直到完整
// keyframe 才恢復；張數與位元組都設上限，不在 DataChannel 回呼等待解碼。
func (v *Viewer) enqueueFrame(f p2p.Frame) {
	v.enqueueSessionFrame(f, 0)
}

func (v *Viewer) enqueueSessionFrame(f p2p.Frame, generation uint64) {
	v.frameMu.Lock()
	if generation != v.frameGeneration {
		v.frameMu.Unlock()
		return
	}
	limit := maxQueuedFrames // JPEG 仍須保留同一桌面的多個相依區塊。
	now := time.Now()
	if f.Codec != 0 {
		limit = maxVideoBurstFrames
		if v.frameCount > 0 && now.Sub(v.frames[v.frameHead].at) > maxVideoQueueDelay {
			limit = maxQueuedVideoFrames
		}
	}
	if len(f.JPEG) == 0 || len(f.JPEG) > maxQueuedFrameBytes || v.frameCount >= limit || v.frameBytes > maxQueuedFrameBytes-len(f.JPEG) {
		v.frames = nil
		v.frameHead = 0
		v.frameCount = 0
		v.frameBytes = 0
		v.awaitingKeyframe = true
		v.recoveryPending = true
	}
	if len(f.JPEG) == 0 || len(f.JPEG) > maxQueuedFrameBytes || (v.awaitingKeyframe && !f.Keyframe) {
		v.recoveryPending = true
		v.frameMu.Unlock()
		return
	}
	if f.Keyframe {
		v.awaitingKeyframe = false
		v.recoveryPending = false
	}
	// Grow only when full. A ring keeps dequeue O(1) without retaining consumed
	// payloads; reconnect and overflow still release the complete queue.
	if v.frameCount == len(v.frames) {
		frames := make([]*queuedFrame, min(maxQueuedFrames, max(1, len(v.frames)*2)))
		n := copy(frames, v.frames[v.frameHead:])
		copy(frames[n:], v.frames[:v.frameHead])
		v.frames = frames
		v.frameHead = 0
	}
	v.frames[(v.frameHead+v.frameCount)%len(v.frames)] = &queuedFrame{f, now}
	v.frameCount++
	v.frameBytes += len(f.JPEG)
	v.frameMu.Unlock()

	v.mu.Lock()
	h := v.onFrame
	current := v.generation == generation
	v.mu.Unlock()
	if current && h != nil {
		h(FrameInfo{Sequence: f.Sequence, Display: f.Display, Width: int(f.Width), Height: int(f.Height), Codec: int(f.Codec), Keyframe: f.Keyframe, Bytes: len(f.JPEG)})
	}
}

// ConsumeFrameRecoveryRequest 由 Android frame pump 輪詢，並在自己的
// command worker 節流要求 video.keyframe；接收回呼只設旗標，不等待網路。
func (v *Viewer) ConsumeFrameRecoveryRequest() bool {
	v.frameMu.Lock()
	defer v.frameMu.Unlock()
	pending := v.recoveryPending
	v.recoveryPending = false
	return pending
}

// ReadFrameJSON 依接收順序取得一筆影格。JPEG 差分影格必須逐筆合成，
// 所以不能覆寫成「最近一筆」；尚未有影格時回傳空字串。
func (v *Viewer) ReadFrameJSON() string {
	f := v.popFrame()
	if f == nil {
		return ""
	}
	b, _ := json.Marshal(struct {
		Sequence uint64 `json:"sequence"`
		Display  int    `json:"display"`
		Width    uint32 `json:"width"`
		Height   uint32 `json:"height"`
		X        uint32 `json:"x"`
		Y        uint32 `json:"y"`
		Codec    byte   `json:"codec"`
		Keyframe bool   `json:"keyframe"`
		Data     []byte `json:"data"`
	}{f.Sequence, f.Display, f.Width, f.Height, f.X, f.Y, f.Codec, f.Keyframe, f.JPEG})
	return string(b)
}

func (v *Viewer) popFrame() *p2p.Frame {
	v.frameMu.Lock()
	if v.frameCount == 0 {
		v.frameMu.Unlock()
		return nil
	}
	f := v.frames[v.frameHead]
	v.frames[v.frameHead] = nil
	v.frameHead = (v.frameHead + 1) % len(v.frames)
	v.frameCount--
	v.frameBytes -= len(f.JPEG)
	// JSON/Base64 costs scale with payload size. Never hold the receive lock
	// while serializing or copying the return string across the JNI boundary.
	v.frameMu.Unlock()
	return &f.Frame
}

// TrafficJSON 回傳目前 P2P DataChannel 的累計有效資料量。
// Android 端以兩次取樣差值計算 TX/RX 每秒速率，與 PC 標題列相同。
func (v *Viewer) TrafficJSON() string {
	v.mu.Lock()
	p := v.peer
	v.mu.Unlock()
	if p == nil {
		return `{"sentBytes":0,"receivedBytes":0}`
	}
	sent, received := p.TrafficBytes()
	b, _ := json.Marshal(struct {
		Sent     uint64 `json:"sentBytes"`
		Received uint64 `json:"receivedBytes"`
	}{sent, received})
	return string(b)
}

// IsConnected 回報已認證且仍存活的工作階段，供手機顯示斷線狀態。
func (v *Viewer) IsConnected() bool {
	v.mu.Lock()
	p := v.peer
	v.mu.Unlock()
	if p == nil {
		return false
	}
	select {
	case <-p.Done():
		return false
	default:
		return true
	}
}

// SupportsCommand 與 CallCommand 供 Android 在硬體解碼器重建後要求 Host
// 立即送出 IDR；舊版 Host 不支援時由呼叫端忽略錯誤並等待週期性 keyframe。
func (v *Viewer) SupportsCommand(method string) bool {
	v.mu.Lock()
	p := v.peer
	v.mu.Unlock()
	return p != nil && p.SupportsCommand(method)
}

func (v *Viewer) CallCommand(method string) error {
	v.mu.Lock()
	p := v.peer
	v.mu.Unlock()
	if p == nil {
		return fmt.Errorf("遠端尚未連線")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := p.CallCommand(ctx, method)
	return err
}

type TerminalSession struct {
	viewer   *Viewer
	mu       sync.Mutex
	open     bool
	seq, ack uint64
}
type TerminalReadResult struct {
	Sequence uint64
	Data     []byte
	Ended    bool
	Error    string
}

func (t *TerminalSession) call(method string, params any) error {
	_, e := t.callResult(method, params)
	return e
}

const (
	// 網路中斷約 30 秒後才判定斷線，之前恢復即可繼續；太早放棄會結束遠端仍在執行的命令列。
	terminalPatience = 33 * time.Second
	// 被控端停住過久時，操作會在執行前逾期；舊版因時鐘不符而立即回覆逾期時，不可一直重試。
	expiredAttempts = 4
)

// callTerminal 重試執行前就逾期的操作。輸入與輸出都有序號，其餘操作可重複執行，重試不會有副作用。
func callTerminal(ctx context.Context, call func() (p2p.CommandResponse, error)) (p2p.CommandResponse, error) {
	for attempt := 1; ; attempt++ {
		out, err := call()
		// build 0945 以前的被控端把逾期說成連線已結束；真的結束時由連線本身得知。
		expired := out.Code == "expired" || out.Code == "failed" && out.Error == "遠端連線已結束"
		if err == nil || !expired || attempt == expiredAttempts || ctx.Err() != nil {
			return out, err
		}
	}
}

func (t *TerminalSession) callResult(method string, params any) (p2p.CommandResponse, error) {
	t.viewer.mu.Lock()
	p := t.viewer.peer
	t.viewer.mu.Unlock()
	if p == nil {
		return p2p.CommandResponse{}, fmt.Errorf("遠端尚未連線")
	}
	ctx, c := context.WithTimeout(context.Background(), terminalPatience)
	defer c()
	raw := mustJSON(params)
	return callTerminal(ctx, func() (p2p.CommandResponse, error) { return p.CallCommandPatient(ctx, method, raw) })
}

// 被控端先公告內建能力，準備好螢幕擷取等功能後才登記命令列；桌面版同樣最多等 8 秒。
const terminalAnnounce = 8 * time.Second

func awaitTerminal(supported func() bool, done <-chan struct{}) error {
	ticker := time.NewTicker(10 * time.Millisecond) // 使用者正在等待，且只在開啟命令列時執行。
	defer ticker.Stop()
	deadline := time.Now().Add(terminalAnnounce)
	for !supported() {
		select {
		case <-done:
			return fmt.Errorf("遠端已斷線")
		case <-ticker.C:
			if time.Now().After(deadline) {
				return fmt.Errorf("對方尚未支援命令列，請更新對方的 YourDesk 後再試。")
			}
		}
	}
	return nil
}

func (t *TerminalSession) Open(c, r int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if c < 20 || c > 500 || r < 5 || r > 300 {
		return fmt.Errorf("終端機大小無效")
	}
	t.viewer.mu.Lock()
	p := t.viewer.peer
	t.viewer.mu.Unlock()
	if p == nil {
		return fmt.Errorf("遠端尚未連線")
	}
	if err := awaitTerminal(func() bool { return p.SupportsCommand("terminal.open") }, p.Done()); err != nil {
		return err
	}
	err := t.call("terminal.open", map[string]any{"columns": c, "rows": r})
	t.open = err == nil
	return err
}
func (t *TerminalSession) Write(data []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.open {
		return fmt.Errorf("終端機尚未開啟")
	}
	out, err := t.callResult("terminal.write", map[string]any{"data": data, "sequence": t.seq + 1})
	// 被控端拒收時沒有寫入，頁面稍後再送同一筆；序號不可先往前，否則之後的輸入都會被視為跳號。
	if err == nil || !strings.Contains(out.Error, "輸入過快") {
		t.seq++
	}
	return err
}
func (t *TerminalSession) Resize(c, r int) error {
	return t.call("terminal.resize", map[string]any{"columns": c, "rows": r})
}

// 使用 gomobile 支援的 int64；保留 Host 的完整 JSON 結果。
func (t *TerminalSession) ReadJSON(ack int64) (string, error) {
	if ack < 0 {
		return "", fmt.Errorf("輸出序號無效")
	}
	// 舊版被控端會忽略後兩個欄位，維持每次 4 KiB。
	r, e := t.callResult("terminal.read", map[string]any{"ack": ack, "limit": 11 << 10, "packed": true})
	if e != nil {
		return "", e
	}
	result, e := textpack.UnpackResult(r.Result)
	return string(result), e
}
func (t *TerminalSession) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.open {
		return nil
	}
	t.open = false
	return t.call("terminal.close", nil)
}
func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

// PrepareVideoCapabilities 在 Connect 前設定可解碼的 wire codec。格式隨連線交握送達被控端，
// 第一張畫面不必等到 Connect 返回後才能決定格式。
func (v *Viewer) PrepareVideoCapabilities(codecs, hardware []byte) {
	capabilities := newVideoCapabilities(codecs, hardware)
	v.mu.Lock()
	v.videoCapabilities = &capabilities
	v.mu.Unlock()
}

func newVideoCapabilities(codecs, hardware []byte) p2p.VideoCapabilities {
	return p2p.VideoCapabilities{Codecs: bytes.Clone(codecs), Hardware: bytes.Clone(hardware), KeyframeInterval: 10}
}

// SendVideoCapabilities 讓 Android Viewer 在通道建立後更新可解碼的 wire codec。
// codec 0 是 JPEG、1 是 H.264、2 是 HEVC；hardware 只列出已通過 MediaCodec
// 建立測試的硬體候選，Host 會依此選擇編碼器。
func (v *Viewer) SendVideoCapabilities(codecs, hardware []byte) error {
	v.mu.Lock()
	p := v.peer
	v.mu.Unlock()
	if p == nil {
		return fmt.Errorf("遠端尚未連線")
	}
	return p.SendControl(newVideoCapabilities(codecs, hardware).Control())
}

// SendControlJSON 傳送既有 control DataChannel JSON 封包。
func (v *Viewer) SendControlJSON(payload string) error {
	if !utf8.ValidString(payload) || len(payload) > 128*1024 {
		return fmt.Errorf("控制封包不是有效 UTF-8 或超過大小上限")
	}
	v.mu.Lock()
	p := v.peer
	input := v.input
	v.mu.Unlock()
	if p == nil {
		return fmt.Errorf("遠端尚未連線")
	}
	var c p2p.Control
	if err := json.Unmarshal([]byte(payload), &c); err != nil {
		return err
	}
	if c.Type == "text" && (len(c.Text) == 0 || len(c.Text) > 16*1024 || !utf8.ValidString(c.Text)) {
		return fmt.Errorf("輸入文字不是有效 UTF-8 或超過 16 KiB")
	}
	if input == nil {
		return fmt.Errorf("操作連線尚未就緒")
	}
	return input.enqueue(c)
}

// SupportsRawKeyboard 依 Host 公告判定，舊 Host 保留文字與傳統按鍵路徑。
func (v *Viewer) SupportsRawKeyboard() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.rawKeyboardSupported
}
