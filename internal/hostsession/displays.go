package hostsession

import "time"

// 正在觀看的螢幕短暫消失（改變顯示模式、喚醒、重新接線）後恢復時自動切回；更久之後才
// 恢復就不再切換，避免打斷已在其他螢幕進行的操作。
const displayReturn = 10 * time.Second

// watchedDisplay 記住正在觀看的是哪一個螢幕。系統只以順序編號，增減螢幕或更換主螢幕後，
// 同一個編號可能是另一個螢幕。
type watchedDisplay struct {
	id     string // 空白表示系統沒有提供可辨識的名稱。
	missed string // 短暫消失、恢復後要切回的螢幕。
	since  time.Time
}

func (w *watchedDisplay) choose(id string) { *w = watchedDisplay{id: id} }

// follow 傳回應觀看的編號，每張影格擷取前呼叫；沒有螢幕時保留原本的選擇，等待恢復。
// 更換主螢幕後，新舊螢幕的位置與尺寸可能相同，只能比對識別名稱。
func (w *watchedDisplay) follow(selected, count int, id func(int) string, now time.Time) int {
	if count <= 0 {
		return 0
	}
	if selected < 0 || selected >= count {
		selected = 0
	}
	current := id(selected)
	if w.id == "" || (w.missed == "" && w.id == current) {
		w.id = current
		return selected
	}
	find := func(target string) (int, bool) {
		for index := range count {
			if id(index) == target {
				return index, true
			}
		}
		return 0, false
	}
	if w.missed != "" {
		if now.Sub(w.since) > displayReturn {
			w.missed = ""
		} else if index, ok := find(w.missed); ok {
			w.choose(w.missed)
			return index
		}
	}
	if index, ok := find(w.id); ok {
		return index
	}
	if w.missed == "" {
		w.missed, w.since = w.id, now
	}
	w.id = id(0)
	return 0
}
