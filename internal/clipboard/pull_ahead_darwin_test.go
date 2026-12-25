//go:build darwin && cgo

package clipboard

import (
	"bytes"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func aheadPattern(size int) []byte {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i*31 + i/101)
	}
	return data
}

func TestAheadPaceNeedsFastNetworkAndStopsOnQueue(t *testing.T) {
	slow := aheadPace{}
	for range 200 {
		slow.observe(75*time.Millisecond, 16*time.Millisecond)
	}
	if slow.window() != 1 {
		t.Fatalf("慢速網路不得提前讀取：%d", slow.window())
	}
	// 兩端幾乎沒有往返時間（例如同一台電腦）時，同時要求多塊反而較慢。
	local := aheadPace{}
	for range 200 {
		local.observe(650*time.Microsecond, 100*time.Microsecond)
	}
	if local.window() != 1 {
		t.Fatalf("沒有網路延遲時不需提前讀取：%d", local.window())
	}
	fast := aheadPace{}
	for range 20 {
		fast.observe(45*time.Millisecond, 3*time.Millisecond)
	}
	if fast.window() != aheadLimit {
		t.Fatalf("快速網路應用滿同時讀取數：%d", fast.window())
	}
	// 單次穿插關鍵影格不算排隊；整輪都變慢才退回單獨讀取。
	fast.observe(150*time.Millisecond, 0)
	for range 8 {
		fast.observe(46*time.Millisecond, 0)
	}
	if fast.window() != aheadLimit {
		t.Fatal("偶發延遲不應退回單獨讀取")
	}
	previous := 0
	for round := range 3 {
		for fast.window() > 1 {
			fast.observe(90*time.Millisecond, 0)
		}
		waited := 0
		for fast.window() == 1 && waited < 1000 {
			fast.observe(45*time.Millisecond, 3*time.Millisecond)
			waited++
		}
		if waited <= previous || waited == 1000 {
			t.Fatalf("第 %d 次排隊後的觀察期應延長且終會恢復：%d → %d", round, previous, waited)
		}
		previous = waited
	}
}

func TestAheadReaderKeepsOrderAndContent(t *testing.T) {
	data := aheadPattern(40*aheadBlock + 777)
	var active, peak, calls atomic.Int32
	reader := func(position int64) *aheadReader {
		return &aheadReader{size: int64(len(data)), position: position, next: position, read: func(offset int64, p []byte) (int, time.Duration, error) {
			n := active.Add(1)
			defer active.Add(-1)
			for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
			}
			// 後要求的區塊先完成，仍須依檔案順序交付。
			time.Sleep(time.Duration(3-calls.Add(1)%3) * time.Millisecond)
			return copy(p, data[offset:]), 0, nil
		}}
	}
	for _, start := range []int64{0, 5, int64(len(data)) - 3} {
		got, err := io.ReadAll(reader(start))
		if err != nil || !bytes.Equal(got, data[start:]) {
			t.Fatalf("從 %d 開始的內容不同：%v", start, err)
		}
	}
	if peak.Load() != aheadLimit {
		t.Fatalf("同時讀取數：%d", peak.Load())
	}
	if n, err := reader(int64(len(data))).Read(make([]byte, 8)); n != 0 || err != io.EOF {
		t.Fatal("檔案結尾應回傳 EOF")
	}
}

func TestAheadReaderFirstReadsStaySingleAndExact(t *testing.T) {
	var sizes []int
	r := &aheadReader{size: 1 << 20, read: func(_ int64, p []byte) (int, time.Duration, error) {
		sizes = append(sizes, len(p))
		return len(p), 50 * time.Millisecond, nil
	}}
	for _, size := range []int{1, 4096, 100 << 10} {
		if n, err := r.Read(make([]byte, size)); err != nil || n != min(size, aheadBlock) {
			t.Fatal(n, err)
		}
	}
	// 慢速網路從頭到尾只要求呼叫端需要的範圍。
	if len(sizes) != 3 || sizes[0] != 1 || sizes[1] != 4096 || sizes[2] != aheadBlock {
		t.Fatalf("要求大小改變：%v", sizes)
	}
}

func TestAheadReaderReportsErrorAtItsPosition(t *testing.T) {
	data, failure := aheadPattern(20*aheadBlock), errors.New("來源中斷")
	var mu sync.Mutex
	failing, failedAt := true, int64(-1)
	r := &aheadReader{size: int64(len(data)), read: func(offset int64, p []byte) (int, time.Duration, error) {
		mu.Lock()
		defer mu.Unlock()
		if failing && offset+int64(len(p)) > 12*aheadBlock {
			if failedAt < 0 || offset < failedAt {
				failedAt = offset
			}
			return 0, 0, failure
		}
		return copy(p, data[offset:]), 0, nil
	}}
	got, err := io.ReadAll(r)
	mu.Lock()
	failing = false
	mu.Unlock()
	if !errors.Is(err, failure) || failedAt < 0 || !bytes.Equal(got, data[:failedAt]) {
		t.Fatalf("錯誤之前的內容須完整交付：%d %v", len(got), err)
	}
	rest, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(rest, data[failedAt:]) {
		t.Fatalf("錯誤後應可從原位置繼續：%d %v", len(rest), err)
	}
}
