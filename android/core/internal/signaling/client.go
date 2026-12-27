package signaling

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"yourdeskandroid/core/internal/security"
)

var ErrHostOccupied = errors.New("此裝置已有另一個 Host 連線")

const heartbeatProtocolHeader = "YourDesk-Heartbeat-Protocol"
const heartbeatV2 = "heartbeat-v2"

type Client struct {
	binding string
	conn    clientConnection
	room    string
	role    Role
	secret  []byte
	clock   peerClock
	// 驗證失敗時由呼叫端取得密碼，保留同一份 offer 與 WebSocket。
	ResolveSecret func(context.Context) ([]byte, error)

	closeOnce sync.Once
	closed    chan struct{}
	closeErr  error
}

type clientConnection interface {
	Read(context.Context) (websocket.MessageType, []byte, error)
	Write(context.Context, websocket.MessageType, []byte) error
	Close(websocket.StatusCode, string) error
}

func Dial(ctx context.Context, url, room string, role Role, secret []byte) (*Client, error) {
	secureURL, err := security.SecureSignalURL(url)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(secureURL, "https://") {
		return dialHTTPS(ctx, secureURL, room, role, secret)
	}
	client, err := security.TLSHTTPClient(0)
	if err != nil {
		return nil, err
	}
	transport := client.Transport.(*http.Transport)
	transport.ForceAttemptHTTP2 = false
	transport.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	dialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	conn, resp, err := websocket.Dial(dialCtx, secureURL, &websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{
		"Origin":                []string{"https://yourdesk.local"},
		heartbeatProtocolHeader: []string{heartbeatV2},
	}})
	cancel()
	if err != nil {
		client.CloseIdleConnections()
		if ctx.Err() == nil {
			fallback, fallbackErr := security.SignalHTTPSURL(secureURL)
			if fallbackErr == nil {
				var result *Client
				result, fallbackErr = dialHTTPS(ctx, fallback, room, role, secret)
				if fallbackErr == nil {
					return result, nil
				}
			}
			return nil, fmt.Errorf("WSS 連線失敗：%v；HTTPS 備援失敗：%w", err, fallbackErr)
		}
		if resp != nil {
			return nil, fmt.Errorf("連接 signaling (%s): %w", resp.Status, err)
		}
		return nil, fmt.Errorf("連接 signaling: %w", err)
	}
	c := &Client{conn: conn, room: room, role: role, secret: secret, clock: measureClock(resp.Header)}
	join, err := newEnvelope(room, role, KindJoin, joinPayload(ctx, role), secret, c.clock.now())
	if err != nil {
		_ = conn.Close(websocket.StatusInternalError, "join failed")
		return nil, err
	}
	if err := c.write(ctx, join); err != nil {
		_ = conn.Close(websocket.StatusInternalError, "join failed")
		return nil, err
	}
	return c, nil
}

func (c *Client) Send(ctx context.Context, kind Kind, payload any) error {
	e, err := newEnvelope(c.room, c.role, kind, payload, c.secret, c.clock.now())
	if err != nil {
		return err
	}
	if c.binding != "" {
		e.Binding = c.binding
		b, err := e.signingBytes()
		if err != nil {
			return err
		}
		e.Signature = security.Sign(c.secret, b)
	}
	return c.write(ctx, e)
}

func (c *Client) Receive(ctx context.Context) (Envelope, error) {
	var expired int64 // 略過的 offer 的簽署時間。
	for {
		e, err := c.receiveOne(ctx)
		// 中央服務可能先送出待機／休眠前的快取；只略過過去的 offer。
		// 未來時間、answer、直連及驗證錯誤仍照常回報，不放寬驗證。
		if !c.IsDirect() && c.role == RoleViewer && errors.Is(err, ErrMessageTime) && e.Kind == KindOffer && e.Role == RoleHost && c.clock.now().Unix()-e.Timestamp > 300 {
			// 待機中的被控端每分鐘重新簽署；更新後仍然過期，表示對方的時鐘不準，再等也沒有結果。
			if expired != 0 && e.Timestamp > expired {
				return e, err
			}
			expired = e.Timestamp
			continue
		}
		if expired != 0 && errors.Is(err, context.DeadlineExceeded) {
			err = fmt.Errorf("%w，等待更新逾時：%w", ErrMessageTime, err)
		}
		return e, err
	}
}
func (c *Client) receiveOne(ctx context.Context) (Envelope, error) {
	readCtx := ctx
	cancel := func() {}
	if c.IsDirect() {
		readCtx, cancel = context.WithTimeout(ctx, 2*time.Minute)
	}
	_, b, err := c.conn.Read(readCtx)
	cancel()
	if err != nil {
		var closeErr websocket.CloseError
		if c.role == RoleHost && errors.As(err, &closeErr) && closeErr.Code == websocket.StatusPolicyViolation && closeErr.Reason == "role already occupied" {
			return Envelope{}, ErrHostOccupied
		}
		return Envelope{}, err
	}
	var e Envelope
	if err := json.Unmarshal(b, &e); err != nil {
		return Envelope{}, fmt.Errorf("解析 signaling envelope: %w", err)
	}
	if e.Room != c.room || e.Role == c.role {
		return Envelope{}, fmt.Errorf("收到錯誤 room 或 role 的 signaling 訊息")
	}
	if c.binding != e.Binding {
		return Envelope{}, errors.New("直連 TLS 工作階段驗證失敗")
	}
	for {
		if err := ctx.Err(); err != nil {
			return Envelope{}, err
		}
		err := c.verify(e)
		if err == nil {
			return e, nil
		}
		if !errors.Is(err, ErrAuthentication) || c.ResolveSecret == nil {
			return e, err
		}
		secret, err := c.ResolveSecret(ctx)
		if err != nil {
			return Envelope{}, err
		}
		c.secret = secret
	}
}

// closeLimit 是等待對端確認關閉的時間。關閉訊息一開始就已送出，等待只是確認；
// 網路已中斷時函式庫會等 5 秒，拖慢重連與重新註冊。
const closeLimit = time.Second

// Close 可重複呼叫；未完成的確認留在背景，由函式庫自己的期限結束。
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		c.closed = make(chan struct{})
		go func() {
			c.closeErr = c.conn.Close(websocket.StatusNormalClosure, "done")
			close(c.closed)
		}()
		// HTTPS 備援關閉時才送出釋放名額的要求，須等它完成；本身已有 3 秒期限。
		if _, polling := c.conn.(*httpConnection); polling {
			<-c.closed
			return
		}
		limit := time.NewTimer(closeLimit)
		defer limit.Stop()
		select {
		case <-c.closed:
		case <-limit.C:
		}
	})
	select {
	case <-c.closed:
		return c.closeErr
	default:
		return nil
	}
}

func (c *Client) write(ctx context.Context, e Envelope) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	err = c.conn.Write(ctx, websocket.MessageText, b)
	return err
}

// 待機 offer 每分鐘重新簽署，讓中央服務保存的握手資料保持有效。
// SDP 與 PeerConnection 維持同一份，避免更新時破壞正在進行的握手。
func (c *Client) OfferAndReceive(ctx context.Context, payload any) (Envelope, error) {
	if err := c.Send(ctx, KindOffer, payload); err != nil {
		return Envelope{}, err
	}
	if c.IsDirect() {
		return c.Receive(ctx)
	}
	waiting, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{})
	writeErrors := make(chan error, 1)
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-waiting.Done():
				return
			case <-ticker.C:
				writeCtx, end := context.WithTimeout(waiting, 10*time.Second)
				err := c.Send(writeCtx, KindOffer, payload)
				end()
				if err != nil {
					writeErrors <- err
					cancel()
					return
				}
			}
		}
	}()
	e, err := c.Receive(waiting)
	cancel()
	<-stopped
	if err != nil {
		select {
		case writeErr := <-writeErrors:
			return Envelope{}, writeErr
		default:
		}
	}
	return e, err
}

func (c *Client) IsDirect() bool { return c.binding != "" }
