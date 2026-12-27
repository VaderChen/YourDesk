package clientui

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"yourdesk/internal/agentremote"
	"yourdesk/internal/settingsfile"
)

// MCP 僅公開具名操作，不轉送任意 API，也不回傳 APP 密碼或完整程序參數。
func (s *server) mcpAPI(ctx context.Context, method, path string, input any) (map[string]any, error) {
	data, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(data)).WithContext(ctx)
	req.Header.Set("X-YourDesk-Token", s.token)
	req.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	s.api(out, req)
	var result map[string]any
	if err = json.Unmarshal(out.Body.Bytes(), &result); err != nil {
		return nil, fmt.Errorf("無法讀取操作結果")
	}
	if out.Code >= 400 {
		return nil, fmt.Errorf("%v", result["error"])
	}
	return result, nil
}

type mcpConnect struct {
	VideoMode   string `json:"videoMode,omitempty" jsonschema:"桌面連線：streaming（預設）或 paused（連線建立後立即暫停畫面；舊 Host 退回全螢幕串流並提示），暫停時可使用 snapshot 及 set_video_mode"`
	Terminal    bool   `json:"terminal,omitempty" jsonschema:"true 使用互動命令列，可連線無桌面系統；不可與 diagnostics 同時啟用"`
	ID          string `json:"id,omitempty" jsonschema:"已儲存站台 ID；與 room 擇一"`
	Room        string `json:"room,omitempty" jsonschema:"遠端裝置 ID；與 id 擇一"`
	Secret      string `json:"secret,omitempty" jsonschema:"遠端連線密碼，可省略以使用已記住的密碼"`
	Diagnostics bool   `json:"diagnostics,omitempty" jsonschema:"只做背景分析，不開啟遠端顯示；限已儲存站台"`
}
type mcpSession struct {
	Session string `json:"session" jsonschema:"get_status 回傳的 session，例如 viewer:站台ID 或 quick"`
}
type mcpDiagnostic struct {
	ID    string `json:"id"`
	Start bool   `json:"start,omitempty"`
}
type mcpAction struct {
	expectedProcess *process
	patient         bool            // 等到連線本身判定中斷，供檔案與命令列視窗使用。
	Params          json.RawMessage `json:"-"`
	Session         string          `json:"session"`
	Action          string          `json:"action" jsonschema:"show、hide（不等待影格）；screenshot、move、button、key、scroll、text、display"`
	X               float64         `json:"x,omitempty" jsonschema:"畫面相對座標 0～1"`
	Y               float64         `json:"y,omitempty" jsonschema:"畫面相對座標 0～1"`
	Button          int             `json:"button,omitempty" jsonschema:"0 左鍵、1 右鍵、2 中鍵"`
	Down            bool            `json:"down,omitempty" jsonschema:"button 或 key：true 按下，false 放開；按下後必須放開"`
	Key             string          `json:"key,omitempty" jsonschema:"按鍵名稱，例如 a、enter、control、shift"`
	Text            string          `json:"text,omitempty" jsonschema:"UTF-8 文字，最多 16 KB；會取代本機及遠端剪貼簿"`
	Delta           float64         `json:"delta,omitempty"`
	Display         int             `json:"display,omitempty" jsonschema:"螢幕索引，從 0 開始"`
}

func (s *server) mcpServer() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "YourDesk", Version: currentVersion()}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "get_status", Description: "取得本機版本、Host 與遠端顯示子程序、連線階段及佔用提示；不包含密碼。"}, func(ctx context.Context, r *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		info := map[string]string{}
		for _, k := range []string{"hostname", "room", "platform", "architecture", "version"} {
			info[k] = s.info[k]
		}
		children := []map[string]any{}
		for key, p := range s.children {
			pid := 0
			if p.cmd.Process != nil {
				pid = p.cmd.Process.Pid
			}
			children = append(children, map[string]any{"session": key, "pid": pid, "parentPID": os.Getpid(), "role": p.kind, "room": p.room, "stage": p.stage, "error": p.failureMessage, "diagnostic": p.diagnosticConnection, "terminal": p.terminalConnection, "instance": p.terminalInstance, "mcpOwned": p.mcpOwned})
		}
		return nil, map[string]any{"info": info, "pid": os.Getpid(), "processes": children, "notice": s.notice, "hostConflict": s.hostConflict}, nil
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "list_sites", Description: "列出已儲存站台，不包含密碼。"}, func(ctx context.Context, r *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		sites := append([]Site{}, s.library.Sites...)
		return nil, map[string]any{"sites": sites}, nil
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "connect", Description: "使用正常密碼驗證建立遠端連線。兩種模式都支援時，執行指令、查詢系統與透過 Shell 處理資料優先使用命令列；操作 GUI、截圖或確認畫面使用桌面。既有檔案搜尋／讀取與 run_remote_shell 工具目前需要桌面連線；命令列請使用 remote_terminal。同一站台切換模式須先斷線。terminal=true 使用命令列，預設使用桌面。回傳僅代表開始連線，請用 get_status 確認 connected 並取得 instance。"}, func(ctx context.Context, r *mcp.CallToolRequest, in mcpConnect) (*mcp.CallToolResult, any, error) {
		if in.VideoMode != "" && in.VideoMode != "paused" && in.VideoMode != "streaming" {
			return nil, nil, fmt.Errorf("videoMode 須為 paused 或 streaming")
		}
		if in.VideoMode != "" && (in.Terminal || in.Diagnostics) {
			return nil, nil, fmt.Errorf("videoMode 僅適用桌面連線")
		}
		if (in.ID == "") == (in.Room == "") {
			return nil, nil, fmt.Errorf("id 與 room 必須擇一")
		}
		path := "/api/viewer/start"
		if in.Room != "" {
			if in.Diagnostics {
				return nil, nil, fmt.Errorf("背景分析須使用已儲存站台")
			}
			path = "/api/quick/start"
		}
		out, err := s.mcpAPI(context.WithValue(ctx, mcpConnectContextKey{}, true), "POST", path, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "disconnect", Description: "中斷指定遠端顯示連線；不能停止本機或其他 Host。"}, func(ctx context.Context, r *mcp.CallToolRequest, in mcpSession) (*mcp.CallToolResult, any, error) {
		if in.Session != "quick" && !strings.HasPrefix(in.Session, "viewer:") {
			return nil, nil, fmt.Errorf("僅能中斷遠端顯示")
		}
		out, err := s.mcpAPI(ctx, "POST", "/api/stop", map[string]string{"key": in.Session})
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "get_preferences", Description: "讀取 APP 設定。"}, func(ctx context.Context, r *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return nil, s.preferences, nil
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "set_preferences", Description: "套用指定設定欄位，未提供的保留。修改 codec 或 directListen 會重新啟動本機 Host 並影響連線。"}, func(ctx context.Context, r *mcp.CallToolRequest, in map[string]any) (*mcp.CallToolResult, any, error) {
		schemaData, _ := json.Marshal(Preferences{})
		var allowed map[string]any
		_ = json.Unmarshal(schemaData, &allowed)
		for k := range in {
			if _, ok := allowed[k]; !ok {
				return nil, nil, fmt.Errorf("未知設定：%s", k)
			}
		}
		out, err := s.mcpAPI(ctx, "PUT", "/api/preferences", in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "connection_diagnostics", Description: "取得已連線站台的串流取樣；start=true 重設取樣起點，稍後再讀取。"}, func(ctx context.Context, r *mcp.CallToolRequest, in mcpDiagnostic) (*mcp.CallToolResult, any, error) {
		method := "GET"
		if in.Start {
			method = "POST"
		}
		out, err := s.mcpAPI(ctx, method, "/api/diagnostics?id="+url.QueryEscape(in.ID), nil)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "remote_action", Description: "操作已連線的遠端：screenshot 回傳 PNG；move/button 使用 0～1 相對座標；key/button 必須成對按下與放開；text 經剪貼簿貼上並取代兩端剪貼簿。display 切換後需重新取畫面。F12 停用控制時不接受輸入。"}, func(ctx context.Context, r *mcp.CallToolRequest, in mcpAction) (*mcp.CallToolResult, any, error) {
		switch in.Action {
		case "show", "hide", "screenshot", "move", "button", "key", "scroll", "text", "display":
		default:
			return nil, nil, fmt.Errorf("不支援的桌面操作；命令列請使用 remote_terminal")
		}
		result, err := s.callRemoteAgent(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		if len(result.Image) > 0 {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{Data: result.Image, MIMEType: "image/png"}, &mcp.TextContent{Text: fmt.Sprintf("%dx%d；螢幕 %d / %d；滑鼠使用 0～1 相對座標", result.Width, result.Height, result.Display, result.DisplayCount)}}}, nil, nil
		}
		return nil, result, nil
	})
	s.registerVideoTools(srv)
	s.registerRemoteDataTools(srv)
	s.registerTerminalTools(srv)
	return srv
}

const (
	agentPendingLimit = 8
	agentCallLimit    = 35 * time.Second // 單次 MCP 操作最久的時間；回應的期限須更長，才能說明逾時。

	// 網路中斷約 30 秒後才判定斷線，之前恢復即可繼續。檔案與命令列視窗的操作都等到那時，
	// 由連線本身決定是否中斷；本機各層的期限必須更長。
	stallTimeout  = 35 * time.Second
	stallResponse = stallTimeout + 5*time.Second
	// 對端執行單一操作最多 5 秒；再久沒有回覆就提示網路可能中斷。
	stallNotice = 7 * time.Second
)

// stalled 由持有 server.mu 的呼叫端使用。
func (p *process) stalled(now time.Time) bool {
	for _, since := range p.patientSince {
		if now.Sub(since) >= stallNotice {
			return true
		}
	}
	return false
}

var errRemoteEnded = errors.New("遠端連線已結束")

// awaitStall 放寬單一本機要求的期限；讀取期限也會取消處理中的要求，須一併放寬。
func awaitStall(w http.ResponseWriter) {
	control, deadline := http.NewResponseController(w), time.Now().Add(stallResponse)
	_ = control.SetReadDeadline(deadline)
	_ = control.SetWriteDeadline(deadline)
}

func (s *server) callRemoteAgent(ctx context.Context, in mcpAction) (agentremote.Response, error) {
	timeout := 10 * time.Second
	if in.Action == "video.snapshot" || in.Action == "screenshot" {
		timeout = agentCallLimit
	} else if in.patient {
		timeout = stallTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		return agentremote.Response{}, err
	}
	id := hex.EncodeToString(idBytes)
	req := agentremote.Request{ID: id, Params: in.Params, Action: in.Action, X: in.X, Y: in.Y, Button: in.Button, Down: in.Down, Key: in.Key, Text: in.Text, Delta: in.Delta, Display: in.Display, Expires: time.Now().Add(timeout - 2*time.Second).UnixMilli()}
	data, err := json.Marshal(map[string]any{"agent": req})
	if err != nil {
		return agentremote.Response{}, err
	}
	if len(data) > 60000 {
		return agentremote.Response{}, fmt.Errorf("操作內容過長")
	}
	ch := make(chan agentremote.Response, 1)
	s.mu.Lock()
	p := s.children[in.Session]
	if in.expectedProcess != nil && p != in.expectedProcess {
		s.mu.Unlock()
		return agentremote.Response{}, fmt.Errorf("終端機尚未連線")
	}
	visibilityOnly := in.Action == "show" || in.Action == "hide"
	if p == nil || (p.kind != "viewer" && p.kind != "quick") || p.diagnosticConnection || p.stdin == nil || (!visibilityOnly && p.stage != "connected") || (visibilityOnly && (p.terminalConnection || p.fileConnection)) {
		s.mu.Unlock()
		return agentremote.Response{}, fmt.Errorf("遠端顯示尚未連線或不支援操作")
	}
	if p.agentPending == nil {
		p.agentPending = make(map[string]chan agentremote.Response)
	}
	var slot chan struct{}
	if p.fileConnection {
		if p.fileSlots == nil {
			p.fileSlots = newFileSlots()
		}
		slot = p.fileSlots.of(in.Action)
	} else if len(p.agentPending) >= agentPendingLimit {
		s.mu.Unlock()
		return agentremote.Response{Code: agentremote.CodeRequestInterrupted}, fmt.Errorf("操作佇列已滿")
	}
	if !p.mcpOwned && !p.terminalConnection && !p.fileConnection && in.Action != "network.test" {
		p.mcpOwned = true
		// 接管使用者已開啟的視窗，不因背景 MCP 偏好而自動隱藏。
		p.mcpVisible = true
		s.trayChange()
	}
	p.agentPending[id] = ch
	if in.patient {
		if p.patientSince == nil {
			p.patientSince = make(map[string]time.Time)
		}
		p.patientSince[id] = time.Now()
	}
	input, ok := p.stdin.(*processInput)
	if !ok {
		input = newProcessInput(p.stdin)
		p.stdin = input
	}
	s.mu.Unlock()
	finish := func() { s.mu.Lock(); delete(p.agentPending, id); delete(p.patientSince, id); s.mu.Unlock() }
	if slot != nil {
		if err := acquireSlot(ctx, slot, p.done); err != nil {
			finish()
			return agentremote.Response{Code: agentremote.CodeRequestInterrupted}, fmt.Errorf("無法傳送操作：%w", err)
		}
	}
	release := func() {
		finish()
		if slot != nil {
			<-slot
		}
	}
	sent, err := input.enqueue(ctx, append(data, '\n'))
	settled := slot == nil || err != nil // 子程序不再持有這項操作，或不需要計算名額。
	defer func() {
		if settled {
			release()
			return
		}
		s.mu.Lock()
		delete(p.patientSince, id)
		s.mu.Unlock()
		deadline, _ := ctx.Deadline()
		go func() {
			awaitAbandoned(deadline, sent, ch, p.done, input.done)
			release()
		}()
	}()
	if err == nil {
		select {
		case err = <-sent:
			sent, settled = nil, settled || err != nil
		case <-ctx.Done():
			err = ctx.Err()
		case <-input.done:
			err = io.ErrClosedPipe
		}
	}
	if err != nil {
		return agentremote.Response{Code: agentremote.CodeRequestInterrupted}, fmt.Errorf("無法傳送操作：%w；請確認遠端狀態，勿直接重送", err)
	}
	select {
	case out := <-ch:
		settled = true
		if out.Error != "" {
			return out, fmt.Errorf("%s", out.Error)
		}
		return out, nil
	case <-p.done:
		return agentremote.Response{Code: agentremote.CodeRequestInterrupted}, errRemoteEnded
	case <-input.done:
		return agentremote.Response{Code: agentremote.CodeRequestInterrupted}, fmt.Errorf("子程序控制管線已關閉；請確認遠端狀態，勿直接重送")
	case <-ctx.Done():
		return agentremote.Response{Code: agentremote.CodeRequestInterrupted}, fmt.Errorf("操作逾時或取消；請重新取得畫面確認結果，勿直接重送")
	}
}
func (s *server) startMCP(ctx context.Context) (func(), error) {
	if os.Getenv("YOURDESK_MCP_DISABLE") == "1" {
		return nil, fmt.Errorf("MCP 已由環境變數停用")
	}
	token := os.Getenv("YOURDESK_MCP_TOKEN")
	tokenPath := filepath.Join(filepath.Dir(s.configPath), "mcp-token")
	if token == "" {
		data, err := os.ReadFile(tokenPath)
		// 空檔是先前建立時中斷留下的，沒有可保留的內容。
		if os.IsNotExist(err) || err == nil && len(bytes.TrimSpace(data)) == 0 {
			b := make([]byte, 32)
			if _, err = rand.Read(b); err != nil {
				return nil, err
			}
			data = []byte(hex.EncodeToString(b))
			if err = settingsfile.Write(tokenPath, data); err != nil {
				return nil, err
			}
		} else if err != nil {
			return nil, err
		}
		token = strings.TrimSpace(string(data))
	}
	if len(token) < 32 {
		return nil, fmt.Errorf("MCP Token 至少須有 32 個字元")
	}
	listener, err := net.Listen("tcp4", "0.0.0.0:12345")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	srv := s.mcpServer()
	transport := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	slots := make(chan struct{}, 8)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		allowed, tokenRequired := s.mcpRemoteAccess(r.RemoteAddr)
		if !allowed {
			http.Error(w, "IP not allowed", http.StatusForbidden)
			return
		}
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		host, port, err := net.SplitHostPort(r.Host)
		if err != nil || port != "12345" || (host != "localhost" && net.ParseIP(host) == nil) {
			http.Error(w, "Invalid host", 403)
			return
		}
		if r.Header.Get("Origin") != "" {
			http.Error(w, "Browser origins are not allowed", 403)
			return
		}
		if tokenRequired && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "Unauthorized", 401)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "Busy", 429)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 65536)
		transport.ServeHTTP(w, r)
	})
	httpServer := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: agentCallLimit + 5*time.Second, IdleTimeout: 60 * time.Second}
	go func() { _ = httpServer.Serve(listener) }()
	go func() { <-ctx.Done(); _ = httpServer.Close() }()
	fmt.Println("MCP：http://0.0.0.0:12345/mcp；Token 檔案：", tokenPath)
	return func() { cancel(); _ = httpServer.Close() }, nil
}

// 僅信任 TCP 對端位址，不採用可由呼叫者偽造的轉送標頭。
func (s *server) mcpRemoteAccess(remoteAddr string) (allowed, tokenRequired bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.preferences.MCPWhitelistEnabled {
		return true, true
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return false, true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false, true
	}
	for _, address := range s.preferences.MCPWhitelist {
		if ip.Equal(net.ParseIP(address)) {
			return true, false
		}
	}
	return false, true
}
