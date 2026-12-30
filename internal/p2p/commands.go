package p2p

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"sync"
	"time"
)

const CommandVersion = 1

const (
	maxCommandResult  = 16384
	maxActiveCommands = 4  // 未另行公告額度的指令共用；舊版對端對所有指令都是此值。
	maxCommandWindow  = 16 // 單一指令可公告的同時處理數量上限。
	// 上傳與下載可各自用滿額度，仍須留給存活確認與其他操作。
	maxPendingCommands = 2*maxCommandWindow + 32
)

var ErrCommandUnsupported = errors.New("對端未提供此 P2P 指令")

type CommandCapabilities struct {
	RelativeTimeout bool     `json:"relativeTimeout,omitempty"`
	ClipboardWindow uint32   `json:"clipboardWindow,omitempty"`
	Version         int      `json:"version"`
	Methods         []string `json:"methods"`
	// Windows 是各指令可同時處理的數量，不佔用其他指令的共用額度。
	Windows map[string]int `json:"windows,omitempty"`
	// PathFailover 表示此端會在使用中的路徑中斷時改走另一條。
	PathFailover bool `json:"pathFailover,omitempty"`
	// RawData 表示此端接受附在指令之後的原始位元組，見 command_data.go。
	RawData bool `json:"rawData,omitempty"`
}
type CommandRequest struct {
	TimeoutMS *int64          `json:"timeoutMs,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Version   int             `json:"version"`
	ID        uint64          `json:"id"`
	Method    string          `json:"method"`
	Expires   int64           `json:"expires"`

	data []byte // 附在 JSON 之後的原始位元組。
}
type CommandResponse struct {
	Version int             `json:"version"`
	ID      uint64          `json:"id"`
	Code    string          `json:"code,omitempty"`
	Error   string          `json:"error,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`

	data []byte
}
type CommandHandler func(context.Context) (any, error)

// CommandDataHandler 的 data 是附在參數之後的原始位元組；對端仍以 JSON 傳送時為空。
type CommandDataHandler func(ctx context.Context, params json.RawMessage, data []byte) (any, error)

// 保留最近的回覆，重複的序號不重新執行；更舊的序號一律拒絕。
const keptCommands = 128

type commandState struct {
	mu             sync.Mutex
	handlers       map[string]CommandDataHandler
	remote         CommandCapabilities
	pending        map[uint64]chan CommandResponse
	received       map[uint64]*CommandResponse // 執行中的指令為 nil。
	sequence, high uint64
	forgotten      uint64          // 不大於此值的序號已超出保留範圍。
	lifetime       context.Context // 連線結束時取消，執行中的指令隨之停止。
	end            context.CancelFunc
	active         int
	windows        map[string]int // 本機公告的額度。
	running        map[string]int // 使用自有額度且正在處理的數量。
	announceMu     sync.Mutex
}

func (p *Peer) commandsInit() {
	p.commandsOnce.Do(func() {
		p.commands.handlers = map[string]CommandDataHandler{}
		p.commands.pending = map[uint64]chan CommandResponse{}
		p.commands.received = map[uint64]*CommandResponse{}
		p.commands.windows = map[string]int{}
		p.commands.running = map[string]int{}
		p.commands.lifetime, p.commands.end = context.WithCancel(context.Background())
	})
}
func (p *Peer) localCommands() CommandCapabilities {
	p.commandsInit()
	p.commands.mu.Lock()
	defer p.commands.mu.Unlock()
	methods := []string{"capabilities.get", "ping", "session.status", "session.disconnect", "network.probe"}
	for name := range p.commands.handlers {
		methods = append(methods, name)
	}
	sort.Strings(methods)
	return CommandCapabilities{Version: CommandVersion, Methods: methods, RelativeTimeout: true, ClipboardWindow: clipboardReceiveWindow, Windows: maps.Clone(p.commands.windows), PathFailover: p.paths != nil, RawData: true}
}
func (p *Peer) announceCommands() {
	// 取得清單與送出須為同一步；通道開啟與註冊同時發生時，較舊的清單不可最後送達。
	p.commands.announceMu.Lock()
	defer p.commands.announceMu.Unlock()
	_ = p.SendControl(Control{Type: "command-capabilities", CommandCapabilities: ptrCapabilities(p.localCommands())})
}
func ptrCapabilities(c CommandCapabilities) *CommandCapabilities { return &c }

// RegisterCommand 只註冊此端實際具備的功能；不以名稱推定支援。
func (p *Peer) RegisterCommand(name string, handler CommandHandler) error {
	if handler == nil {
		return errors.New("無效的 P2P 指令")
	}
	return p.RegisterCommandParams(name, func(ctx context.Context, params json.RawMessage) (any, error) {
		if len(params) != 0 && string(params) != "null" && string(params) != "{}" {
			return nil, errors.New("此指令不接受參數")
		}
		return handler(ctx)
	})
}
func (p *Peer) RegisterCommandParams(name string, handler func(context.Context, json.RawMessage) (any, error)) error {
	return p.registerCommand(name, 0, jsonOnly(handler))
}

// jsonOnly 供只認得 JSON 的處理函式使用；內容與舊格式相同。
func jsonOnly(handler func(context.Context, json.RawMessage) (any, error)) CommandDataHandler {
	if handler == nil {
		return nil
	}
	return func(ctx context.Context, params json.RawMessage, data []byte) (any, error) {
		params, err := joinCommandData(params, data)
		if err != nil {
			return nil, err
		}
		if len(params) > maxCommandParams {
			return nil, errors.New("指令參數過大")
		}
		return handler(ctx, params)
	}
}

// registerCommand 的 window 為 0 時沿用共用額度。
func (p *Peer) registerCommand(name string, window int, handler CommandDataHandler) error {
	if name == "" || len(name) > 64 || handler == nil {
		return errors.New("無效的 P2P 指令")
	}
	switch name {
	case "capabilities.get", "ping", "session.status", "session.disconnect", "network.probe":
		return errors.New("不可覆寫內建指令")
	}
	p.commandsInit()
	p.commands.mu.Lock()
	p.commands.handlers[name] = handler
	if window > 0 {
		p.commands.windows[name] = window
	}
	p.commands.mu.Unlock()
	p.announceCommands()
	return nil
}

// RegisterCommandWindow 註冊可同時處理多個請求的指令。處理函式須自行確保並行安全，
// 執行順序不保證與請求順序相同。
func (p *Peer) RegisterCommandWindow(name string, window int, handler func(context.Context, json.RawMessage) (any, error)) error {
	return p.RegisterCommandData(name, window, jsonOnly(handler))
}

// RegisterCommandData 與 RegisterCommandWindow 相同，但處理函式直接取得附加的原始位元組。
func (p *Peer) RegisterCommandData(name string, window int, handler CommandDataHandler) error {
	if window < 1 || window > maxCommandWindow {
		return errors.New("無效的 P2P 指令額度")
	}
	return p.registerCommand(name, window, handler)
}

// CommandWindow 回傳對端公告的同時處理數量；未公告時為 0，須沿用共用額度。
func (p *Peer) CommandWindow(method string) int {
	p.commandsInit()
	p.commands.mu.Lock()
	defer p.commands.mu.Unlock()
	return max(0, min(maxCommandWindow, p.commands.remote.Windows[method]))
}
func (p *Peer) RemoteCommands() CommandCapabilities {
	p.commandsInit()
	p.commands.mu.Lock()
	defer p.commands.mu.Unlock()
	c := p.commands.remote
	c.Methods = append([]string(nil), c.Methods...)
	c.Windows = maps.Clone(c.Windows)
	return c
}
func (p *Peer) SupportsCommand(method string) bool {
	p.commandsInit()
	p.commands.mu.Lock()
	defer p.commands.mu.Unlock()
	// Every file chunk checks support; inspect the bounded list under its lock
	// without allocating the independent snapshot exposed by RemoteCommands.
	if p.commands.remote.Version != CommandVersion {
		return false
	}
	for _, m := range p.commands.remote.Methods {
		if m == method {
			return true
		}
	}
	return false
}

// CallCommand 的成功表示收到對端回覆；不把排入 DataChannel 佇列視為執行成功。
func (p *Peer) CallCommand(ctx context.Context, method string) (CommandResponse, error) {
	return p.CallCommandParams(ctx, method, nil)
}
func (p *Peer) CallCommandParams(ctx context.Context, method string, params json.RawMessage) (CommandResponse, error) {
	return p.callCommand(ctx, method, params, false)
}

// CallCommandPatient 等到 ctx 期限為止，可撐過短暫的網路中斷。請求與回覆都走可靠通道，
// 網路恢復後各送達一次，不需重送；對端的執行期限由收到時起算，不受影響。
// 舊版對端以絕對時間判斷期限，仍只等待 commandTimeout。
func (p *Peer) CallCommandPatient(ctx context.Context, method string, params json.RawMessage) (CommandResponse, error) {
	return p.callCommand(ctx, method, params, true)
}

func (p *Peer) callCommand(parent context.Context, method string, params json.RawMessage, patient bool) (CommandResponse, error) {
	var data []byte
	if p.AcceptsRawData() {
		params, data = SplitCommandData(params) // 內容由 base64 解碼驗證，不再逐字檢查 JSON。
	}
	if len(params) > maxCommandParams || len(params) > 0 && !json.Valid(params) {
		return CommandResponse{}, errors.New("指令參數無效或過大")
	}
	if !p.SupportsCommand(method) {
		return CommandResponse{}, ErrCommandUnsupported
	}
	ctx, cancel := context.WithTimeout(parent, commandTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return CommandResponse{}, interruptedCommand(err)
	}
	p.commandsInit()
	p.commands.mu.Lock()
	if len(p.commands.pending) >= maxPendingCommands {
		p.commands.mu.Unlock()
		return CommandResponse{}, interruptedCommand(errors.New("P2P 指令等待佇列已滿"))
	}
	p.commands.sequence++
	id := p.commands.sequence
	ch := make(chan CommandResponse, 1)
	p.commands.pending[id] = ch
	relativeTimeout := p.commands.remote.RelativeTimeout
	p.commands.mu.Unlock()
	defer func() { p.commands.mu.Lock(); delete(p.commands.pending, id); p.commands.mu.Unlock() }()
	deadline, _ := ctx.Deadline()
	request := CommandRequest{Version: CommandVersion, ID: id, Method: method, Expires: deadline.UnixMilli(), Params: params}
	if err := request.setTimeout(deadline, relativeTimeout); err != nil {
		return CommandResponse{}, interruptedCommand(err)
	}
	if err := p.sendControlData(Control{Type: "command-request", CommandRequest: &request}, data); err != nil {
		return CommandResponse{}, interruptedCommand(err)
	}
	if patient && relativeTimeout {
		ctx = parent
	}
	select {
	case out := <-ch:
		return out, commandResponseError(out)
	case <-ctx.Done():
		return CommandResponse{}, interruptedCommand(fmt.Errorf("P2P 指令結果未確認：%w", ctx.Err()))
	case <-p.Done():
		return CommandResponse{}, interruptedCommand(errors.New("P2P 已斷線，指令結果未確認"))
	}
}
func (p *Peer) handleCommand(c Control) bool {
	p.commandsInit()
	switch c.Type {
	case "clipboard-credit":
		p.acceptClipboardCredit(0, c.ClipboardConsumed)
		p.acceptClipboardCredit(1, c.ClipboardPriorityConsumed)
		return true
	case "command-capabilities":
		if v := c.CommandCapabilities; v != nil && v.Version == CommandVersion && len(v.Methods) <= 64 && len(v.Windows) <= 64 {
			for _, m := range v.Methods {
				if len(m) > 64 {
					return true
				}
			}
			p.commands.mu.Lock()
			p.commands.remote = CommandCapabilities{Version: v.Version, Methods: append([]string(nil), v.Methods...), RelativeTimeout: v.RelativeTimeout, ClipboardWindow: v.ClipboardWindow, Windows: maps.Clone(v.Windows), PathFailover: v.PathFailover, RawData: v.RawData}
			p.commands.mu.Unlock()
			if v.PathFailover && p.paths != nil {
				p.paths.allowSwitch()
			}
			p.setClipboardWindow(v.ClipboardWindow)
		}
		return true
	case "command-response":
		r := c.CommandResponse
		if r == nil || r.Version != CommandVersion || len(r.Result) > maxCommandResult || len(r.Error) > 1024 {
			return true
		}
		var err error
		if r.Result, err = joinCommandData(r.Result, r.data); err != nil {
			return true
		}
		r.data = nil
		p.commands.mu.Lock()
		ch := p.commands.pending[r.ID]
		p.commands.mu.Unlock()
		if ch != nil {
			select {
			case ch <- *r:
			default:
			}
		}
		return true
	case "command-request":
		r := c.CommandRequest
		if r == nil || r.ID == 0 {
			return true
		}
		response := CommandResponse{Version: CommandVersion, ID: r.ID}
		reject := func(code, message string) {
			response.Code = code
			response.Error = message
			_ = p.SendControl(Control{Type: "command-response", CommandResponse: &response})
		}
		if r.Version != CommandVersion {
			reject("unsupported_version", "不支援的指令版本")
			return true
		}
		deadline, code, message := commandDeadline(*r, time.Now())
		if code != "" {
			reject(code, message)
			return true
		}
		p.commands.mu.Lock()
		if prior, ok := p.commands.received[r.ID]; ok {
			p.commands.mu.Unlock()
			if prior != nil {
				_ = p.SendControl(Control{Type: "command-response", CommandResponse: prior})
			} else {
				reject("in_progress", "指令正在處理")
			}
			return true
		}
		if r.ID <= p.commands.forgotten {
			p.commands.mu.Unlock()
			reject("stale_request", "過期的指令序號")
			return true
		}
		window := p.commands.windows[r.Method]
		full := p.commands.active >= maxActiveCommands
		if window > 0 {
			full = p.commands.running[r.Method] >= window
		}
		if full {
			p.commands.mu.Unlock()
			reject("busy", "對端忙碌")
			return true
		}
		if r.ID > p.commands.high {
			p.commands.high = r.ID
		}
		p.commands.forget()
		p.commands.received[r.ID] = nil
		if window > 0 {
			p.commands.running[r.Method]++
		} else {
			p.commands.active++
		}
		handler, rawData := p.commands.handlers[r.Method], p.commands.remote.RawData
		p.commands.mu.Unlock()
		request := *r
		go func() {
			ctx, cancel := context.WithDeadline(p.commands.lifetime, deadline)
			defer cancel()
			var result any
			var err error
			if ctx.Err() != nil {
				response.Code = "expired"
				err = ctx.Err()
			} else {
				switch request.Method {
				case "capabilities.get":
					result = p.localCommands()
				case "network.probe":
					// 檢測內容也可能以原始位元組送達，須先還原。
					var params json.RawMessage
					if params, err = joinCommandData(request.Params, request.data); err == nil {
						result, err = answerProbe(params)
					}
				case "ping":
					result = map[string]int64{"remoteTime": time.Now().UnixMilli()}
				case "session.status":
					sent, received := p.TrafficBytes()
					result = map[string]any{"connected": p.Connected(), "sentBytes": sent, "receivedBytes": received}
				case "session.disconnect":
					result = map[string]bool{"accepted": true}
				default:
					if handler == nil {
						response.Code = "unsupported_method"
						err = ErrCommandUnsupported
					} else {
						result, err = handler(ctx, request.Params, request.data)
					}
				}
			}
			if err != nil {
				var coded *CommandError
				if response.Code == "" && errors.As(err, &coded) {
					response.Code = coded.Code
				}
				if response.Code == "" {
					if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
						response.Code = "expired"
					} else {
						response.Code = "failed"
					}
				}
				response.Error = err.Error()
			} else {
				if split, ok := result.(DataResult); ok && rawData {
					if rest, data := split.SplitData(); len(data) >= minCommandData {
						result, response.data = rest, data
					}
				}
				response.Result, err = json.Marshal(result)
				if err != nil || len(response.Result) > maxCommandResult || len(response.data) > MaxCommandData {
					response.Code = "invalid_result"
					response.Error = "回覆無效或過大"
					response.Result, response.data = nil, nil
				}
			}
			if len(response.Error) > 1024 {
				response.Error = response.Error[:1024]
			}
			p.commands.mu.Lock()
			p.commands.keep(request.ID, &response)
			if window > 0 {
				p.commands.running[request.Method]--
			} else {
				p.commands.active--
			}
			p.commands.mu.Unlock()
			_ = p.sendControlData(Control{Type: "command-response", CommandResponse: &response}, response.data)
			if request.Method == "session.disconnect" && response.Code == "" {
				time.AfterFunc(200*time.Millisecond, func() { _ = p.Close() })
			}
		}()
		return true
	}
	return false
}

// forget 移除超出保留範圍的回覆；執行中的指令在完成時才移除。序號通常逐一遞增，只需檢查新超出範圍的幾個；
// 對端可以跳過任意多個序號，因此改為檢查所有保留的項目，工作量不隨對端的數值增加。
func (s *commandState) forget() {
	if s.high <= keptCommands || s.high-keptCommands <= s.forgotten {
		return
	}
	previous := s.forgotten
	s.forgotten = s.high - keptCommands
	if s.forgotten-previous <= keptCommands {
		for id := previous + 1; id <= s.forgotten; id++ {
			if s.received[id] != nil {
				delete(s.received, id)
			}
		}
		return
	}
	for id, response := range s.received {
		if response != nil && id <= s.forgotten {
			delete(s.received, id)
		}
	}
}

// keep 保留已完成的回覆；執行期間已超出保留範圍的不再保留。
func (s *commandState) keep(id uint64, response *CommandResponse) {
	if id <= s.forgotten {
		delete(s.received, id)
		return
	}
	if len(response.data) > 0 {
		// 檔案內容只讀取，需要時重新要求即可；保留最近的 128 份會多佔數 MB。
		response = &CommandResponse{Version: response.Version, ID: id, Code: "stale_request", Error: "指令結果已不再保留"}
	}
	s.received[id] = response
}
