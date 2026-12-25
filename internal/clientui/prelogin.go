package clientui

import (
	"context"
	"errors"
	"net/http"
	"time"
	"yourdesk/internal/prelogin"
)

type preloginChange struct {
	Enabled         bool `json:"enabled"`
	SecureAttention bool `json:"secureAttention"`
	DesktopAccess   bool `json:"desktopAccess"`
	Remove          bool `json:"remove"`
}

func preloginChangeNeeded(status prelogin.State, request preloginChange) (bool, error) {
	if !status.Supported {
		return false, errors.New(status.Message)
	}
	if request.Remove {
		if request.Enabled || request.SecureAttention || request.DesktopAccess || !status.DesktopAccessSupported {
			return false, errors.New("無效的系統服務移除要求")
		}
		return status.Removable(), nil
	}
	if request.SecureAttention && (!request.Enabled || !status.SASSupported) {
		return false, errors.New("無效的 Ctrl+Alt+Del 授權要求")
	}
	if request.DesktopAccess && (request.SecureAttention || !status.DesktopAccessSupported) {
		return false, errors.New("無效的系統操作授權要求")
	}
	if request.DesktopAccess && !request.Enabled && status.Enabled {
		return false, errors.New("請先關閉登入前啟動，再移除系統操作授權。")
	}
	current := status.Enabled
	if request.DesktopAccess || request.SecureAttention {
		current = status.Managed()
	}
	return current != request.Enabled || (request.SecureAttention && (!status.SASAllowed || status.SASDisabled)), nil
}

// 呼叫端持有 s.mu，與 Host 啟動／服務交接共用同一把鎖。
func (s *server) preloginState() prelogin.State {
	state := prelogin.Status()
	state.Busy = s.preloginBusy
	if s.preloginMessage != "" {
		state.Message = s.preloginMessage
		// 進度與一般說明不是錯誤；非忙碌時留下的操作訊息才代表失敗。
		if !s.preloginBusy {
			state.Error = s.preloginMessage
		}
	}
	return state
}
func (s *server) handlePrelogin(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path == "/api/prelogin/sas" {
		if r.Method != "POST" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return true
		}
		var request struct {
			Enabled *bool `json:"enabled"`
		}
		if err := decode(w, r, &request); err != nil {
			fail(w, err)
			return true
		}
		if request.Enabled == nil {
			fail(w, errors.New("無效的 Ctrl+Alt+Del 開關要求"))
			return true
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.preloginBusy {
			fail(w, errors.New("未登入服務正在變更，請稍候。"))
			return true
		}
		if err := prelogin.SetSecureAttentionEnabled(r.Context(), *request.Enabled); err != nil {
			fail(w, err)
			return true
		}
		respond(w, 200, map[string]bool{"ok": true})
		return true
	}
	if r.URL.Path != "/api/prelogin" {
		return false
	}
	if r.Method == "GET" {
		s.mu.Lock()
		defer s.mu.Unlock()
		respond(w, 200, s.preloginState())
		return true
	}
	if r.Method != "POST" {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return true
	}
	var request preloginChange
	if err := decode(w, r, &request); err != nil {
		fail(w, err)
		return true
	}
	s.mu.Lock()
	if s.preloginBusy {
		s.mu.Unlock()
		fail(w, errors.New("未登入服務正在變更，請稍候。"))
		return true
	}
	status := prelogin.Status()
	needed, err := preloginChangeNeeded(status, request)
	if err != nil {
		s.mu.Unlock()
		fail(w, err)
		return true
	}
	if !needed {
		s.mu.Unlock()
		respond(w, 200, map[string]bool{"ok": true})
		return true
	}
	s.preloginBusy = true
	s.preloginMessage = "正在變更系統服務，請完成管理員授權。"
	if !request.SecureAttention && !request.DesktopAccess && !request.Remove && status.RuntimeProtocol == 1 {
		s.preloginMessage = "正在變更系統服務。"
	}
	config := prelogin.Config{Tailcat: s.preferences.TailcatEnabled, Room: s.info["room"], Signal: s.options.Signal, Secret: s.options.Secret, Codec: s.preferences.Codec, CodecGoal: s.preferences.CodecGoal, Direct: s.preferences.DirectListen}
	host := s.children["host"]
	if request.SecureAttention && status.Managed() {
		host = nil
	} // 僅調整原則時不必停止既有 Host。
	if host != nil {
		host.stdin.Close()
	}
	s.mu.Unlock()
	// 授權對話框可能超過 HTTP 逾時；用 APP 生命週期與狀態輪詢管理工作。
	go func() {
		ctx, cancel := context.WithTimeout(s.updater.ctx, 2*time.Minute)
		defer cancel()
		var err error
		if host != nil {
			select {
			case <-host.done:
			case <-ctx.Done():
				err = ctx.Err()
			}
		}
		if err == nil {
			if request.Remove {
				err = prelogin.RemoveService(ctx)
			} else if request.SecureAttention {
				err = prelogin.ConfigureSecureAttention(ctx, config)
			} else if request.DesktopAccess {
				err = prelogin.ConfigureDesktopAccess(ctx, request.Enabled, config)
			} else {
				err = prelogin.Configure(ctx, request.Enabled, config)
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.preloginBusy = false
		s.trayChange()
		if err != nil {
			s.preloginMessage = err.Error()
		} else {
			s.preloginMessage = ""
		}
	}()
	respond(w, 202, map[string]bool{"pending": true})
	return true
}
