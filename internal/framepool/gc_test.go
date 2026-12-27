package framepool

import (
	"os"
	"runtime/debug"
	"testing"
)

func percent() int {
	value := debug.SetGCPercent(100)
	debug.SetGCPercent(value)
	return value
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
	if got := percent(); got != streamGCPercent {
		t.Errorf("仍有連線時為 %d", got)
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
