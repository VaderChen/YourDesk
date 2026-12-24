package framepool

import (
	"os"
	"runtime/debug"
	"sync"
)

// 影格重用後配置量很低，GC 次數不多；預設 100 會讓堆積等到活躍量的兩倍才回收，
// 而活躍量主要就是整張影格。改為 50 以少量 GC 時間換取較低的常駐記憶體。
const streamGCPercent = 50

var tuneOnce sync.Once

// LimitGarbage 供串流程序啟動時呼叫；使用者自訂的 GOGC 優先。
func LimitGarbage() {
	tuneOnce.Do(func() {
		if _, custom := os.LookupEnv("GOGC"); !custom {
			debug.SetGCPercent(streamGCPercent)
		}
	})
}

// Release 在串流結束後釋放保留影格，並將空閒記憶體交還系統。
// 被控端會長時間等待下一次連線，不應持續佔用上次串流的尖峰用量。
func Release() {
	Drain()
	debug.FreeOSMemory()
}
