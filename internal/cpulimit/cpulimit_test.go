package cpulimit

import (
	"os"
	"runtime"
	"testing"
)

// 前一次連線收尾時下一次可能已開始；全部結束後才還原，之後有畫面的連線不受影響。
func TestLimitLastsUntilLastSessionEnds(t *testing.T) {
	if value, set := os.LookupEnv("GOMAXPROCS"); set {
		os.Unsetenv("GOMAXPROCS")
		t.Cleanup(func() { os.Setenv("GOMAXPROCS", value) })
	}
	t.Cleanup(runtime.SetDefaultGOMAXPROCS)
	runtime.SetDefaultGOMAXPROCS()
	normal := runtime.GOMAXPROCS(0)
	want := min(processors, normal)
	first, second := Limit(), Limit()
	first()
	first()
	if got := runtime.GOMAXPROCS(0); got != want {
		t.Errorf("仍有連線時為 %d，應為 %d", got, want)
	}
	second()
	if got := runtime.GOMAXPROCS(0); got != normal {
		t.Errorf("全部結束後為 %d，應為 %d", got, normal)
	}
	t.Setenv("GOMAXPROCS", "7")
	defer Limit()()
	if got := runtime.GOMAXPROCS(0); got != normal {
		t.Errorf("使用者自訂時仍被改為 %d", got)
	}
	// 處理器原本就很少時不可反而增加。
	os.Unsetenv("GOMAXPROCS")
	runtime.GOMAXPROCS(1)
	restore := Limit()
	if got := runtime.GOMAXPROCS(0); got != 1 {
		t.Errorf("由 1 改為 %d", got)
	}
	restore()
	if got := runtime.GOMAXPROCS(0); got != 1 {
		t.Errorf("沒有限制卻在結束時改為 %d", got)
	}
}
