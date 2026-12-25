package clientui

import "time"

const (
	// 系統服務的連線狀態只能查詢，須定時更新。
	trayServiceInterval = time.Second
	// 其餘狀態在變動時通知；定時補查只用來發現其他程式安裝或移除了系統服務。
	serviceCheckInterval = 5 * time.Second
)

// trayState 是選單列／系統匣圖示需要的狀態。
type trayState struct {
	incoming   bool
	host       *process
	generation uint64
	mcp        int
	mcpVisible bool
}

// trayChange 通知圖示狀態可能已變動；多次通知可合併，讀取端一律取最新狀態。
func (s *server) trayChange() {
	select {
	case s.trayChanged <- struct{}{}:
	default:
	}
}

// readTrayState 同時回傳下次補查前可等待的時間。
func (s *server) readTrayState() (trayState, time.Duration) {
	incoming, managed := s.incomingConnected()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.incomingActive = incoming
	state := trayState{incoming: incoming, host: s.children["host"]}
	if state.host != nil {
		state.generation = state.host.incomingGeneration
	}
	for _, p := range s.children {
		if p.mcpOwned {
			state.mcp++
			state.mcpVisible = state.mcpVisible || p.mcpVisible
		}
	}
	if managed {
		return state, trayServiceInterval
	}
	return state, serviceCheckInterval
}
