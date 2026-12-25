package video

import "time"

const (
	// 開始傳送或收到補送要求後，這段期間固定依間隔重送。補送的完整影格可能再次遺失，
	// 舊版接收端也可能在切換螢幕時略過第一張完整影格。
	keyframeSettle = 10 * time.Second
	// 變動很少時最久多久重送一次完整影格。
	keyframeMaxDelay = 30 * time.Second
)

// keyframeSchedule 決定下一張是否為關鍵影格。打字、游標閃爍或靜止畫面的變動只有
// 數 KB，完整影格卻有數百 KB；達到間隔但累積變動還不到一張完整影格時先不重送。
// 接收端遺失影格會自行要求補送，不依賴定期重送復原。
type keyframeSchedule struct {
	interval   int
	frames     int // 上一張關鍵影格起的影格數；0 表示下一張必須是關鍵影格。
	keyBytes   int
	deltaBytes int
	last       time.Time // 上一張關鍵影格。
	restarted  time.Time // 工作階段開始或最近一次補送要求。
}

// nativeInterval 是交給原生編碼器的上限。關鍵影格由本結構逐張指定，上限須大於最長間隔，
// 否則編碼器會自行插入；只有逐張關鍵影格直接交由編碼器處理。
func (s *keyframeSchedule) nativeInterval() int {
	if s.interval <= 1 {
		return 1
	}
	return 36000
}

func (s *keyframeSchedule) restart(now time.Time) {
	s.frames, s.restarted = 0, now
}

func (s *keyframeSchedule) due(now time.Time) bool {
	switch {
	case s.frames == 0, s.interval <= 1:
		return true
	case s.frames < s.interval:
		return false
	}
	return s.deltaBytes >= s.keyBytes || now.Sub(s.restarted) < keyframeSettle || now.Sub(s.last) >= keyframeMaxDelay
}

func (s *keyframeSchedule) encoded(now time.Time, keyframe bool, size int) {
	if keyframe {
		s.frames, s.keyBytes, s.deltaBytes, s.last = 0, size, 0, now
	} else {
		s.deltaBytes += size
	}
	s.frames++
}
