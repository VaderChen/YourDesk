package clipboard

import "errors"

var errReadChanged = errors.New("剪貼簿讀取期間已變更")

// boardRead 是一次穩定的讀取結果。
type boardRead struct {
	content
	revision int64
}

// readStableContent 讀取時不持有 Sync.nativeMu。延遲提供內容的 macOS Pasteboard
// 可能等待跨程序／跨裝置資料；接收端必須仍能發布新內容，解除相互等待。
// 系統在讀取期間更新序號時重新讀取；呼叫端提交狀態前仍須再次核對序號。
func (s *Sync) readStableContent(read func() (content, error)) (result boardRead, err error) {
	for attempt := 0; attempt < 4; attempt++ {
		s.nativeMu.Lock()
		result.revision = s.board.revision()
		s.order.notice(result.revision)
		s.nativeMu.Unlock()
		if result.content, err = read(); err != nil {
			return result, err
		}
		if result.revision == s.board.revision() {
			return result, nil
		}
	}
	return result, errReadChanged
}
