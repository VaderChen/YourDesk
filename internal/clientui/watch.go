package clientui

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"time"
)

const (
	// 沒有變更時最久多久回覆一次，讓頁面確認本機服務仍在；macOS 的網頁元件等候超過 60 秒會視為失敗。
	watchLimit = 50 * time.Second
	// 檢查本機狀態的間隔，決定變更後多久出現在畫面上。
	stateWatchInterval = 2 * time.Second
	// 向伺服器查詢上線狀態的間隔。
	presenceWatchInterval = 5 * time.Second
	watchVersion          = "X-YourDesk-Version"
)

// serveWatch 回覆 read 取得的內容與它的版本。頁面以 after 帶回已有的版本時，等到內容不同才回覆，期限內都相同則
// 回覆 204。頁面定期詢問時，每次都要經過網頁、網路與本機服務三個程序，閒置時的耗用大多在此。
func (s *server) serveWatch(w http.ResponseWriter, r *http.Request, interval time.Duration, read func() ([]byte, error)) {
	after := r.URL.Query().Get("after")
	if after != "" { // 一般要求的回覆期限較短。
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(watchLimit + 5*time.Second))
	}
	limit := time.NewTimer(watchLimit)
	defer limit.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		body, err := read()
		if err != nil {
			fail(w, err)
			return
		}
		hash := fnv.New64a()
		_, _ = hash.Write(body)
		if version := fmt.Sprintf("%x", hash.Sum64()); version != after {
			w.Header().Set(watchVersion, version)
			respond(w, 200, json.RawMessage(body))
			return
		}
		select {
		case <-ticker.C:
		case <-limit.C:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-r.Context().Done(): // 頁面已隱藏或重新詢問。
			return
		case <-s.closing: // 關閉程式時不讓頁面的等待拖延。
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
}
