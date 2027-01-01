//go:build darwin && cgo

package desktop

import (
	"os"
	"testing"
	"time"
	"unsafe"
)

// 沒有新影格時在 Go 等待通知：到期才返回，通知後立即再取，先前遺留的通知不會被當成影格。
func TestAwaitFrame(t *testing.T) {
	done, signal, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer done.Close()
	defer signal.Close()
	c := &liveCapturer{done: done, signal: signal}
	calls, status := 0, 0
	take := func(*unsafe.Pointer) int { calls++; return status }
	notify := func() {
		if _, err := signal.Write([]byte{1}); err != nil {
			t.Error(err)
		}
	}
	notify() // 上次等待到期後才送達的通知。
	started := time.Now()
	if _, got := c.awaitFrame(60*time.Millisecond, take); got != 0 || calls != 2 || time.Since(started) < 55*time.Millisecond {
		t.Fatalf("沒有影格時返回 %d、嘗試 %d 次、等待 %v", got, calls, time.Since(started))
	}
	for _, want := range []int{1, -1} {
		calls, status = 0, 0
		started = time.Now()
		if _, got := c.awaitFrame(5*time.Second, func(p *unsafe.Pointer) int {
			if calls == 0 {
				time.AfterFunc(20*time.Millisecond, notify)
			} else {
				status = want
			}
			return take(p)
		}); got != want || calls != 2 || time.Since(started) > 2*time.Second {
			t.Fatalf("通知後返回 %d、嘗試 %d 次、等待 %v", got, calls, time.Since(started))
		}
	}
	calls, status = 0, 1
	if _, got := c.awaitFrame(time.Second, take); got != 1 || calls != 1 {
		t.Fatal("已有影格時仍等待")
	}
}
