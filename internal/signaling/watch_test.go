package signaling

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type queuedConnection chan []byte

func (c queuedConnection) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	case b := <-c:
		return websocket.MessageText, b, nil
	}
}
func (queuedConnection) Write(context.Context, websocket.MessageType, []byte) error { return nil }
func (queuedConnection) Close(websocket.StatusCode, string) error                   { return nil }

// 任何人只要知道裝置 ID 就能送出訊息；沒有通過密碼驗證的須略過，也不可再詢問使用者密碼。
func TestWatchReturnsOnlyVerifiedMessages(t *testing.T) {
	secret, messages := []byte("watch-test-secret"), make(queuedConnection, 8)
	c := &Client{conn: messages, room: "room", role: RoleHost, secret: secret, ResolveSecret: func(context.Context) ([]byte, error) {
		t.Error("詢問了密碼")
		return nil, errors.New("unexpected")
	}}
	queue := func(room string, role Role, payload string, secret []byte) {
		t.Helper()
		e, err := NewEnvelope(room, role, KindAnswer, payload, secret)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(e)
		messages <- b
	}
	messages <- []byte("{")
	queue("room", RoleViewer, "forged", []byte("another-secret"))
	queue("other", RoleViewer, "wrong room", secret)
	queue("room", RoleHost, "own role", secret)
	queue("room", RoleViewer, "genuine", secret)
	e, err := c.Watch(t.Context())
	var payload string
	if err != nil || e.DecodePayload(&payload) != nil || payload != "genuine" {
		t.Fatalf("%v %q", err, payload)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := c.Watch(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("取消後沒有返回", err)
	}
}
