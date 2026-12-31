//go:build darwin && cgo

package main

import (
	"errors"
	"fmt"
	"image"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"yourdesk/cmd/remote/internal/wakeup"
	"yourdesk/internal/clipboard"
	"yourdesk/internal/rawkey"
)

// 繪圖引擎必須在程序的主執行緒執行，因此由另一個測試程序開啟視窗。
func TestMain(m *testing.M) {
	if os.Getenv("YOURDESK_WAKE_HELPER") == "1" {
		if err := runWakeWindow(); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if os.Getenv("YOURDESK_UPLOAD_HELPER") == "1" {
		if err := runUploadWindow(); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if os.Getenv("YOURDESK_ROUND_HELPER") == "1" {
		if err := runRoundWindow(); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// 看不到視窗時不繪製；期間系統多次睡眠再喚醒，曾使引擎的主執行緒永久停住。
func TestViewerSurvivesRepeatedWakeWhileHidden(t *testing.T) {
	if os.Getenv("YOURDESK_WINDOW_SMOKE") != "1" {
		t.Skip("設定 YOURDESK_WINDOW_SMOKE=1 開啟實際視窗，檢查喚醒後是否停住")
	}
	helper := exec.Command(os.Args[0])
	helper.Env = append(os.Environ(), "YOURDESK_WAKE_HELPER=1")
	out, err := helper.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)
}

type wakeWindow struct {
	*game
	ticks atomic.Uint64
}

func (w *wakeWindow) Update() error {
	defer w.ticks.Add(1)
	return w.game.Update()
}

func runWakeWindow() error {
	scaler, err := newImageScaler()
	if err != nil {
		return err
	}
	w := &wakeWindow{game: &game{
		scaler: scaler, ml: newMLWorker(), clipboard: clipboard.NewViewer(),
		rawHeld: map[int]rawkey.Event{}, lastButtons: map[ebiten.MouseButton]bool{}, lastKeys: map[ebiten.Key]bool{},
	}}
	go func() {
		err := w.sleepAndWake()
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		os.Exit(0) // 引擎可能已停住，不等它結束。
	}()
	ebiten.SetWindowTitle("YourDesk 喚醒測試")
	ebiten.SetRunnableOnUnfocused(true)
	ebiten.SetScreenClearedEveryFrame(!skipsUnchangedFrames)
	ebiten.SetWindowSize(640, 400)
	ebiten.SetWindowFloating(true) // 不搶焦點，但不可被其他視窗遮住。
	nativePrepareViewerWindow()
	return ebiten.RunGameWithOptions(w, &ebiten.RunGameOptions{InitUnfocused: true})
}

func (w *wakeWindow) sleepAndWake() error {
	if err := w.showsNewFrame(); err != nil {
		return fmt.Errorf("開啟視窗：%w", err)
	}
	ebiten.MinimizeWindow()
	if !eventually(func() bool { return !nativeWindowVisible() }) {
		return errors.New("視窗沒有縮到 Dock")
	}
	for i := 1; i <= 3; i++ {
		wakeup.Post()
		time.Sleep(500 * time.Millisecond)
		before := w.ticks.Load()
		// 看不到視窗時每秒約 2 輪。
		if !eventually(func() bool { return w.ticks.Load() > before+3 }) {
			return fmt.Errorf("第 %d 次喚醒後程式停住", i)
		}
	}
	ebiten.RestoreWindow()
	if err := w.showsNewFrame(); err != nil {
		return fmt.Errorf("喚醒後還原視窗：%w", err)
	}
	return nil
}

// showsNewFrame 確認視窗看得到，且新影格真的上傳並繪製。
func (w *wakeWindow) showsNewFrame() error {
	if !eventually(nativeWindowVisible) {
		return errors.New("看不到視窗")
	}
	frame := image.NewRGBA(image.Rect(0, 0, 320, 200))
	for i := range frame.Pix {
		frame.Pix[i] = 0xa0
	}
	before := w.renderedFrames.Load()
	w.mu.Lock()
	w.frame, w.dirty = frame, true
	w.mu.Unlock()
	if !eventually(func() bool { return w.renderedFrames.Load() > before }) {
		return errors.New("沒有繪製新影格")
	}
	return nil
}

func eventually(done func() bool) bool {
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if done() {
			return true
		}
	}
	return false
}
