// Package cpulimit 限制沒有畫面的連線同時使用的處理器數。
package cpulimit

import (
	"os"
	"runtime"
	"sync"
)

// 傳檔與命令列由許多很短的工作接力處理每個封包，處理器越多，花在互相喚醒執行緒的時間越多，
// 傳輸反而較慢。10 核心的電腦限制為 3 時，每 MB 的 CPU 時間少約四成，速度快約兩成；
// 量測見 docs/CPU-USAGE-2026-12-29.md。擷取、編碼與繪圖會長時間佔用處理器，有畫面的連線不應呼叫。
const processors = 3

var limited struct {
	sync.Mutex
	users int
}

// Limit 在連線開始時呼叫，結束時執行 restore 還原；使用者自訂的 GOMAXPROCS 優先。
func Limit() (restore func()) {
	if _, custom := os.LookupEnv("GOMAXPROCS"); custom {
		return func() {}
	}
	limited.Lock()
	defer limited.Unlock()
	if limited.users == 0 && runtime.GOMAXPROCS(0) <= processors {
		return func() {}
	}
	if limited.users++; limited.users == 1 {
		runtime.GOMAXPROCS(processors)
	}
	return sync.OnceFunc(func() {
		limited.Lock()
		defer limited.Unlock()
		if limited.users--; limited.users == 0 {
			runtime.SetDefaultGOMAXPROCS()
		}
	})
}
