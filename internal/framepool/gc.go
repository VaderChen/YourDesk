package framepool

import (
	"os"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"sync"
)

// 影格重用後配置量很低，GC 次數不多；預設 100 會讓堆積等到活躍量的兩倍才回收，
// 而活躍量多為整張影格。改為 50 以少量 GC 時間換取較低的常駐記憶體。
const streamGCPercent = 50

// 影格不在 Go 的堆積時（macOS 被控端使用系統的影像緩衝區），活躍量與傳檔、命令列一樣只有約 2 MB，
// 每配置 1～4 MB 就會回收一次；收送封包不斷配置小區塊，每秒可達十餘次到數百次。因此依每次回收後的
// 活躍量調整，兩次回收之間至少可配置 garbageRoom。
const (
	garbageRoom       = 4 << 20
	maxGCPercent      = 150
	percentAdjustment = 25 // 差距較小時不調整；每次調整都會短暫暫停整個程序。
)

var garbage struct {
	sync.Mutex
	users, screens    int
	previous, percent int
	watching          bool
}

// LimitGarbage 供有畫面的連線開始時呼叫，結束時執行 restore 還原；使用者自訂的 GOGC 優先。
func LimitGarbage() (restore func()) { return tuneGarbage(1) }

// SpaceGarbage 供傳檔與命令列連線呼叫：只避免過於頻繁的回收，不會比預設更積極。
func SpaceGarbage() (restore func()) { return tuneGarbage(0) }

func tuneGarbage(screens int) (restore func()) {
	if _, custom := os.LookupEnv("GOGC"); custom {
		return func() {}
	}
	garbage.Lock()
	defer garbage.Unlock()
	if garbage.users++; garbage.users == 1 {
		garbage.previous = debug.SetGCPercent(maxGCPercent)
		garbage.percent = maxGCPercent
		if !garbage.watching {
			garbage.watching = true
			afterCollection()
		}
	}
	garbage.screens += screens
	adjustGarbage()
	return sync.OnceFunc(func() {
		garbage.Lock()
		defer garbage.Unlock()
		garbage.screens -= screens
		if garbage.users--; garbage.users == 0 {
			debug.SetGCPercent(garbage.previous)
			return
		}
		adjustGarbage()
	})
}

// adjustGarbage 須持有 garbage 的鎖。
func adjustGarbage() {
	least := garbage.previous
	if garbage.screens > 0 {
		least = streamGCPercent
	}
	next := max(least, int(min(maxGCPercent, garbageRoom*100/max(liveHeap(), 1))))
	if max(next-garbage.percent, garbage.percent-next) >= percentAdjustment {
		garbage.percent = next
		debug.SetGCPercent(next)
	}
}

func liveHeap() uint64 {
	sample := [1]metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(sample[:])
	return sample[0].Value.Uint64()
}

// afterCollection 在下一次回收後重新調整。沒有人參考的物件每次回收都會觸發終結函式，
// 不需要計時器，閒置時也不會喚醒程序。
func afterCollection() {
	runtime.SetFinalizer(&struct{ self *byte }{}, func(any) {
		garbage.Lock()
		defer garbage.Unlock()
		if garbage.users == 0 {
			garbage.watching = false
			return
		}
		adjustGarbage()
		afterCollection()
	})
}

// Release 在串流結束後釋放保留影格，並將空閒記憶體交還系統。
// 被控端會長時間等待下一次連線，不應持續佔用上次串流的尖峰用量。
func Release() {
	Drain()
	debug.FreeOSMemory()
}
