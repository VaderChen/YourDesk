package video

import "time"

const (
	// 變動很少時最久多久重送一次完整影格。
	keyframeMaxDelay = 30 * time.Second
	// 內容完全沒有變動時，重送的間隔由 keyframeMaxDelay 起逐次加倍，最長到此為止。
	keyframeStillDelay = 5 * time.Minute
)

// keyframeSchedule 決定下一張是否為關鍵影格。打字、游標閃爍或靜止畫面的變動只有
// 數 KB，完整影格卻有數百 KB；達到間隔但累積變動還不到一張完整影格時先不重送。
// 接收端遺失影格會自行要求補送，復原前持續要求，因此每次要求只送一張，也不依賴定期重送復原。
type keyframeSchedule struct {
	interval   int
	frames     int // 上一張關鍵影格起的影格數；0 表示下一張必須是關鍵影格。
	keyBytes   int
	deltaBytes int
	last       time.Time // 上一張關鍵影格。
	still      bool      // 接下來的影格與上一張內容相同。
	changed    bool      // 上一張關鍵影格之後，內容有過變動。
	repeats    int       // 內容沒有變動而連續重送的次數。
}

// nativeInterval 是交給原生編碼器的上限。關鍵影格由本結構逐張指定，上限須大於最長間隔，
// 否則編碼器會自行插入；只有逐張關鍵影格直接交由編碼器處理。
func (s *keyframeSchedule) nativeInterval() int {
	if s.interval <= 1 {
		return 1
	}
	return 36000
}

// request 讓下一張成為關鍵影格。
func (s *keyframeSchedule) request() { s.frames = 0 }

func (s *keyframeSchedule) due(now time.Time) bool {
	switch {
	case s.frames == 0, s.interval <= 1:
		return true
	case s.frames < s.interval:
		return false
	}
	delay := keyframeMaxDelay
	if !s.changed && s.still {
		delay = min(keyframeStillDelay, keyframeMaxDelay<<s.repeats)
	}
	return s.deltaBytes >= s.keyBytes || now.Sub(s.last) >= delay
}

func (s *keyframeSchedule) encoded(now time.Time, keyframe bool, size int) {
	switch {
	case keyframe:
		if s.changed || !s.still || s.frames == 0 {
			s.repeats = 0
		} else {
			s.repeats = min(s.repeats+1, 8)
		}
		s.frames, s.keyBytes, s.deltaBytes, s.last, s.changed = 0, size, 0, now, false
	case !s.still: // 內容相同的影格只補足畫質，不算變動。
		s.deltaBytes += size
		s.changed = true
	}
	s.frames++
}
