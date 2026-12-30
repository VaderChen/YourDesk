package clipboard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image/png"
	"log/slog"
	"math"
	"math/rand/v2"
	"time"
)

// 兩端各自複製時，以共用的時間軸判斷哪一份較新，較舊的內容不可覆蓋較新的內容，
// 也不會各自換成對方的內容。舊版對端沒有時間資訊，沿用原本的規則。
const (
	beforeSession = 1       // 連線前就存在的內容，比連線後的任何複製都舊。
	stampUnit     = 1 << 20 // 約 1 毫秒；較低的位元用來區分兩端在同一毫秒的複製。
	maxStamp      = 1 << 62
	maxIncoming   = 4 * time.Second // 必須短於 pasteIdleTimeout，貼上才能等到結果。

	noticeInterval = 100 * time.Millisecond
	readAttempts   = 6
	// 檔案可能正在寫入或被其他程式鎖定；約兩分鐘內重試，但每次都要重新複製整個資料夾，不可無限重試。
	snapshotAttempts = 10
	firstRetry       = 250 * time.Millisecond
	longestRetry     = time.Minute
	echoWindow       = 3 * time.Second
	echoTolerance    = 3
)

var (
	errRemoteNewer  = errors.New("對方已有較新的剪貼簿內容")
	errBoardChanged = errors.New("本機剪貼簿已變更，不覆寫新內容")
	// macOS 的程式複製時先清空再放入內容，序號只在清空時改變；大圖的轉換介於兩者之間，可達一百多毫秒。
	// 這時讀到的空白不是最後結果，須再讀數次，否則這次複製永遠不會同步。
	errBoardEmpty = errors.New("剪貼簿目前沒有內容")
)

// contentError 表示這份內容本身無法傳送。再次讀取的結果相同，而讀取大型圖片或資料夾的負擔很大，
// 因此不自動重試；使用者重新複製或貼上時才會再次讀取。
type contentError struct{ error }

func (e contentError) Unwrap() error { return e.error }

// snapshotError 表示目前無法建立檔案快照，稍後可能恢復。
type snapshotError struct{ error }

func (e snapshotError) Unwrap() error { return e.error }

// 以下各欄位與方法均由 Sync.nativeMu 保護。
type order struct {
	started time.Time
	offset  int64 // 加到本機時鐘後，不早於已知的對方時間。
	side    int64
	last    int64
	noticed struct{ revision, stamp int64 } // 最近一次察覺的序號與時間，內容可能尚未讀取。
	stamp   int64                           // observed 那份內容的複製時間；0 表示沒有可辨識的內容。

	shared   string   // Sync.sent 那份內容的 look，兩端當時相同。
	received struct { // 最近一次寫入的對方內容。
		at   time.Time
		look string
	}
	echoes int

	sending bool      // 正在傳送本機的內容。
	sentAt  time.Time // 最近一次傳送結束的時間。

	failures   int
	retryAfter time.Time // 零值表示不需要重試。
}

func (o *order) start(revision int64) {
	*o = order{started: time.Now(), side: rand.Int64N(stampUnit), stamp: beforeSession}
	o.noticed.revision, o.noticed.stamp = revision, beforeSession
}

// clock 以開始時的時鐘加上經過時間計算，不受使用中校正系統時間影響。
func (o *order) clock() int64 {
	return o.started.UnixNano() + int64(time.Since(o.started)) + o.offset
}

func (o *order) follow(remote int64) {
	if remote > 0 && remote < maxStamp {
		o.offset += max(0, remote-o.clock())
	}
}

func (o *order) next() int64 {
	o.last = max(o.clock()/stampUnit, o.last/stampUnit+1)*stampUnit + o.side
	return o.last
}

// notice 回傳察覺這個序號的時間；同一個序號只記錄一次。
func (o *order) notice(revision int64) int64 {
	if revision != o.noticed.revision {
		o.noticed.revision, o.noticed.stamp = revision, o.next()
	}
	return o.noticed.stamp
}

// filled 表示先前讀到空白的同一個序號現在有內容了，要當成剛讀取的新內容。
func (o *order) filled(value content) bool { return o.stamp == 0 && value.Kind != "" }

// changed 記錄剛讀取的一份新內容。回傳 false 表示這是其他程式不斷重新發布剛收到的內容，
// 例如虛擬機器的剪貼簿共用；再傳回去會在兩端之間無限循環。
func (o *order) changed(revision int64, value content) bool {
	o.failures, o.retryAfter = 0, time.Time{}
	o.stamp = o.notice(revision)
	if time.Since(o.received.at) > echoWindow || look(value) != o.received.look {
		o.echoes = 0
		return true
	}
	o.echoes++
	if o.echoes == echoTolerance+1 {
		slog.Info("剪貼簿內容反覆重新發布，暫停傳回對方")
	}
	return o.echoes <= echoTolerance
}

// look 用來辨識重新發布的內容。其他程式可能改寫換行或重新編碼圖片，因此不比對原始位元組。
func look(value content) string {
	switch value.Kind {
	case "text":
		return fmt.Sprintf("%x", sha256.Sum256(bytes.ReplaceAll(value.Data, []byte("\r"), nil)))
	case "image":
		if config, err := png.DecodeConfig(bytes.NewReader(value.Data)); err == nil {
			return fmt.Sprint(config.Width, "×", config.Height)
		}
	}
	return value.Kind
}

// finished 決定失敗後何時重試：間隔逐次加倍，避免長時間反覆讀取與傳送。
func (o *order) finished(err error, reading bool) {
	if err == nil {
		o.failures, o.retryAfter = 0, time.Time{}
		return
	}
	o.failures++
	var invalid contentError
	var snapshot snapshotError
	attempts := math.MaxInt
	if errors.As(err, &snapshot) {
		attempts = snapshotAttempts
	} else if reading {
		attempts = readAttempts
	}
	if errors.As(err, &invalid) || o.failures >= attempts {
		o.retryAfter = time.Time{}
		return
	}
	o.retryAfter = time.Now().Add(min(firstRetry<<min(o.failures-1, 16), longestRetry))
}

func (o *order) retryDue() bool { return !o.retryAfter.IsZero() && !time.Now().Before(o.retryAfter) }

// awaitOrder 確認可以寫入對方的內容，成功時保持持有 nativeMu 並回傳目前的序號，由呼叫端寫入後解鎖。
// 本機剛複製而尚未讀取時先等它完成，才知道哪一份較新；began 是對方開始傳送時的本機序號。
func (s *Sync) awaitOrder(ctx context.Context, stamp, began int64) (int64, error) {
	deadline := time.Now().Add(maxIncoming)
	for {
		s.nativeMu.Lock()
		revision := s.board.revision()
		if stamp == 0 {
			if revision == began {
				return revision, nil
			}
			s.nativeMu.Unlock()
			return 0, errBoardChanged
		}
		s.order.notice(revision)
		if revision == s.observed {
			if s.order.stamp <= stamp {
				return revision, nil
			}
			s.nativeMu.Unlock()
			return 0, errRemoteNewer
		}
		if time.Now().After(deadline) {
			// 讀取本機內容可能正在等待這次寫入（例如另一個程式延遲提供內容），不可一直互相等待。
			if s.order.noticed.stamp > stamp {
				s.nativeMu.Unlock()
				return 0, errRemoteNewer // 尚未讀完，但已知是較晚複製的。
			}
			if revision == began {
				return revision, nil
			}
			s.nativeMu.Unlock()
			return 0, errBoardChanged
		}
		s.nativeMu.Unlock()
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// olderThanLocal 供開始接收時提早拒絕，避免傳完大型內容才捨棄。
func (s *Sync) olderThanLocal(stamp int64) bool {
	s.nativeMu.Lock()
	defer s.nativeMu.Unlock()
	return stamp != 0 && s.board.revision() == s.observed && s.order.stamp > stamp
}

// adoptLocked 在寫入對方的內容後更新狀態，呼叫端須持有 nativeMu。
func (s *Sync) adoptLocked(stamp int64, value content) {
	s.observed = s.board.revision()
	s.sent, s.sentValid, s.order.shared = s.observed, true, look(value)
	s.order.finished(nil, false)
	s.order.received.at, s.order.received.look = time.Now(), s.order.shared
	if stamp == 0 {
		stamp = s.order.next()
	}
	s.order.last = max(s.order.last, stamp) // 之後的複製一定比它新。
	s.order.stamp = stamp
	s.order.noticed.revision, s.order.noticed.stamp = s.observed, stamp
}

// holdsReceived 表示本機目前的內容來自對方，不需要再傳送。
func (s *Sync) holdsReceived() bool {
	s.nativeMu.Lock()
	defer s.nativeMu.Unlock()
	return s.sentValid && s.board.revision() == s.sent
}

// crossedLocked 處理與舊版對端同時傳送的情況，呼叫端須持有 nativeMu。舊版沒有時間資訊，
// 兩端會各自換成對方的內容；再傳回剛收到的這一份，兩端才會相同，貼上也不會一直貼出較舊的內容。
// 只由連線端傳回：被控端送來的一定剛複製，連線端則可能因為按下貼上而送出很久以前的內容。
// 舊版不會這樣傳回，因此不會來回循環。began 是對方這一份開始傳送的時間。
func (s *Sync) crossedLocked(stamp int64, began time.Time) {
	if s.viewer && stamp == 0 && (s.order.sending || !s.order.sentAt.Before(began)) {
		s.sentValid = false
		s.order.retryAfter = time.Now()
	}
}

// keepNoticing 在讀取與傳送期間持續記錄新複製的時間；等到傳送完成才察覺，會誤認它比對方的內容新。
func (s *Sync) keepNoticing(ctx context.Context) (stop func()) {
	ctx, stop = context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(noticeInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.nativeMu.Lock()
				s.order.notice(s.board.revision())
				s.nativeMu.Unlock()
			}
		}
	}()
	return stop
}
