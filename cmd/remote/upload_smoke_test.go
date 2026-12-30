//go:build darwin && cgo

package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"math/rand/v2"
	"os"
	"os/exec"
	"runtime"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

// 只上傳變動的列之後，貼圖必須與影格逐位元組相同。貼圖只能在引擎執行時讀回，因此開啟實際視窗。
func TestPartialUploadMatchesFrame(t *testing.T) {
	if os.Getenv("YOURDESK_WINDOW_SMOKE") != "1" {
		t.Skip("設定 YOURDESK_WINDOW_SMOKE=1 開啟實際視窗，讀回貼圖比對")
	}
	helper := exec.Command(os.Args[0])
	helper.Env = append(os.Environ(), "YOURDESK_UPLOAD_HELPER=1")
	out, err := helper.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)
}

type uploadWindow struct {
	game  *game
	err   error
	draws int
	held  uint64 // 使用大尺寸之前的記憶體。
}

func (w *uploadWindow) Update() error              { return w.err }
func (w *uploadWindow) Layout(int, int) (int, int) { return 320, 200 }
func (w *uploadWindow) Draw(screen *ebiten.Image) {
	if w.err != nil {
		return
	}
	// 引擎在每張畫面結束時才收回上傳緩衝。
	switch w.draws++; w.draws {
	case 1:
		w.err = w.compare()
	case 2:
		w.show(screen, 320, 200)
	case 4:
		w.held = heldMemory()
	case 5, 6, 7:
		w.show(screen, 2560, 1440)
	case 8, 9, 10:
		w.show(screen, 320, 200)
	case 13:
		if w.err = ebiten.Termination; heldMemory() > w.held+2<<20 {
			w.err = fmt.Errorf("改回小尺寸後仍保留大緩衝：%d KB，原本 %d KB", heldMemory()>>10, w.held>>10)
		}
	}
}

// show 上傳後立即繪製；沒有繪製時引擎不會送出，緩衝也不會收回。
func (w *uploadWindow) show(screen *ebiten.Image, width, height int) {
	w.game.frame = image.NewRGBA(image.Rect(0, 0, width, height))
	w.game.uploadFrame(w.game.frame)
	screen.DrawImage(w.game.texture, nil)
}

func heldMemory() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func (w *uploadWindow) compare() error {
	g, random := w.game, rand.New(rand.NewPCG(3, 4))
	partial := 0
	for step := range 400 {
		// 大多數影格沿用尺寸，偶爾改變。
		bounds := image.Rect(0, 0, 320, 200)
		if g.frame != nil {
			bounds = g.frame.Rect
		}
		if random.IntN(20) == 0 {
			bounds = image.Rect(0, 0, 100+random.IntN(400), 60+random.IntN(400))
		}
		var changed changedRows
		if random.IntN(4) == 0 { // 原地覆寫的小區塊，部分可能超出影格。
			patch := image.NewRGBA(image.Rect(0, 0, 1+random.IntN(50), 1+random.IntN(50)))
			fillRandom(random, patch.Pix)
			g.frame, changed = replaceDecodedFrame(g.frame, patch, bounds, random.IntN(bounds.Dx()), random.IntN(bounds.Dy()), false)
		} else { // 內容只有幾列不同的整張影格。
			next := image.NewRGBA(bounds)
			if g.frame != nil && g.frame.Rect == bounds {
				copy(next.Pix, g.frame.Pix)
			}
			for range random.IntN(4) {
				y := random.IntN(bounds.Dy())
				fillRandom(random, next.Pix[y*next.Stride:][:next.Stride])
			}
			g.frame, changed = replaceDecodedFrame(g.frame, next, bounds, 0, 0, false)
		}
		g.changed |= changed
		if random.IntN(3) == 0 {
			continue // 來不及繪製，變動須累積到下一次。
		}
		shown := g.frame
		if random.IntN(8) == 0 { // 補幀或超解析度的輸出。
			shown = image.NewRGBA(bounds)
			fillRandom(random, shown.Pix)
		}
		if shown == g.frame && g.textureFollows && g.texture.Bounds() == bounds && g.changed != 0 {
			partial++
		}
		g.uploadFrame(shown)
		got := make([]byte, len(shown.Pix))
		g.texture.ReadPixels(got)
		if !bytes.Equal(got, shown.Pix) {
			return fmt.Errorf("第 %d 步：貼圖與影格不同", step)
		}
	}
	if partial < 50 {
		return fmt.Errorf("只上傳部分列的次數太少：%d", partial)
	}
	fmt.Println("只上傳部分列的次數：", partial)
	return nil
}

func fillRandom(random *rand.Rand, pix []byte) {
	for i := range pix {
		pix[i] = byte(random.Uint32())
		if i%4 == 3 {
			pix[i] = 255
		}
	}
}

func runUploadWindow() error {
	ebiten.SetWindowTitle("YourDesk 上傳測試")
	ebiten.SetRunnableOnUnfocused(true)
	ebiten.SetWindowSize(320, 200)
	w := &uploadWindow{game: &game{}}
	err := ebiten.RunGameWithOptions(w, &ebiten.RunGameOptions{InitUnfocused: true})
	if errors.Is(err, ebiten.Termination) {
		return nil
	}
	return err
}
