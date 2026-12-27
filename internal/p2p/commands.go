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
}
type CommandRequest struct {
	TimeoutMS *int64          `json:"timeoutMs,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Version   int             `json:"version"`
	ID        uint64          `json:"id"`
	Method    string          `json:"method"`
	Expires   int64           `json:"expires"`
}
type CommandResponse struct {
	Version int             `json:"version"`
	ID      uint64          `json:"id"`
	Code    string          `json:"code,omitempty"`
	Error   string          `json:"error,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
}
type CommandHandler func(context.Context) (any, error)
type commandState struct {
	mu             sync.Mutex
	handlers       map[string]func(context.Context, json.RawMessage) (any, error)
	remote         CommandCapabilities
	pending        map[uint64]chan CommandResponse
	received       map[uint64]*CommandResponse
	sequence, high uint64
	active         int
	windows        map[string]int // 本機公告的額度。
	running        map[string]int // 使用自有額度且正在處理的數量。
	announceMu     sync.Mutex
}

func (p *Peer) commandsInit() {
	p.commandsOnce.Do(func() {
		p.commands.handlers = map[string]func(context.Context, json.RawMessage) (any, error){}
		p.commands.pending = map[uint64]chan CommandResponse{}
		p.commands.received = map[uint64]*CommandResponse{}
		p.commands.windows = map[string]int{}
		p.commands.running = map[string]int{}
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
	return CommandCapabilities{Version: CommandVersion, Methods: methods, RelativeTimeout: true, ClipboardWindow: clipboardReceiveWindow, Windows: maps.Clone(p.commands.windows), PathFailover: p.paths != nil}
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
	p.commands.mu.Unlock()
	p.announceCommands()
	return nil
}

// RegisterCommandWindow 註冊可同時處理多個請求的指令。處理函式須自行確保並行安全，
// 執行順序不保證與請求順序相同。
func (p *Peer) RegisterCommandWindow(name string, window int, handler func(context.Context, json.RawMessage) (any, error)) error {
	if window < 1 || window > maxCommandWindow {
		return errors.New("無效的 P2P 指令額度")
	}
	p.commandsInit()
	p.commands.mu.Lock()
	p.commands.windows[name] = window
	p.commands.mu.Unlock()
	return p.RegisterCommandParams(name, handler)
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
	if len(params) > maxCommandParams || (len(params) > 0 && !json.Valid(params)) {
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
	if err := p.SendControl(Control{Type: "command-request", CommandRequest: &request}); err != nil {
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
			p.commands.remote = CommandCapabilities{Version: v.Version, Methods: append([]string(nil), v.Methods...), RelativeTimeout: v.RelativeTimeout, ClipboardWindow: v.ClipboardWindow, Windows: maps.Clone(v.Windows), PathFailover: v.PathFailover}
			p.commands.mu.Unlock()
			if v.PathFailover && p.paths != nil {
				p.paths.allowSwitch()
			}
			p.setClipboardWindow(v.ClipboardWindow)
		}
		return true
	case "command-response":
		r := c.CommandResponse
		if r == nil || r.Version != CommandVersion || len(r.Result) > 16384 || len(r.Error) > 1024 {
			return true
		}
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
		if p.commands.high > 128 && r.ID <= p.commands.high-128 {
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
		for id, prior := range p.commands.received {
			if prior != nil && p.commands.high > 128 && id <= p.commands.high-128 {
				delete(p.commands.received, id)
			}
		}
		p.commands.received[r.ID] = nil
		if window > 0 {
			p.commands.running[r.Method]++
		} else {
			p.commands.active++
		}
		handler := p.commands.handlers[r.Method]
		p.commands.mu.Unlock()
		request := *r
		go func() {
			ctx, cancel := context.WithDeadline(context.Background(), deadline)
			defer cancel()
			go func() {
				select {
				case <-p.Done():
					cancel()
				case <-ctx.Done():
				}
			}()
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
					result, err = answerProbe(request.Params)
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
						result, err = handler(ctx, request.Params)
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
				response.Result, err = json.Marshal(result)
				if err != nil || len(response.Result) > 16384 {
					response.Code = "invalid_result"
					response.Error = "回覆無效或過大"
					response.Result = nil
				}
			}
			if len(response.Error) > 1024 {
				response.Error = response.Error[:1024]
			}
			p.commands.mu.Lock()
			p.commands.received[request.ID] = &response
			if window > 0 {
				p.commands.running[request.Method]--
			} else {
				p.commands.active--
			}
			p.commands.mu.Unlock()
			_ = p.SendControl(Control{Type: "command-response", CommandResponse: &response})
			if request.Method == "session.disconnect" && response.Code == "" {
				time.AfterFunc(200*time.Millisecond, func() { _ = p.Close() })
			}
		}()
		return true
	}
	return false
}
