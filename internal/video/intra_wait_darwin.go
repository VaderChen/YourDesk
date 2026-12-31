//go:build darwin && cgo

package video

import (
	"os"
	"time"
)

// nativeWaiter 等待在系統執行緒上執行的編碼或解碼，一次只有一項工作。完成時由 C 寫入一個位元組；
// 不讓那條執行緒呼叫 Go，否則 Go 會替它保留處理器約 10 毫秒，監控執行緒仍然無法休眠。
type nativeWaiter struct {
	done, signal *os.File
	received     [1]byte
}

func newNativeWaiter() (*nativeWaiter, error) {
	done, signal, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	return &nativeWaiter{done: done, signal: signal}, nil
}

// wait 只在工作真的完成時返回；提早返回會釋放系統仍在使用的影格。若一直沒有完成，由 ownedworker 的期限處理。
func (w *nativeWaiter) wait() {
	for {
		if n, _ := w.done.Read(w.received[:]); n == 1 {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

func (w *nativeWaiter) close() {
	_ = w.done.Close()
	_ = w.signal.Close()
}
