//go:build darwin && cgo

package main

import (
	"errors"
	"fmt"
	"image"
	"math/rand/v2"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"yourdesk/internal/clipboard"
	"yourdesk/internal/rawkey"
)

// 檢查對引擎主迴圈的修改：狀態每輪只取得一次、休眠可由新影格結束，以及沒有改動時不送顯。
func TestViewerRoundsFollowWindowAndFrames(t *testing.T) {
	if os.Getenv("YOURDESK_WINDOW_SMOKE") != "1" {
		t.Skip("設定 YOURDESK_WINDOW_SMOKE=1 開啟實際視窗，檢查視窗狀態與新影格的延遲")
	}
	helper := exec.Command(os.Args[0])
	helper.Env = append(os.Environ(), "YOURDESK_ROUND_HELPER=1")
	out, err := helper.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)
}

type roundWindow struct {
	*game
	inUpdate chan func()
	drawn    chan time.Time
}

func (w *roundWindow) Update() error {
	select {
	case f := <-w.inUpdate:
		f()
	default:
	}
	return w.game.Update()
}

func (w *roundWindow) DrawFinalScreen(screen ebiten.FinalScreen, offscreen *ebiten.Image, geoM ebiten.GeoM) {
	before := w.presentedFrames.Load()
	w.game.DrawFinalScreen(screen, offscreen, geoM)
	if w.presentedFrames.Load() != before {
		w.drawn <- time.Now()
	}
}

func runRoundWindow() error {
	scaler, err := newImageScaler()
	if err != nil {
		return err
	}
	w := &roundWindow{
		game: &game{
			scaler: scaler, ml: newMLWorker(), clipboard: clipboard.NewViewer(),
			rawHeld: map[int]rawkey.Event{}, lastButtons: map[ebiten.MouseButton]bool{}, lastKeys: map[ebiten.Key]bool{},
			redraw: redrawGate{arrived: make(chan struct{}, 1)},
		},
		inUpdate: make(chan func()), drawn: make(chan time.Time, 1024),
	}
	go func() {
		if err := w.check(); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		os.Exit(0)
	}()
	ebiten.SetWindowTitle("YourDesk 主迴圈測試")
	ebiten.SetRunnableOnUnfocused(true)
	ebiten.SetScreenClearedEveryFrame(!skipsUnchangedFrames)
	ebiten.SetWindowSize(640, 400)
	ebiten.SetWindowFloating(true) // 不搶焦點，但不可被其他視窗遮住。
	nativePrepareViewerWindow()
	setSleepInterrupt(w.redraw.arrived)
	return ebiten.RunGameWithOptions(w, &ebiten.RunGameOptions{InitUnfocused: true})
}

func (w *roundWindow) send() time.Time {
	w.mu.Lock()
	if w.frame == nil {
		w.frame = image.NewRGBA(image.Rect(0, 0, 320, 200))
	}
	w.dirty = true
	w.mu.Unlock()
	now := time.Now()
	w.frameArrived()
	return now
}

func (w *roundWindow) check() error {
	if !eventually(nativeWindowVisible) {
		return errors.New("看不到視窗")
	}
	w.send()
	<-w.drawn

	// 在同一次 Update 內改變視窗後，查詢結果必須是新的，不可沿用這一輪開頭的狀態。
	for i, size := range []image.Point{{700, 420}, {660, 500}, {640, 400}} {
		result := make(chan error, 1)
		w.inUpdate <- func() {
			focused, monitor := ebiten.IsFocused(), ebiten.Monitor()
			ebiten.SetWindowSize(size.X, size.Y)
			if got := image.Pt(ebiten.WindowSize()); got != size {
				result <- fmt.Errorf("改為 %v 後立即查詢得到 %v", size, got)
				return
			}
			if ebiten.IsFocused() != focused || ebiten.Monitor() != monitor {
				result <- errors.New("每輪取得的焦點或螢幕與逐項查詢不同")
				return
			}
			result <- nil
		}
		if err := <-result; err != nil {
			return err
		}
		// 沒有新影格時也要以新的尺寸重畫。
		if !eventually(func() bool {
			done := make(chan bool, 1)
			w.inUpdate <- func() {
				scale := ebiten.Monitor().DeviceScaleFactor()
				done <- w.redraw.size == image.Pt(int(float64(size.X)*scale), int(float64(size.Y)*scale))
			}
			return <-done
		}) {
			return fmt.Errorf("第 %d 次改變尺寸後沒有重畫", i+1)
		}
	}

	// 視窗沒有焦點時引擎每輪會休眠，新影格必須提早結束休眠。
	time.Sleep(redrawSettle)
	var all []time.Duration
	for range 80 {
		time.Sleep(50*time.Millisecond + time.Duration(rand.IntN(17000))*time.Microsecond)
		for len(w.drawn) > 0 {
			<-w.drawn
		}
		start := w.send()
		select {
		case at := <-w.drawn:
			all = append(all, at.Sub(start))
		case <-time.After(3 * time.Second):
			return errors.New("沒有繪製新影格")
		}
	}
	slices.Sort(all)
	fmt.Printf("新影格到繪製：中位 %v，最久 %v\n", all[len(all)/2], all[len(all)-1])
	if all[len(all)/2] > 5*time.Millisecond {
		return errors.New("新影格沒有立即繪製")
	}
	return nil
}
