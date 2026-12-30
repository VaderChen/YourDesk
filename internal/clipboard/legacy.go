package clipboard

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"yourdesk/internal/p2p"
)

const MaxLegacyTextBytes = 32 * 1024

func (s *Sync) newChannelReady() bool {
	return s.remote.Load() && s.clipCtx != nil && s.clipCtx.Err() == nil && s.peer.ClipboardReady()
}

// 舊協定沒有接收 ack；文字寫入與後續按鍵在同一個有序控制工作者完成。
// P2P 接收回呼只負責排隊，不等待系統剪貼簿寫入。
func (s *Sync) Handle(c p2p.Control) bool {
	if c.Type != "clipboard-capabilities" && c.Type != "clipboard-text" {
		return false
	}
	if c.Type == "clipboard-capabilities" {
		s.legacyRemote.Store(true)
		return true
	}
	if s.remote.Load() || !s.legacyRemote.Load() || len(c.Clipboard) > MaxLegacyTextBytes || !validText(c.Clipboard) {
		return true
	}
	s.nativeMu.Lock()
	defer s.nativeMu.Unlock()
	value := content{Kind: "text", Data: c.Clipboard}
	if err := s.board.write(value); err != nil {
		slog.Warn("舊版剪貼簿文字寫入失敗", "error", err)
		return true
	}
	s.adoptLocked(0, value)
	return true
}
func (s *Sync) transferForPaste(ctx context.Context) error {
	// 給新通道能力協商短暫時間，避免連線剛建立就誤用舊協定。
	for !s.newChannelReady() && time.Since(s.started) < 2*time.Second {
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	if s.newChannelReady() {
		err := s.transfer(ctx, true)
		s.nativeMu.Lock()
		crossed := s.order.retryDue()
		s.nativeMu.Unlock()
		if err == nil && crossed {
			err = s.transfer(ctx, true) // 傳送期間收到舊版對端剛複製的內容，貼上的應是這一份。
		}
		return err
	}
	if s.legacyRemote.Load() {
		err := s.transferLegacy(ctx, true)
		if err == nil && s.newChannelReady() {
			return s.transfer(ctx, true)
		}
		return err
	}
	return nil
}
func (s *Sync) transferLegacy(ctx context.Context, force bool) error {
	select {
	case s.transferGate <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.transferGate }()
	if s.newChannelReady() {
		return nil
	}
	s.nativeMu.Lock()
	revision := s.board.revision()
	if !force && (s.observed == revision && !s.order.retryDue() || (s.sentValid && s.sent == revision)) {
		s.nativeMu.Unlock()
		return nil
	}
	s.nativeMu.Unlock()
	value, err := s.readStableContent(s.board.readText)
	s.nativeMu.Lock()
	defer s.nativeMu.Unlock()
	revision = value.revision
	if revision != s.board.revision() {
		return errReadChanged
	}
	if s.sentValid && s.sent == revision {
		return nil
	}
	if s.observed != revision || s.order.filled(value.content) {
		s.order.changed(revision, value.content)
		s.observed = revision
	}
	if err == nil && value.Kind == "" {
		s.order.stamp = 0
		s.order.finished(errBoardEmpty, true)
		return nil
	}
	s.order.finished(err, true)
	if err != nil {
		return err
	}
	if value.Kind != "text" {
		if force && value.Kind != "" {
			return errors.New("舊版備援只支援文字剪貼簿")
		}
		return nil
	}
	if len(value.Data) > MaxLegacyTextBytes || !validText(value.Data) {
		return errors.New("舊版文字剪貼簿上限為 32 KiB")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = s.peer.SendControl(p2p.Control{Type: "clipboard-text", Clipboard: value.Data}); err != nil {
		return err
	}
	s.sent, s.sentValid, s.order.shared = revision, true, look(value.content)
	return nil
}
