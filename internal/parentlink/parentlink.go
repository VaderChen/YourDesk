// Package parentlink 是連線程序與主介面之間的私有管道：標準輸入收密碼與操作，標準輸出送回事件與結果。
package parentlink

import (
	"encoding/json"
	"errors"
	"os"
	"strings"

	"yourdesk/internal/agentremote"
)

const eventPrefix = "YOURDESK_UI_EVENT "

// 單次寫入由執行階段序列化，同時送出的內容不會交錯。
func send(prefix string, value any) {
	if data, err := json.Marshal(value); err == nil {
		sendLine(prefix, data)
	}
}

func sendLine(prefix string, data []byte) {
	line := make([]byte, 0, len(prefix)+len(data)+1)
	os.Stdout.Write(append(append(append(line, prefix...), data...), '\n'))
}

// Emit 通知主介面連線狀態。
func Emit(event, message string) {
	send(eventPrefix, map[string]string{"event": event, "message": message})
}

// EmitData 送出附帶資料的事件；value 的 event 欄位是事件名稱。
func EmitData(value any) { send(eventPrefix, value) }

// Reply 送回一項操作的結果。
func Reply(response agentremote.Response) {
	if data, err := agentremote.EncodeResponse(response); err == nil {
		sendLine(agentremote.Prefix, data)
	}
}

// Error 的內容已是可直接顯示的說明，介面有對應的翻譯。
type Error string

func (e Error) Error() string { return string(e) }

// Message 將連線失敗的原因轉為給使用者看的說明。
func Message(err error, tailcat bool) string {
	var known Error
	if errors.As(err, &known) {
		return string(known)
	}
	message := "遠端連線失敗，請確認遠端 Client 與網路狀態後再試。"
	if strings.Contains(err.Error(), "時間超出") {
		message = "遠端握手資料已過期，請重新啟動遠端 Client，並確認雙方系統時間正確。"
	} else if strings.Contains(err.Error(), "deadline exceeded") {
		message = "等待遠端握手逾時；Client 已註冊，但尚未完成連線。請更新或重新啟動遠端 Client 後再試。"
	} else if strings.Contains(err.Error(), "signaling") || strings.Contains(err.Error(), "IP 直連") {
		message = "無法完成連線服務握手，請檢查網路與遠端 Client 狀態。"
	}
	// 只在本次連線選用 Tailcat 時提供相容性提醒，不直接判定失敗原因。
	if tailcat {
		message += " 對方可能尚未支援 Tailcat，請更新對方的 YourDesk，或關閉 Tailcat 後重試。"
	}
	return message
}
