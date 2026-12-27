//go:build darwin && cgo

package desktop

import (
	"errors"
	"image"
	"sync"
	"testing"
	"time"
)

// 擷取與輸入都依賴這些範圍，須與一般截圖使用的編號及座標一致。
func TestScreenMatchesScreenshotLayout(t *testing.T) {
	live, plain := &liveCapturer{}, ScreenshotCapturer{}
	if live.Count() != plain.Count() {
		t.Fatalf("螢幕數 %d 與 %d 不同", live.Count(), plain.Count())
	}
	seen := map[string]bool{}
	for display := range live.Count() {
		if got, want := live.Bounds(display), plain.Bounds(display); got != want {
			t.Errorf("第 %d 個螢幕的範圍 %v 與 %v 不同", display, got, want)
		}
		id := live.DisplayID(display)
		if id == "" || seen[id] {
			t.Errorf("第 %d 個螢幕的識別名稱 %q 無效或重複", display, id)
		}
		seen[id] = true
	}
	for _, display := range []int{-1, live.Count()} {
		if !live.Bounds(display).Empty() || live.DisplayID(display) != "" {
			t.Errorf("不存在的螢幕 %d 仍有資料", display)
		}
	}
}

// 每張影格會詢問數次；只有配置過期或擷取中斷後才重新向系統讀取。
func TestScreenLayoutIsReusedBriefly(t *testing.T) {
	original := queryScreens
	t.Cleanup(func() { queryScreens = original })
	queries := 0
	screens := []screen{{1, image.Rect(0, 0, 100, 50)}, {2, image.Rect(100, 0, 300, 50)}}
	queryScreens = func() []screen { queries++; return screens }
	c := &liveCapturer{}
	for range 50 {
		if c.Count() != 2 || c.Bounds(1) != screens[1].bounds || c.DisplayID(1) != "2" {
			t.Fatal("螢幕資料不符")
		}
	}
	if queries > 2 { // 忙碌的電腦可能剛好跨過期限。
		t.Fatalf("短時間內查詢了 %d 次", queries)
	}
	screens = screens[1:]
	c.queried = c.queried.Add(-layoutAge)
	if queries = 0; c.Count() != 1 || c.DisplayID(0) != "2" || c.DisplayID(1) != "" || !c.Bounds(1).Empty() || queries != 1 {
		t.Fatalf("過期後沒有採用新的配置，查詢 %d 次", queries)
	}
	screens = nil
	c.queried = c.queried.Add(-layoutAge)
	if queries = 0; c.Count() != 0 || c.DisplayID(0) != "" || queries != 1 {
		t.Fatal("沒有螢幕時仍有資料")
	}
	if _, err := c.Capture(0); err == nil {
		t.Fatal("沒有螢幕時仍能擷取")
	}
}

// 一般截圖以順序指定螢幕；拔除螢幕後不得把另一個螢幕當成原本的螢幕送出。
func TestScreenshotFallbackNeverUsesAnotherScreen(t *testing.T) {
	original := queryScreens
	t.Cleanup(func() { queryScreens = original })
	screens := []screen{{1, image.Rect(0, 0, 100, 50)}, {2, image.Rect(100, 0, 200, 50)}}
	queryScreens = func() []screen { return screens }
	c := &liveCapturer{id: 1, w: 100, h: 50}
	c.retry.failed(time.Now(), false) // 持續擷取暫時不可用。
	if c.DisplayID(0) != "1" {
		t.Fatal("螢幕資料不符")
	}
	screens = screens[1:]
	// 擷取略過之後，同一輪可能緊接著補送；此時已經讀到新的配置。
	for _, step := range []struct {
		name    string
		capture func(int) (image.Image, error)
	}{{"擷取", c.Capture}, {"補送", c.Snapshot}} {
		if img, err := step.capture(0); img != nil || !errors.Is(err, ErrNoNewFrame) {
			t.Errorf("%s送出了另一個螢幕：%v", step.name, err)
		}
	}
	if c.DisplayID(0) != "2" {
		t.Error("沒有採用新的配置")
	}
}

// 代理切換視野時會從命令的執行緒詢問螢幕數與範圍，與擷取同時進行。
func TestScreenLayoutIsSharedSafely(t *testing.T) {
	original := queryScreens
	t.Cleanup(func() { queryScreens = original })
	queryScreens = func() []screen { return []screen{{1, image.Rect(0, 0, 100, 50)}} }
	c := &liveCapturer{}
	var wait sync.WaitGroup
	for range 4 {
		wait.Go(func() {
			for end := time.Now().Add(3 * layoutAge); time.Now().Before(end); time.Sleep(time.Millisecond) {
				if c.Count() != 1 || c.Bounds(0).Dx() != 100 || c.DisplayID(0) != "1" {
					t.Error("螢幕資料不符")
					return
				}
			}
		})
	}
	wait.Wait()
}
