package main

import (
	"math"
	"time"

	"yourdesk/internal/p2p"
)

const (
	// 引擎把觸控板的像素除以 10，與滾輪的行數共用同一組數值。
	scrollPixels = 10
	// 觸控板垂直捲動時常帶少量水平分量；明顯偏向一軸時只送該軸，斜向移動維持兩軸。
	scrollAxisRatio = 2
	scrollAxisDecay = 100 * time.Millisecond
)

// scrollReport 把每次更新累積的捲動量轉成被控端能處理的訊息。
type scrollReport struct {
	restX, restY float64 // 尚未送出的零頭
	sumX, sumY   float64 // 隨時間衰減的移動量，只用來判斷方向
	at           time.Time
}

// control 的 pixels 為被控端是否支援像素捲動；precise 表示來源為觸控板等連續裝置。
func (s *scrollReport) control(now time.Time, dx, dy float64, precise, pixels bool, platform string) (p2p.Control, bool) {
	c := p2p.Control{Type: "wheel", Delta: dy}
	switch {
	case dx == 0 && dy == 0:
		return c, false
	case pixels && precise:
		x, y := s.lock(now, dx, dy)
		c.Pixels = true
		c.DeltaX, c.Delta = carry(&s.restX, x*scrollPixels), carry(&s.restY, y*scrollPixels)
	case pixels:
		c.DeltaX = dx
	case platform == "darwin":
		// 舊版 macOS 被控端會捨去小數；累積成整行再送，慢速捲動才有作用。
		c.Delta = carry(&s.restY, dy)
	}
	return c, c.Delta != 0 || c.DeltaX != 0
}

// carry 取出整數部分，零頭留待下次，因此總量不變。
func carry(rest *float64, delta float64) float64 {
	*rest += delta
	whole := math.Round(*rest)
	*rest -= whole
	return whole
}

func (s *scrollReport) lock(now time.Time, dx, dy float64) (float64, float64) {
	keep := math.Exp(-float64(now.Sub(s.at)) / float64(scrollAxisDecay))
	s.sumX, s.sumY, s.at = s.sumX*keep+math.Abs(dx), s.sumY*keep+math.Abs(dy), now
	if s.sumY > s.sumX*scrollAxisRatio {
		return 0, dy
	}
	if s.sumX > s.sumY*scrollAxisRatio {
		return dx, 0
	}
	return dx, dy
}
