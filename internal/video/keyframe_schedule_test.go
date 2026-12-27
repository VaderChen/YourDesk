package video

import (
	"image"
	"math/rand"
	"slices"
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
	created := func(interval int) *keyframeSchedule { return &keyframeSchedule{interval: interval} }
	t.Run("小變動最久每 30 秒重送", func(t *testing.T) {
		at := scheduledKeyframes(created(10), start, 100*time.Millisecond, 100*time.Second, 1000)
		if !slices.Equal(at, []time.Duration{0, 30 * time.Second, 60 * time.Second, 90 * time.Second}) {
			t.Fatal(at)
		}
	})
	t.Run("內容沒有變動時逐次延長", func(t *testing.T) {
		s := created(10)
		s.still = true
		seconds := func(at []time.Duration) (out []int) {
			for _, v := range at {
				out = append(out, int(v/time.Second))
			}
			return out
		}
		// 補足畫質的影格很大也不算變動；最長每 5 分鐘一次。
		at := seconds(scheduledKeyframes(s, start, 500*time.Millisecond, 20*time.Minute, 20_000))
		if want := []int{0, 30, 90, 210, 450, 750, 1050}; !slices.Equal(at, want) {
			t.Fatal(at)
		}
		// 一有變動就回到 30 秒；變動後的靜止影格不影響期限。
		later := start.Add(20 * time.Minute)
		s.still = false
		s.encoded(later, false, 1000)
		s.still = true
		at = seconds(scheduledKeyframes(s, later, 500*time.Millisecond, 5*time.Minute, 1000))
		if want := []int{0, 30, 90, 210}; !slices.Equal(at, want) {
			t.Fatal(at)
		}
	})
	t.Run("變動累積到完整影格的大小", func(t *testing.T) {
		at := scheduledKeyframes(created(10), start, 50*time.Millisecond, 5*time.Second, 25_000)
		// 每 20 張變動累積 500 KB，下一張重送。
		if len(at) != 5 || at[1]-at[0] != 21*50*time.Millisecond {
			t.Fatal(at)
		}
	})
	t.Run("大變動維持設定的間隔", func(t *testing.T) {
		at := scheduledKeyframes(created(10), start, 50*time.Millisecond, 5*time.Second, 100_000)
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
	t.Run("每次要求只補送一張", func(t *testing.T) {
		s := created(10)
		scheduledKeyframes(s, start, 100*time.Millisecond, 20*time.Second, 1000)
		requested := start.Add(20 * time.Second)
		s.request()
		// 固定重送會占滿較慢的網路，補送後反而停頓更久。
		at := scheduledKeyframes(s, requested, 100*time.Millisecond, 29*time.Second, 1000)
		if len(at) != 1 || at[0] != 0 {
			t.Fatal(at)
		}
	})
}
