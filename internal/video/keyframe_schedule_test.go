package video

import (
	"image"
	"math/rand"
	"testing"
	"time"
)

// 細節接近文字頁面，完整影格明顯大於靜止時的相依影格。
func detailedTestImage() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	random := rand.New(rand.NewSource(1))
	for i := 0; i < len(img.Pix); i += 4 {
		v := byte(240)
		if random.Intn(4) == 0 {
			v = 30
		}
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = v, v, v, 255
	}
	return img
}

// 依序送出影格，返回關鍵影格的時間。size 決定非關鍵影格的大小。
func scheduledKeyframes(s *keyframeSchedule, start time.Time, period, length time.Duration, size int) (at []time.Duration) {
	for elapsed := time.Duration(0); elapsed < length; elapsed += period {
		now := start.Add(elapsed)
		key := s.due(now)
		if key {
			at = append(at, elapsed)
			s.encoded(now, true, 500_000)
		} else {
			s.encoded(now, false, size)
		}
	}
	return at
}

func TestKeyframeSchedule(t *testing.T) {
	start := time.Unix(1_700_000_000, 0)
	created := func(interval int) *keyframeSchedule {
		s := &keyframeSchedule{interval: interval}
		s.restart(start)
		return s
	}
	t.Run("小變動在穩定後延後重送", func(t *testing.T) {
		at := scheduledKeyframes(created(10), start, 100*time.Millisecond, 100*time.Second, 1000)
		// 前 10 秒固定每 10 張一次，之後最久每 30 秒一次。
		if len(at) != 13 || at[9] != 9*time.Second || at[10] != 39*time.Second || at[11] != 69*time.Second || at[12] != 99*time.Second {
			t.Fatal(at)
		}
	})
	t.Run("變動累積到完整影格的大小", func(t *testing.T) {
		at := scheduledKeyframes(created(10), start.Add(keyframeSettle), 50*time.Millisecond, 5*time.Second, 25_000)
		// 每 20 張變動累積 500 KB，下一張重送。
		if len(at) != 5 || at[1]-at[0] != 21*50*time.Millisecond {
			t.Fatal(at)
		}
	})
	t.Run("大變動維持設定的間隔", func(t *testing.T) {
		at := scheduledKeyframes(created(10), start.Add(keyframeSettle), 50*time.Millisecond, 5*time.Second, 100_000)
		if len(at) != 10 || at[1]-at[0] != 500*time.Millisecond {
			t.Fatal(at)
		}
	})
	t.Run("設定間隔較長時不會提早重送", func(t *testing.T) {
		at := scheduledKeyframes(created(300), start, 50*time.Millisecond, 20*time.Second, 1_000_000)
		if len(at) != 2 || at[1] != 15*time.Second {
			t.Fatal(at)
		}
	})
	t.Run("逐張關鍵影格不延後", func(t *testing.T) {
		if at := scheduledKeyframes(created(1), start.Add(time.Minute), 50*time.Millisecond, time.Second, 1); len(at) != 20 {
			t.Fatal(at)
		}
	})
	t.Run("要求補送後恢復固定節奏", func(t *testing.T) {
		s := created(10)
		scheduledKeyframes(s, start, 100*time.Millisecond, 20*time.Second, 1000)
		requested := start.Add(20 * time.Second)
		s.restart(requested)
		at := scheduledKeyframes(s, requested, 100*time.Millisecond, 12*time.Second, 1000)
		if len(at) != 10 || at[0] != 0 || at[1] != time.Second {
			t.Fatal(at)
		}
	})
}
