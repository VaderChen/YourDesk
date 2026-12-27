package signaling

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
	"yourdesk/internal/authlog"
	"yourdesk/internal/security"
)

type httpConnection struct {
	heartbeat     heartbeatSettings
	client        *http.Client
	base, token   string
	ack, sequence uint64
	writeMu       sync.Mutex
	readMu        sync.Mutex
	cancel        context.CancelFunc
	lifetime      context.Context
	closeOnce     sync.Once
	closeErr      error
}

func dialHTTPS(ctx context.Context, address, room string, role Role, secret []byte) (*Client, error) {
	base, err := security.SignalHTTPSURL(address)
	if err != nil {
		return nil, err
	}
	client, err := security.TLSHTTPClient(30 * time.Second)
	if err != nil {
		return nil, err
	}
	// 不將工作階段權杖或簽署封包跟隨重新導向傳往其他站台。
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	join, err := NewEnvelope(room, role, KindJoin, joinPayload(ctx, role), secret)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(join)
	if err != nil {
		return nil, err
	}
	h := &httpConnection{client: client, base: base}
	createCtx, finish := context.WithTimeout(ctx, 10*time.Second)
	defer finish()
	response, err := h.request(createCtx, "POST", "/signal/session", b, 0)
	if err != nil {
		client.CloseIdleConnections()
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != 201 {
		client.CloseIdleConnections()
		return nil, fmt.Errorf("HTTPS 建立工作階段失敗：%s", response.Status)
	}
	var session struct {
		Token string `json:"token"`
	}
	if err = json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&session); err != nil || len(session.Token) != 64 {
		client.CloseIdleConnections()
		return nil, fmt.Errorf("HTTPS 工作階段回應無效")
	}
	h.token = session.Token
	h.heartbeat = acceptedHeartbeat(response.Header, "https")
	heartbeat, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	h.lifetime = heartbeat
	go h.runHeartbeat(heartbeat)
	authlog.Event("signaling-connected", map[string]any{"role": role, "transport": "https", "heartbeatProtocol": h.heartbeat.Protocol, "heartbeatIntervalSeconds": int(h.heartbeat.Interval / time.Second)})
	return &Client{conn: h, room: room, role: role, secret: secret, heartbeat: h.heartbeat, clock: measureClock(response.Header)}, nil
}

func (h *httpConnection) request(ctx context.Context, method, path string, b []byte, sequence uint64) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, method, h.base+path, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	if method == "POST" && path == "/signal/session" {
		r.Header.Set(heartbeatProtocolHeader, heartbeatV2)
	}
	if h.token != "" {
		r.Header.Set("Authorization", "Bearer "+h.token)
	}
	if sequence != 0 {
		r.Header.Set("X-Signal-Sequence", strconv.FormatUint(sequence, 10))
	}
	return h.client.Do(r)
}
func httpSignalError(r *http.Response) error {
	if r.StatusCode == 410 {
		var closed struct {
			Code   websocket.StatusCode `json:"code"`
			Reason string               `json:"reason"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&closed) == nil {
			return websocket.CloseError{Code: closed.Code, Reason: closed.Reason}
		}
	}
	return fmt.Errorf("HTTPS 訊號請求失敗：%s", r.Status)
}
func (h *httpConnection) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.lifetime, cancel)
	defer func() { stop(); cancel() }()
	h.readMu.Lock()
	defer h.readMu.Unlock()
	var failing time.Time
	for {
		message, err := h.poll(ctx)
		if err == nil && message == nil {
			failing = time.Time{}
			continue
		}
		if err == nil {
			return websocket.MessageText, message, nil
		}
		var temporary temporaryPollError
		if ctx.Err() != nil || !errors.As(err, &temporary) {
			return 0, nil, err
		}
		// 訊息在確認前保留於 Server，以相同 ack 重新輪詢不會遺失或重複。
		if failing.IsZero() {
			failing = time.Now()
		} else if time.Since(failing) >= pollRecovery {
			return 0, nil, err
		}
		timer := time.NewTimer(pollRetryInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 0, nil, ctx.Err()
		case <-timer.C:
		}
	}
}

const (
	pollRecovery      = 15 * time.Second
	pollRetryInterval = time.Second
)

// 只包含網路中斷與閘道暫時失效；工作階段失效、序號或格式錯誤立即回報。
type temporaryPollError struct{ error }

func (e temporaryPollError) Unwrap() error { return e.error }

// poll 執行一次長輪詢；沒有新訊息時回傳 nil。
func (h *httpConnection) poll(ctx context.Context) ([]byte, error) {
	r, err := h.request(ctx, "GET", "/signal/messages?ack="+strconv.FormatUint(h.ack, 10), nil, 0)
	if err != nil {
		return nil, temporaryPollError{err}
	}
	defer r.Body.Close()
	switch r.StatusCode {
	case http.StatusOK:
	case http.StatusNoContent:
		return nil, nil
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return nil, temporaryPollError{httpSignalError(r)}
	default:
		return nil, httpSignalError(r)
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 300*1024))
	if err != nil {
		return nil, temporaryPollError{err}
	}
	var item struct {
		Sequence uint64          `json:"sequence"`
		Message  json.RawMessage `json:"message"`
	}
	if err := json.Unmarshal(body, &item); err != nil {
		return nil, err
	}
	if item.Sequence != h.ack+1 {
		return nil, fmt.Errorf("HTTPS 訊號序號不連續")
	}
	if len(item.Message) == 0 {
		return nil, fmt.Errorf("HTTPS 訊號缺少訊息內容")
	}
	h.ack = item.Sequence
	return item.Message, nil
}
func (h *httpConnection) Write(ctx context.Context, _ websocket.MessageType, b []byte) error {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.lifetime, cancel)
	defer func() { stop(); cancel() }()
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	sequence := h.sequence + 1
	// 同一序號可重送，伺服器不會重複入列。
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		var r *http.Response
		r, err = h.request(ctx, "POST", "/signal/messages", b, sequence)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			continue
		}
		if r.StatusCode != 204 {
			err = httpSignalError(r)
			r.Body.Close()
			return err
		}
		r.Body.Close()
		h.sequence = sequence
		return nil
	}
	return err
}

// 關閉時同時取消長輪詢、傳訊與心跳；DELETE 使用獨立短期限回收 Server 名額。
func (h *httpConnection) Close(websocket.StatusCode, string) error {
	h.closeOnce.Do(func() {
		h.cancel()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		r, err := h.request(ctx, "DELETE", "/signal/session", nil, 0)
		if err == nil {
			if r.StatusCode != http.StatusNoContent && r.StatusCode != http.StatusGone && r.StatusCode != http.StatusUnauthorized {
				err = httpSignalError(r)
			}
			r.Body.Close()
		}
		h.client.CloseIdleConnections()
		h.closeErr = err
	})
	return h.closeErr
}
