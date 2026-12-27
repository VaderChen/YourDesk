package hostsession

import "time"

const (
	jpegKeyframeDelay = 5 * time.Second
	// 內容沒有變動時，間隔由 jpegKeyframeDelay 起逐次加倍，最長到此為止。
	jpegKeyframeStillDelay = 5 * time.Minute
)

// jpegKeyframes 決定何時重送完整的 JPEG。變動後 5 秒內重送一次，讓遺失的區塊復原；
// 之後內容仍沒有變動就逐次延長，避免靜止時一直重送相同的畫面。零值表示立即重送。
type jpegKeyframes struct {
	last    time.Time
	changed time.Time // 上一張完整影格之後的第一次變動。
	repeats int
}

func (k *jpegKeyframes) due(now time.Time) bool {
	switch {
	case k.last.IsZero():
		return true
	case !k.changed.IsZero():
		return now.Sub(k.changed) >= jpegKeyframeDelay
	}
	return now.Sub(k.last) >= min(jpegKeyframeStillDelay, jpegKeyframeDelay<<k.repeats)
}

func (k *jpegKeyframes) encoded(now time.Time, keyframe, unchanged bool) {
	switch {
	case keyframe:
		if unchanged && k.changed.IsZero() && !k.last.IsZero() {
			k.repeats = int(min(k.repeats+1, 8))
		} else {
			k.repeats = 0
		}
		k.last, k.changed = now, time.Time{}
	case !unchanged && k.changed.IsZero():
		k.changed = now
	}
}
