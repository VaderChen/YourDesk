package p2p

import (
	"errors"
	"log/slog"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// 作業系統一時無法接受資料時的等待上限。Wi-Fi 壅塞通常在數毫秒內恢復。
	sendWaitLimit = 200 * time.Millisecond
	// 已確認停住的端點只短暫嘗試，恢復後的第一個封包就能送出。
	stalledSendWait = 2 * time.Millisecond
)

// boundedSender 限制單一 UDP 封包等待送出的時間，逾時就捨棄，由上層當作遺失處理。
//
// macOS 偶爾會暫停整個 socket：傳送佇列是空的，送往任何位址卻都被拒絕，實測持續 10 毫秒到數秒，有時直到關閉為止。
// ICE 在唯一的工作執行緒上送出檢查，一直等待就會讓所有路徑停擺，連關閉連線都無法完成。
type boundedSender struct {
	mu       sync.Mutex // 系統本來就逐一送出，不增加等待。
	deadline time.Time
	stalled  bool
	changed  atomic.Bool // 外層設定過期限；寫入期間 mu 被占用，不能直接修改 deadline。
}

type datagramWriter interface {
	SetWriteDeadline(time.Time) error
	WriteTo([]byte, net.Addr) (int, error)
}

// setDeadline 轉交外層設定的期限。加密層關閉連線時會設定再清除，之後的封包必須重新套用自己的上限，否則可能一直等待。
func (s *boundedSender) setDeadline(conn datagramWriter, t time.Time) error {
	defer s.changed.Store(true)
	return conn.SetWriteDeadline(t)
}

func (s *boundedSender) writeTo(conn datagramWriter, b []byte, to net.Addr) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changed.Swap(false) {
		s.deadline = time.Time{}
	}
	now := time.Now()
	switch {
	case s.stalled:
		_ = conn.SetWriteDeadline(now.Add(stalledSendWait))
	case s.deadline.Sub(now) < sendWaitLimit*3/4: // 不必每個封包都重設。
		s.deadline = now.Add(sendWaitLimit)
		_ = conn.SetWriteDeadline(s.deadline)
	}
	n, err := conn.WriteTo(b, to)
	stalled := errors.Is(err, os.ErrDeadlineExceeded)
	if stalled && !s.stalled {
		slog.Warn("作業系統暫停接受資料，先捨棄這個網路端點的封包")
	}
	s.stalled = stalled
	return n, err
}
