package clipboard

import (
	"bytes"
	"errors"
	"log/slog"
)

var errSourceChanged = errors.New("已取消舊的剪貼簿傳輸")

// checkSource 在本機已換成其他內容時回傳 errSourceChanged。序號只作為重新檢查的訊號；
// 系統重新發布相同內容不應中斷傳輸，此時改為記錄新的序號。
func (s *Sync) checkSource(source content, revision *int64) error {
	s.nativeMu.Lock()
	same := s.board.revision() == *revision
	s.nativeMu.Unlock()
	if same {
		return nil
	}
	value, err := s.readStableContent(s.board.read)
	s.nativeMu.Lock()
	defer s.nativeMu.Unlock()
	if err != nil {
		return err
	}
	if value.revision != s.board.revision() {
		return errors.New("檢查期間剪貼簿再次變更")
	}
	if s.sentValid && value.revision == s.sent {
		return errSourceChanged
	}
	if value.Kind != source.Kind || !bytes.Equal(value.Data, source.Data) {
		slog.Info("剪貼簿內容已更換，取消舊傳輸", "原類型", source.Kind, "新類型", value.Kind)
		return errSourceChanged
	}
	*revision = value.revision
	s.observed = value.revision
	return nil
}
