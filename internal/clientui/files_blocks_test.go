package clientui

import (
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestDownloadRequestsBlocksConcurrentlyInOrder(t *testing.T) {
	data := make([]byte, 60*4096+77)
	for i := range data {
		data[i] = byte(i*11 + i/4096)
	}
	var mu sync.Mutex
	active, peak := 0, 0
	client := controlledDownloadFixture(t, data, func(_ http.ResponseWriter, _ *http.Request, in controlledDownloadRequest) bool {
		if in.Action != "read" {
			return false
		}
		mu.Lock()
		active++
		peak = max(peak, active)
		mu.Unlock()
		// 較晚的區塊先完成，交付順序仍須正確。
		time.Sleep(time.Duration(3-in.Params.Offset/4096%4) * 2 * time.Millisecond)
		mu.Lock()
		active--
		mu.Unlock()
		return false
	})
	_, done := startControlledDownload(t, client)
	checkControlledBytes(t, awaitControlledResult(t, done), data)
	mu.Lock()
	defer mu.Unlock()
	if peak < 4 || peak > downloadWindow {
		t.Fatalf("同時要求 %d 塊", peak)
	}
}

// 中間一塊失敗時，後面已收到的區塊不可寫入；續傳從最後連續的位置開始。
func TestDownloadFailureKeepsOnlyContiguousBlocks(t *testing.T) {
	data := make([]byte, 30*4096)
	for i := range data {
		data[i] = byte(i * 3)
	}
	const broken = 9 * 4096
	var once sync.Once
	client := controlledDownloadFixture(t, data, func(w http.ResponseWriter, _ *http.Request, in controlledDownloadRequest) bool {
		failed := false
		if in.Action == "read" && in.Params.Offset == broken {
			once.Do(func() {
				failed = true
				time.Sleep(20 * time.Millisecond)
				http.Error(w, "disconnected", 503)
			})
		}
		return failed
	})
	control, done := startControlledDownload(t, client)
	if progress := waitControlledState(t, control, "interrupted"); progress.Received != broken {
		t.Fatalf("中斷位置：%+v", progress)
	}
	files, _ := filepath.Glob(filepath.Join(client.downloads, ".yourdesk-part-*"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	if info, err := os.Stat(files[0]); err != nil || info.Size() != broken {
		t.Fatalf("暫存檔包含不連續的內容：%v %v", info.Size(), err)
	}
	if err := control.resume(); err != nil {
		t.Fatal(err)
	}
	checkControlledBytes(t, awaitControlledResult(t, done), data)
}

func TestBlockWindowFollowsQueueing(t *testing.T) {
	w := blockWindow{size: 2}
	for range 40 {
		w.observe(30 * time.Millisecond)
	}
	if w.size != downloadWindow {
		t.Fatalf("延遲穩定時應用滿額度：%d", w.size)
	}
	// 同一輪較早送出的區塊都會偏慢，只縮小一次。
	for range downloadWindow {
		w.observe(400 * time.Millisecond)
	}
	if w.size != downloadWindow/2 {
		t.Fatalf("同一輪重複縮小：%d", w.size)
	}
	for range 40 {
		if w.observe(400 * time.Millisecond); w.size == 1 {
			break
		}
	}
	if w.size != 1 {
		t.Fatalf("持續排隊時應縮到最小：%d", w.size)
	}
	for range 3 {
		w.observe(35 * time.Millisecond)
	}
	if w.size != 3 {
		t.Fatalf("排隊後應逐輪增加：%d", w.size)
	}
}

// 傳輸途中換到延遲較高但空閒的網路，額度應重新用滿，不可沿用舊網路的基準。
func TestBlockWindowRecoversAfterPathChange(t *testing.T) {
	w := blockWindow{size: 2}
	for range 40 {
		w.observe(10 * time.Millisecond)
	}
	for range 200 {
		w.observe(150 * time.Millisecond)
	}
	if w.size != downloadWindow || w.base > 150*time.Millisecond {
		t.Fatalf("換網路後沒有恢復：額度 %d，基準 %v", w.size, w.base)
	}
	// 換回較快的網路時，基準立即跟上。
	if w.observe(10 * time.Millisecond); w.base != 10*time.Millisecond {
		t.Fatalf("基準：%v", w.base)
	}
}

// 以固定頻寬模擬：額度應用滿頻寬，但不累積過長的佇列。
func TestBlockWindowBoundsQueueOnSlowLink(t *testing.T) {
	const rtt, perBlock = 60 * time.Millisecond, 45 * time.Millisecond // 約 1 Mbps
	w := blockWindow{size: 2}
	var now, free time.Duration
	var sent []time.Duration
	var worst time.Duration
	const blocks = 400
	for confirmed := 0; confirmed < blocks; confirmed++ {
		for len(sent) < w.size {
			sent = append(sent, now)
		}
		// 每塊依序佔用頻寬，再加上固定往返時間。
		free = max(free, sent[0]+rtt) + perBlock
		now = max(now, free)
		elapsed := now - sent[0]
		sent = sent[1:]
		if confirmed > 20 {
			worst = max(worst, elapsed)
		}
		w.observe(elapsed)
	}
	if worst > 400*time.Millisecond {
		t.Fatalf("排隊過長：%v", worst)
	}
	if ideal := blocks * perBlock; now > ideal*5/4 {
		t.Fatalf("沒有用滿頻寬：%v，理想值 %v", now, ideal)
	}
}
