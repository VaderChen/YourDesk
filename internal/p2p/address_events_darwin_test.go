package p2p

import (
	"context"
	"os"
	"testing"
	"time"
)

// 被控端每次重新註冊都會重新監看，結束後必須釋放 socket。
func TestAddressEventsReleaseSockets(t *testing.T) {
	open := func() int {
		entries, err := os.ReadDir("/dev/fd")
		if err != nil {
			t.Fatal(err)
		}
		return len(entries)
	}
	before := open()
	for range 50 {
		ctx, cancel := context.WithCancel(t.Context())
		events := addressEvents(ctx)
		if events == nil {
			t.Fatal("一般權限無法監看位址變動")
		}
		cancel()
		deadline := time.After(5 * time.Second)
		for ok := true; ok; {
			select {
			case _, ok = <-events:
			case <-deadline:
				t.Fatal("結束後沒有關閉通道")
			}
		}
	}
	if after := open(); after > before+5 {
		t.Fatalf("監看 50 次後，開啟的檔案由 %d 增為 %d", before, after)
	}
}

// 定期檢查與睡眠恢復都依賴這個計時器。
func TestAddressEventsTick(t *testing.T) {
	const tick = 50 * time.Millisecond
	begin := time.Now()
	events := kernelEvents(t.Context(), tick, networkClass, ipv4Subclass, ipv6Subclass)
	for range 4 {
		select {
		case <-events:
		case <-time.After(5 * time.Second):
			t.Fatal("沒有定期通知")
		}
	}
	if elapsed := time.Since(begin); elapsed < 3*tick {
		t.Fatalf("%v 內就通知 4 次", elapsed)
	}
}
