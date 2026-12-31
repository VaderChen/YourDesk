//go:build darwin && cgo

package video

import (
	"errors"
	"os"
	"runtime/debug"
	"runtime/metrics"
	"testing"
	"time"
)

// 等待硬體時若占住呼叫 C 的執行緒，Go 的監控執行緒會以 20 微秒的間隔輪詢，每張畫面多喚醒數十次。
func TestHardwareWaitDoesNotHoldThread(t *testing.T) {
	encoder, err := NewIntraEncoder(CodecHardwareHEVC)
	if err != nil {
		t.Skip("沒有 HEVC 硬體編碼", err)
	}
	defer encoder.Close()
	decoder, err := newIntraDecoder(WireHEVC)
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()
	picture := colorBars(1920, 1080, 0)
	data, err := encoder.Encode(picture, 80) // 建立工作階段的時間不計。
	if err != nil {
		t.Skip("沒有 HEVC 硬體編碼", err)
	}
	if _, err = decoder.Decode(data); err != nil {
		t.Fatal(err)
	}
	held := func(name string, run func() error) {
		t.Helper()
		done := make(chan error, 1)
		go func() {
			for range 30 {
				if err := run(); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
		sample := []metrics.Sample{{Name: "/sched/goroutines/not-in-go:goroutines"}}
		var busy, total int
		for {
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(name, err)
				}
				t.Logf("%s：%d 次取樣有 %d 次停在 C 呼叫", name, total, busy)
				if busy*2 > total {
					t.Errorf("%s 等待硬體時占住執行緒：%d／%d", name, busy, total)
				}
				return
			case <-time.After(200 * time.Microsecond):
				metrics.Read(sample)
				if sample[0].Value.Kind() != metrics.KindUint64 {
					t.Skip("這個 Go 版本沒有這項統計")
				}
				if total++; sample[0].Value.Uint64() > 0 {
					busy++
				}
			}
		}
	}
	held("編碼", func() error { _, err := encoder.Encode(picture, 80); return err })
	held("解碼", func() error { _, err := decoder.(nativeDecoder).DecodeNative(data); return err })
}

// 每次重新連線、切換螢幕或改變格式都會重建編解碼器，等待用的管道必須一併關閉。
func TestCodecsCloseTheirPipes(t *testing.T) {
	open := func() int {
		entries, err := os.ReadDir("/dev/fd")
		if err != nil {
			t.Fatal(err)
		}
		return len(entries)
	}
	picture := colorBars(640, 368, 0)
	cycle := func() {
		encoder, err := NewIntraEncoder(CodecHardwareHEVC)
		if err != nil {
			t.Skip("沒有 HEVC 硬體編碼", err)
		}
		data, err := encoder.Encode(picture, 80)
		if err != nil {
			t.Skip("沒有 HEVC 硬體編碼", err)
		}
		decoder, err := newIntraDecoder(WireHEVC)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decoder.Decode(data); err != nil {
			t.Fatal(err)
		}
		if _, err := decoder.Decode([]byte{3, 0, 0, 0, 1, 0}); err == nil {
			t.Fatal("接受損壞的影格")
		}
		if _, err := decoder.Decode(data); err != nil {
			t.Fatal("損壞的影格之後無法繼續", err)
		}
		if err := errors.Join(encoder.Close(), decoder.Close()); err != nil {
			t.Fatal(err)
		}
	}
	defer debug.SetGCPercent(debug.SetGCPercent(-1)) // 垃圾回收會代為關閉檔案，掩蓋遺漏。
	cycle()                                          // 系統框架第一次使用時會自行開啟檔案。
	before := open()
	for range 20 {
		cycle()
	}
	if after := open(); after > before+4 {
		t.Fatalf("20 次重建後，開啟的檔案由 %d 增為 %d", before, after)
	}
}
