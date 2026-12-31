//go:build darwin && cgo

package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math/rand/v2"
	"os"
	"os/exec"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"yourdesk/internal/nativeframe"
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
	lent  atomic.Int32

	lending        int
	texture, shown *ebiten.Image
	busy           [2]*ebiten.Image
	white, black   *image.RGBA
}

func (w *uploadWindow) Update() error              { return w.err }
func (w *uploadWindow) Layout(int, int) (int, int) { return 320, 200 }
func (w *uploadWindow) Draw(screen *ebiten.Image) {
	if w.err != nil {
		return
	}
	if w.draws == 1 && w.lending < 24 {
		w.err = w.lendSurface(screen, w.lending)
		if w.lending++; w.lending == 24 {
			w.texture.Dispose()
			w.shown.Dispose()
			w.busy[0].Dispose()
			w.busy[1].Dispose()
			w.texture, w.shown, w.busy, w.white, w.black = nil, nil, [2]*ebiten.Image{}, nil, nil
		}
		return
	}
	// 引擎在每張畫面結束時才收回上傳緩衝。
	switch w.draws++; w.draws {
	case 1:
		if w.err = w.compare(); w.err == nil {
			w.err = scalingImagesFit()
		}
		if w.err == nil {
			w.err = surfacesMatchPictures()
		}
	case 2:
		w.show(screen, 320, 200)
	case 4:
		w.held = heldMemory()
	case 5, 6, 7:
		w.show(screen, 2560, 1440)
	case 8, 9, 10:
		w.show(screen, 320, 200)
	case 13:
		if left := w.lent.Load(); left != 0 {
			w.err = fmt.Errorf("GPU 讀完後仍有 %d 塊系統緩衝沒有歸還", left)
			return
		}
		if w.err = ebiten.Termination; heldMemory() > w.held+2<<20 {
			w.err = fmt.Errorf("改回小尺寸後仍保留大緩衝：%d KB，原本 %d KB", heldMemory()>>10, w.held>>10)
		}
	}
}

// scalingImagesFit 確認縮小與增強用的中間影像只占用實際需要的大小。併入引擎的圖集時，邊長會放大到 2 的次方。
func scalingImagesFit() error {
	scaler, err := newImageScaler()
	if err != nil {
		return err
	}
	defer scaler.Close()
	enhancer, err := newFSRScaler()
	if err != nil {
		return err
	}
	defer enhancer.Close()
	used := func() int64 {
		var info ebiten.DebugInfo
		ebiten.ReadDebugInfo(&info)
		return info.TotalGPUImageMemoryUsageInBytes
	}
	src := newLargeImage(5120, 2880)
	defer src.Dispose()
	src.Fill(color.White) // 第一次繪製時才配置。
	for _, c := range []struct {
		name   string
		scale  func() *ebiten.Image
		pixels int64
	}{
		{"縮小", func() *ebiten.Image { return scaler.Scale(src, 2560, 1440, true) }, 2560*2880 + 2560*1440},
		{"增強", func() *ebiten.Image {
			enhancer.requested, enhancer.changed = [2]int{5200, 2900}, time.Now().Add(-time.Second)
			return enhancer.Scale(src, 5200, 2900, true)
		}, 2 * 5200 * 2900},
	} {
		before := used()
		if out := c.scale(); out == src {
			return fmt.Errorf("%s：沒有使用中間影像", c.name)
		}
		if got, want := used()-before, 4*c.pixels; got < want || got > want*102/100 {
			return fmt.Errorf("%s的中間影像占用 %d KB，只需要 %d KB", c.name, got>>10, want>>10)
		}
	}
	return nil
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

// surfacesMatchPictures 交錯使用 GPU 直接讀取與 CPU 像素，貼圖都必須與來源逐位元組相同。
func surfacesMatchPictures() error {
	g, random := &game{}, rand.New(rand.NewPCG(5, 8))
	defer g.dropPicture()
	want := image.NewRGBA(image.Rect(0, 0, 320, 200))
	direct, converted := 0, 0
	for step := range 300 {
		if step == 0 || random.IntN(20) == 0 {
			want = image.NewRGBA(image.Rect(0, 0, 100+random.IntN(400), 60+random.IntN(400)))
			fillRandom(random, want.Pix)
		}
		if step == 0 || g.frameSize() != want.Rect.Size() || random.IntN(3) > 0 {
			y := random.IntN(want.Rect.Dy())
			fillRandom(random, want.Pix[y*want.Stride:][:want.Stride])
			picture, err := nativeframe.New(want.Rect.Dx(), want.Rect.Dy())
			if err != nil {
				return err
			}
			if err := picture.Write(want); err != nil {
				return err
			}
			if !g.holdPicture(picture) {
				return errors.New("沒有保留系統緩衝")
			}
			picture.Release()
		} else { // JPEG 區塊只更新 CPU 像素。
			patch := image.NewRGBA(image.Rect(0, 0, 1+random.IntN(50), 1+random.IntN(50)))
			fillRandom(random, patch.Pix)
			x, y := random.IntN(want.Rect.Dx()), random.IntN(want.Rect.Dy())
			draw.Draw(want, patch.Rect.Add(image.Pt(x, y)), patch, image.Point{}, draw.Src)
			var changed changedRows
			g.frame, changed = replaceDecodedFrame(g.pixels(), patch, want.Rect, x, y, false)
			g.changed |= changed
		}
		if random.IntN(4) == 0 {
			continue // 來不及繪製。
		}
		if random.IntN(4) == 0 {
			g.pixels() // 截圖。
		}
		if g.picture != nil {
			direct++
			if !g.uploadPicture() {
				return errors.New("GPU 無法直接讀取系統緩衝")
			}
		} else {
			converted++
			g.uploadFrame(g.frame)
		}
		got := make([]byte, len(want.Pix))
		g.texture.ReadPixels(got)
		if !bytes.Equal(got, want.Pix) {
			return fmt.Errorf("第 %d 步：貼圖與來源不同（直接讀取 %v）", step, g.picture != nil)
		}
	}
	if direct < 50 || converted < 50 {
		return fmt.Errorf("沒有涵蓋兩種路徑：%d、%d", direct, converted)
	}
	return nil
}

// lendSurface 模擬解碼器在緩衝歸還後立即寫入下一張影格；GPU 還在讀取時就歸還，貼圖會混入其他內容。
// 先讓 GPU 忙於其他繪製，並留到之後的畫面才讀回：讀回會等 GPU 完成，同一張畫面內看不出問題。
func (w *uploadWindow) lendSurface(screen *ebiten.Image, step int) error {
	const width, height = 3840, 2160
	fill := func(v byte) *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, width, height))
		for i := range img.Pix {
			if img.Pix[i] = v; i%4 == 3 {
				img.Pix[i] = 255
			}
		}
		return img
	}
	if step == 0 {
		w.texture, w.shown = newLargeImage(width, height), newLargeImage(width, height)
		w.busy = [2]*ebiten.Image{newLargeImage(width, height), newLargeImage(width, height)}
		w.white, w.black = fill(255), fill(0)
	}
	corner := image.Rect(0, 0, 2, 2)
	switch step % 3 {
	case 1: // GPU 還在忙；換下最後一塊緩衝，下一次寫入時會檢查能否歸還。
		w.texture.SubImage(corner).(*ebiten.Image).WritePixels(make([]byte, 16))
		screen.DrawImage(w.texture, nil)
		w.busy[0].SubImage(corner).(*ebiten.Image).WritePixels(make([]byte, 16))
		screen.DrawImage(w.busy[0], nil)
		return nil
	case 2:
		got := make([]byte, len(w.white.Pix))
		if w.shown.ReadPixels(got); !bytes.Equal(got, w.white.Pix) {
			return fmt.Errorf("第 %d 步：GPU 讀完前就歸還了緩衝", step)
		}
		w.shown.Clear()
		return nil
	}
	for range 60 {
		w.busy[0].DrawImage(w.busy[1], nil)
		w.busy[1].DrawImage(w.busy[0], nil)
	}
	const parts = 4
	black := w.black       // 歸還可能在 w 清除內容之後，且在其他執行緒。
	for n := range parts { // 每塊緩衝畫出一部分後就被下一塊換下。
		picture, err := nativeframe.New(width, height)
		if err != nil {
			return err
		}
		if err := picture.Write(w.white); err != nil {
			return err
		}
		w.lent.Add(1)
		if !w.texture.WriteSurface(picture.Surface(), func() {
			_ = picture.Write(black)
			picture.Release()
			w.lent.Add(-1)
		}) {
			return errors.New("GPU 無法直接讀取系統緩衝")
		}
		part := image.Rect(0, n*height/parts, width, (n+1)*height/parts)
		w.shown.SubImage(part).(*ebiten.Image).DrawImage(w.texture, nil)
	}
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
