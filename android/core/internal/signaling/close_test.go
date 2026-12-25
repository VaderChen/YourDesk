package signaling

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// 網路中斷，或對端在工作階段期間不讀取信令時，關閉不能等到函式庫的 5 秒逾時：
// 重連與重新註冊都要等它返回。關閉訊息仍須送達，伺服器才會立即釋放名額。
func TestCloseDoesNotWaitForSilentPeer(t *testing.T) {
	closed := make(chan struct{})
	received := make(chan websocket.StatusCode, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		<-closed // 用戶端返回前都不讀取，也就不會回覆關閉訊息。
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _, err = conn.Read(ctx)
		received <- websocket.CloseStatus(err)
	}))
	defer server.Close()
	conn, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &Client{conn: conn}
	started := time.Now()
	_ = client.Close()
	first := time.Since(started)
	_ = client.Close() // 連線清理與程序結束都會呼叫，重複關閉不得再等一次。
	total := time.Since(started)
	close(closed)
	if first > closeLimit+500*time.Millisecond || total > closeLimit+500*time.Millisecond {
		t.Errorf("關閉花了 %s，重複關閉後共 %s", first, total)
	}
	if status := <-received; status != websocket.StatusNormalClosure {
		t.Errorf("對端沒有收到正常關閉：%d", status)
	}
}
