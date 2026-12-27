package hostsession

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"yourdesk/internal/desktop"
	"yourdesk/internal/framepool"
	"yourdesk/internal/p2p"
)

// fakeDisplays 模擬可增減的螢幕；每個螢幕的亮度為名稱乘以 40，用來確認實際送出的是哪一個。
type fakeDisplays struct {
	mu       sync.Mutex
	names    []uint8
	failure  error
	attempts int
}

func (f *fakeDisplays) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failure, f.attempts = err, 0
}

func (f *fakeDisplays) failed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attempts
}

func (f *fakeDisplays) set(names ...uint8) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.names = names
}

func (f *fakeDisplays) name(display int) uint8 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if display < 0 || display >= len(f.names) {
		return 0
	}
	return f.names[display]
}

func (f *fakeDisplays) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.names)
}

func (f *fakeDisplays) Bounds(display int) image.Rectangle {
	if f.name(display) == 0 {
		return image.Rectangle{}
	}
	return image.Rect(0, 0, 320, 180).Add(image.Pt(320*display, 0))
}

func (f *fakeDisplays) Capture(display int) (image.Image, error) {
	f.mu.Lock()
	failure := f.failure
	f.attempts++
	f.mu.Unlock()
	if failure != nil {
		return nil, failure
	}
	img := framepool.Get(320, 180)
	draw.Draw(img, img.Bounds(), image.NewUniform(color.Gray{Y: f.name(display) * 40}), image.Point{}, draw.Src)
	return img, nil
}

func (f *fakeDisplays) Snapshot(display int) (image.Image, error) { return f.Capture(display) }
func (f *fakeDisplays) DisplayID(display int) string              { return string(rune('@' + f.name(display))) }
func (*fakeDisplays) Close()                                      {}

// shownDisplay 是連線端最後看到的狀態。
type shownDisplay struct {
	mu                    sync.Mutex
	index, count, picture int
}

func (s *shownDisplay) get() (index, count, picture int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.index, s.count, s.picture
}

func displaySession(t *testing.T, ctx context.Context, screens *fakeDisplays, state func(string)) (*p2p.Peer, *shownDisplay) {
	t.Helper()
	capturer, permissions := newCapturer, inputPermissions
	newCapturer = func() desktop.LiveCapturer { return screens }
	inputPermissions = func() error { return nil }
	hostSignal, viewerSignal := filesSmokeSignals(t, ctx)
	finished := make(chan error, 1)
	go func() {
		finished <- Stream(ctx, hostSignal, Options{Transport: filesSmokeMode, DisableRemoteData: true, DisableClipboard: true, FPS: 30, Quality: 80, Codec: "software-jpeg", OnState: state})
	}()
	shown := &shownDisplay{index: -1}
	viewer, err := p2p.NewViewerWithTransport(ctx, viewerSignal, filesSmokeMode, func(f p2p.Frame) {
		img, err := jpeg.Decode(bytes.NewReader(f.JPEG))
		if err != nil {
			return
		}
		gray, _, _, _ := img.At(0, 0).RGBA()
		shown.mu.Lock()
		defer shown.mu.Unlock()
		if f.Display == shown.index {
			shown.picture = int(gray>>8+20) / 40
		}
	}, func(c p2p.Control) {
		if c.Type != "displays" || c.Display == nil {
			return
		}
		shown.mu.Lock()
		defer shown.mu.Unlock()
		if *c.Display != shown.index {
			shown.picture = 0
		}
		shown.index, shown.count = *c.Display, c.DisplayCount
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = viewer.Close()
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Error("連線結束後工作階段沒有停止")
		}
		newCapturer, inputPermissions = capturer, permissions
	})
	return viewer, shown
}

func TestWatchedDisplaySurvivesLayoutChanges(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	screens := &fakeDisplays{names: []uint8{1, 2, 3}}
	viewer, shown := displaySession(t, ctx, screens, nil)
	expect := func(step string, index, picture int, names ...uint8) {
		t.Helper()
		if len(names) > 0 {
			screens.set(names...)
		}
		count := screens.Count()
		var i, c, p int
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if i, c, p = shown.get(); i == index && c == count && p == picture {
				time.Sleep(200 * time.Millisecond) // 確認穩定。
				if i, c, p = shown.get(); i == index && c == count && p == picture {
					return
				}
			}
		}
		t.Errorf("%s：看到第 %d 個（共 %d 個）、畫面 %d，應為第 %d 個（共 %d 個）、畫面 %d", step, i, c, p, index, count, picture)
	}
	choose := func(index int) {
		_ = viewer.SendControl(p2p.Control{Type: "display-select", Display: &index})
	}
	expect("開始", 0, 1)
	choose(2)
	expect("選擇第三個", 2, 3)
	expect("拔除中間的螢幕", 1, 3, 1, 3)
	expect("插回中間的螢幕", 2, 3, 1, 2, 3)
	choose(1)
	expect("選擇第二個", 1, 2)
	expect("拔除主螢幕", 0, 2, 2, 3)
	expect("恢復原本配置", 1, 2, 1, 2, 3)
	expect("更換主螢幕", 2, 2, 3, 1, 2)
	expect("正在看的螢幕消失", 0, 3, 3, 1)
	expect("很快恢復", 2, 2, 3, 1, 2)
	expect("再次消失", 0, 3, 3, 1)
	choose(1)
	expect("消失期間另選螢幕", 1, 1)
	expect("不再跳回", 1, 1, 3, 1, 2)
	if t.Failed() {
		t.Log("螢幕：", slices.Clone(screens.names))
	}
}

func TestWatchedDisplayReturnsOnlySoonAfterDisappearing(t *testing.T) {
	now := time.Now()
	screens := []string{"A", "B"}
	id := func(index int) string {
		if index < 0 || index >= len(screens) {
			return ""
		}
		return screens[index]
	}
	var w watchedDisplay
	w.choose("B")
	step := func(selected, want int, names ...string) int {
		t.Helper()
		screens = names
		got := w.follow(selected, len(names), id, now)
		if got != want {
			t.Fatalf("螢幕 %v 觀看第 %d 個，應為第 %d 個", names, got, want)
		}
		return got
	}
	selected := step(1, 1, "A", "B")
	selected = step(selected, 0) // 螢幕全部休眠後先後喚醒。
	now = now.Add(time.Hour)
	selected = step(selected, 0, "A")
	now = now.Add(displayReturn)
	selected = step(selected, 1, "A", "B")
	selected = step(selected, 0, "A")
	now = now.Add(displayReturn + time.Millisecond)
	step(selected, 0, "A", "B")

	w.choose("C")
	selected = step(2, 2, "A", "B", "C")
	selected = step(selected, 1, "A", "C") // 直接跟隨，中途不得切到其他螢幕。
	selected = step(selected, 0, "A", "B")
	selected = step(selected, 0, "B") // 暫時觀看的螢幕也消失時，仍記得原本的選擇。
	step(selected, 2, "A", "B", "C")
}

func TestUnidentifiedDisplaysKeepTheirIndex(t *testing.T) {
	var w watchedDisplay
	id := func(int) string { return "" }
	for _, step := range []struct{ selected, count, want int }{{1, 3, 1}, {1, 2, 1}, {1, 1, 0}, {0, 0, 0}, {5, 2, 0}, {-1, 2, 0}} {
		if got := w.follow(step.selected, step.count, id, time.Now()); got != step.want {
			t.Errorf("%+v 觀看第 %d 個", step, got)
		}
	}
}

type lockedBuffer struct {
	mu   sync.Mutex
	text strings.Builder
}

func (b *lockedBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(data)
}

func (b *lockedBuffer) count(text string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Count(b.text.String(), text)
}

func TestDesktopRecoversFromFailuresAndMissingDisplays(t *testing.T) {
	logs, previous := &lockedBuffer{}, slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	defer slog.SetDefault(previous)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	screens := &fakeDisplays{names: []uint8{1, 2}}
	states := make(chan string, 20)
	_, shown := displaySession(t, ctx, screens, func(state string) { states <- state })
	picture := func(want int) func() bool {
		return func() bool { _, _, got := shown.get(); return got == want }
	}
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-states:
			if got != want {
				t.Fatalf("狀態為 %q，應為 %q", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("沒有回報 %q", want)
		}
	}
	expect("connected")
	waitFilesSmoke(t, ctx, picture(1))

	for i := range 2 { // 恢復後再次以相同原因失敗，仍須記錄。
		screens.fail(errors.New("模擬擷取失敗"))
		expect("capture-unavailable")
		waitFilesSmoke(t, ctx, func() bool { return screens.failed() > 20 })
		if got := logs.count("模擬擷取失敗"); got != i+1 {
			t.Errorf("第 %d 次失敗後有 %d 行紀錄", i+1, got)
		}
		screens.set(uint8(3+i), 2) // 恢復後須送出完整的新畫面。
		screens.fail(nil)
		expect("capture-restored")
		waitFilesSmoke(t, ctx, picture(3+i))
	}

	screens.set()
	expect("capture-unavailable")
	waitFilesSmoke(t, ctx, func() bool { _, count, _ := shown.get(); return count == 0 })
	screens.set(5, 2)
	expect("capture-restored")
	waitFilesSmoke(t, ctx, picture(5))
}
