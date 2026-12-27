package desktop

import "time"

const (
	captureRetryFirst = time.Second
	captureRetryLimit = 30 * time.Second
)

// captureRetry 決定持續擷取失敗後何時重試；重試前改用較慢的截圖。拔除螢幕、改變解析度與
// 睡眠喚醒造成的中斷通常很快結束，先隔 1 秒，持續失敗再逐次加倍。
type captureRetry struct {
	next   time.Time
	delay  time.Duration
	opened time.Time
}

func (r *captureRetry) ready(now time.Time) bool { return !now.Before(r.next) }

func (r *captureRetry) started(now time.Time) { r.opened = now }

// failed 的 brief 為假表示不會很快恢復，例如沒有螢幕錄製權限，或系統沒有回應而每次都要久候。
func (r *captureRetry) failed(now time.Time, brief bool) {
	// 開啟後隨即中斷仍算連續失敗，避免一直重新開啟。
	if !r.opened.IsZero() && now.Sub(r.opened) >= captureRetryLimit {
		r.delay = 0
	}
	r.opened = time.Time{}
	switch {
	case !brief || r.delay*2 > captureRetryLimit:
		r.delay = captureRetryLimit
	case r.delay == 0:
		r.delay = captureRetryFirst
	default:
		r.delay *= 2
	}
	r.next = now.Add(r.delay)
}
