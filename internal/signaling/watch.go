package signaling

import (
	"context"
	"encoding/json"
)

// Watch 在交換完成後繼續等待對端的下一份訊息。略過其他內容與未通過驗證的訊息，不詢問密碼；
// 連線關閉或 ctx 結束時返回錯誤。直連沒有後續訊息，不使用。
// 伺服器不支援 heartbeat-v2 時，結束 ctx 會一併關閉連線；交換已經完成，不再需要它。
func (c *Client) Watch(ctx context.Context) (Envelope, error) {
	for {
		_, b, err := c.conn.Read(ctx)
		if err != nil {
			return Envelope{}, err
		}
		var e Envelope
		if json.Unmarshal(b, &e) == nil && e.Room == c.room && e.Role != c.role && e.Binding == c.binding && c.verify(e) == nil {
			return e, nil
		}
	}
}
