package framepool

import (
	"os"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"testing"
	"time"
)

func percent() int {
	sample := []metrics.Sample{{Name: "/gc/gogc:percent"}}
	metrics.Read(sample)
	return int(sample[0].Value.Uint64())
}

var kept []byte

// 影格多時維持 50；活躍量少時須保留足夠的空間，否則收送封包會讓程序一直在回收。
func TestGarbageRoomFollowsLiveHeap(t *testing.T) {
	if value, set := os.LookupEnv("GOGC"); set {
		os.Unsetenv("GOGC")
		t.Cleanup(func() { os.Setenv("GOGC", value) })
	}
	defer debug.SetGCPercent(debug.SetGCPercent(100))
	defer func() { kept = nil }()
	settles := func(want int) {
		t.Helper()
		for range 100 {
			runtime.GC()
			time.Sleep(time.Millisecond)
			if percent() == want {
				return
			}
		}
		t.Fatalf("保留 %d MB 時的比例為 %d，應為 %d", len(kept)>>20, percent(), want)
	}
	files := SpaceGarbage()
	t.Cleanup(files)
	settles(maxGCPercent)
	kept = make([]byte, 40<<20)
	settles(100) // 沒有畫面時不比預設積極。
	screen := LimitGarbage()
	t.Cleanup(screen)
	settles(streamGCPercent)
	kept = nil
	settles(maxGCPercent)
	// 只數回收次數：一般的收送量不應讓程序不斷回收。
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 24 << 10 {
		kept = make([]byte, 1<<10)
	}
	runtime.ReadMemStats(&after)
	if n := after.NumGC - before.NumGC; n > 8 {
		t.Errorf("配置 24 MB 小區塊期間回收了 %d 次", n)
	}
	screen()
	files()
	settles(100)
}

// 前一次連線收尾時下一次可能已開始；全部結束後才還原，傳檔不受上一次畫面連線影響。
func TestLimitGarbageLastsOnlyWhileStreaming(t *testing.T) {
	if value, set := os.LookupEnv("GOGC"); set {
		os.Unsetenv("GOGC")
		t.Cleanup(func() { os.Setenv("GOGC", value) })
	}
	defer debug.SetGCPercent(debug.SetGCPercent(120))
	first := LimitGarbage()
	second := LimitGarbage()
	first()
	first()
	if got := percent(); got == 120 {
		t.Error("仍有連線時就已還原")
	}
	second()
	if got := percent(); got != 120 {
		t.Errorf("全部結束後為 %d", got)
	}
	t.Setenv("GOGC", "80")
	defer LimitGarbage()()
	if got := percent(); got != 120 {
		t.Errorf("使用者自訂時仍被改為 %d", got)
	}
}
