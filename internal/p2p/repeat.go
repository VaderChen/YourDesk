package p2p

import "time"

const (
	repeatEager    = time.Second      // 開頭與內容改變後的間隔。
	repeatEagerFor = 10 * time.Second // 維持上述間隔的時間。
	repeatSteady   = 10 * time.Second
)

// Repeat 決定何時重複公告同一份內容。控制通道不會遺失資料，重複只是讓較晚就緒的一方也能得知，以及在通道
// 尚未開啟而送出失敗時補上；一直每秒重送會使閒置的連線無法休眠。零值可直接使用，只由一個 goroutine 使用。
type Repeat struct {
	since, last time.Time
}

// Due 回報現在是否應送出；changed 表示內容和上次不同，立即送出並重新開始。
func (r *Repeat) Due(now time.Time, changed bool) bool {
	if changed || r.since.IsZero() {
		r.since, r.last = now, now
		return true
	}
	interval := repeatEager
	if now.Sub(r.since) >= repeatEagerFor {
		interval = repeatSteady
	}
	if now.Sub(r.last) < interval {
		return false
	}
	r.last = now
	return true
}
