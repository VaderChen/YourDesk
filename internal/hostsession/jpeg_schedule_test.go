package hostsession

import (
	"slices"
	"testing"
	"time"
)

func TestJPEGKeyframesSlowDownWhileUnchanged(t *testing.T) {
	start := time.Unix(1_700_000_000, 0)
	var k jpegKeyframes
	// 每 0.25 秒一張；返回送出完整影格的秒數。
	run := func(from, to time.Duration, changed func(time.Duration) bool) (at []float64) {
		for elapsed := from; elapsed < to; elapsed += 250 * time.Millisecond {
			now := start.Add(elapsed)
			key := k.due(now)
			if key {
				at = append(at, elapsed.Seconds())
			}
			k.encoded(now, key, !changed(elapsed))
		}
		return at
	}
	still := func(time.Duration) bool { return false }
	first := func(elapsed time.Duration) bool { return elapsed == 0 }
	if at := run(0, 1300*time.Second, first); !slices.Equal(at, []float64{0, 5, 15, 35, 75, 155, 315, 615, 915, 1215}) {
		t.Fatal("靜止時的間隔不符", at)
	}
	// 靜止很久後的第一次變動不立即重送整張，以免拖慢剛開始的操作；5 秒後才重送。
	once := func(elapsed time.Duration) bool { return elapsed == 1300*time.Second }
	if at := run(1300*time.Second, 1340*time.Second, once); !slices.Equal(at, []float64{1305, 1310, 1320}) {
		t.Fatal("變動後沒有恢復原本的節奏", at)
	}
	always := func(time.Duration) bool { return true }
	if at := run(1340*time.Second, 1360*time.Second, always); !slices.Equal(at, []float64{1340, 1345.25, 1350.5, 1355.75}) {
		t.Fatal("持續變動時應約每 5 秒重送", at)
	}
	k = jpegKeyframes{}
	if at := run(1360*time.Second, 1361*time.Second, still); !slices.Equal(at, []float64{1360}) {
		t.Fatal("要求重送時沒有立即送出", at)
	}
}
