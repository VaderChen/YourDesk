//go:build darwin && cgo

package clipboard

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/image/tiff"
)

// 使用具名剪貼簿，不讀取也不改變使用者的剪貼簿。
func namedPasteboard(t *testing.T) string {
	t.Helper()
	name := fmt.Sprintf("yourdesk-test-%d-%d", os.Getpid(), rand.Uint64())
	usePasteboard(name)
	t.Cleanup(func() { usePasteboard("") })
	return name
}

func pasteboardScript(t *testing.T, script string, arguments ...string) string {
	t.Helper()
	command := exec.Command("osascript", append([]string{"-l", "JavaScript", "-e", `ObjC.import("AppKit"); function run(a) { const board = $.NSPasteboard.pasteboardWithName(a[0]); ` + script + ` }`}, arguments...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("剪貼簿輔助指令失敗：%v %s", err, output)
	}
	return strings.TrimSpace(string(output))
}

func testImage(t *testing.T, width, height int, alpha bool) (*image.NRGBA, []byte) {
	t.Helper()
	random := rand.New(rand.NewPCG(1, 2))
	picture := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			c := color.NRGBA{uint8(x), uint8(y), uint8(random.IntN(256)), 255}
			if alpha && x < width/2 {
				c.A = uint8(y * 255 / height / 51 * 51)
			}
			picture.SetNRGBA(x, y, c)
		}
	}
	var data bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&data, picture); err != nil {
		t.Fatal(err)
	}
	return picture, data.Bytes()
}

// 預乘透明度的來回轉換容許小誤差；其餘像素必須完全相同。
func samePicture(t *testing.T, want, got image.Image) {
	t.Helper()
	if want.Bounds().Size() != got.Bounds().Size() {
		t.Fatalf("尺寸由 %v 變成 %v", want.Bounds(), got.Bounds())
	}
	convert := func(source image.Image) *image.RGBA {
		out := image.NewRGBA(image.Rectangle{Max: source.Bounds().Size()})
		draw.Draw(out, out.Bounds(), source, source.Bounds().Min, draw.Src)
		return out
	}
	a, b := convert(want), convert(got)
	for i := range a.Pix {
		if difference := int(a.Pix[i]) - int(b.Pix[i]); difference < -2 || difference > 2 || difference != 0 && a.Pix[i|3] == 255 {
			t.Fatalf("第 %d 個位元組由 %d 變成 %d", i, a.Pix[i], b.Pix[i])
		}
	}
}

func TestImageReachesPasteboardAsPNGAndTIFF(t *testing.T) {
	name := namedPasteboard(t)
	for _, alpha := range []bool{false, true} {
		picture, data := testImage(t, 400, 300, alpha)
		if err := writeContent(content{Kind: "image", Data: data}); err != nil {
			t.Fatal(err)
		}
		value, err := readContent()
		if err != nil || value.Kind != "image" || !bytes.Equal(value.Data, data) {
			t.Fatalf("讀回的 PNG 不是原內容：%v %s %d", err, value.Kind, len(value.Data))
		}
		// 有些程式只看剪貼簿項目宣告的 TIFF。
		file := filepath.Join(t.TempDir(), "board.tiff")
		if got := pasteboardScript(t, `const item = board.pasteboardItems.objectAtIndex(0); return item.dataForType("public.tiff").writeToFileAtomically(a[1], true) + " " + board.pasteboardItems.count;`, name, file); got != "true 1" {
			t.Fatalf("剪貼簿項目沒有 TIFF：%s", got)
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := tiff.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		samePicture(t, picture, decoded)
	}
}

func TestTIFFOnlyPasteboardIsReadAsPNG(t *testing.T) {
	name := namedPasteboard(t)
	for _, alpha := range []bool{false, true} {
		picture, data := testImage(t, 400, 300, alpha)
		file := filepath.Join(t.TempDir(), "source.png")
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		pasteboardScript(t, `board.clearContents; return board.setDataForType($.NSBitmapImageRep.imageRepWithData($.NSData.dataWithContentsOfFile(a[1])).TIFFRepresentation, "public.tiff");`, name, file)
		value, err := readContent()
		if err != nil || value.Kind != "image" {
			t.Fatalf("無法讀取只有 TIFF 的圖片：%v %q", err, value.Kind)
		}
		decoded, err := png.Decode(bytes.NewReader(value.Data))
		if err != nil {
			t.Fatal(err)
		}
		samePicture(t, picture, decoded)
	}
}

func TestPasteboardTextRoundTrip(t *testing.T) {
	namedPasteboard(t)
	for _, text := range []string{"", "文字", strings.Repeat("長", MaxTextBytes/3)} {
		if err := writeContent(content{Kind: "text", Data: []byte(text)}); err != nil {
			t.Fatal(err)
		}
		value, err := readContent()
		if err != nil || value.Kind != "text" || string(value.Data) != text {
			t.Fatalf("文字讀回不同：%v %q %d", err, value.Kind, len(value.Data))
		}
	}
	if err := writeContent(content{Kind: "image", Data: []byte("不是圖片")}); err == nil {
		t.Fatal("無法解碼的圖片仍寫入剪貼簿")
	}
}

func residentMiB(t *testing.T) int {
	t.Helper()
	output, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())).Output()
	if err != nil {
		t.Fatal(err)
	}
	size, err := strconv.Atoi(strings.TrimSpace(string(output)))
	if err != nil {
		t.Fatal(err)
	}
	return size / 1024
}

// 每張圖片的緩衝區都要歸還系統；過去每收到一張就多留一份未壓縮的內容。
func TestRepeatedImagesDoNotAccumulateMemory(t *testing.T) {
	name := namedPasteboard(t)
	_, data := testImage(t, 2400, 1600, false)
	publish := func(count int) {
		for range count {
			if err := writeContent(content{Kind: "image", Data: data}); err != nil {
				t.Fatal(err)
			}
		}
	}
	file := filepath.Join(t.TempDir(), "source.png")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	publish(3)
	before := residentMiB(t)
	publish(20)
	after := residentMiB(t)
	t.Logf("連續寫入 20 張：%d → %d MiB", before, after)
	if after-before > 60 { // 未壓縮的內容每張約 11 MiB。
		t.Errorf("連續寫入圖片後記憶體由 %d 增為 %d MiB", before, after)
	}
	pasteboardScript(t, `board.clearContents; return board.setDataForType($.NSBitmapImageRep.imageRepWithData($.NSData.dataWithContentsOfFile(a[1])).TIFFRepresentation, "public.tiff");`, name, file)
	convert := func(count int) {
		for range count {
			if value, err := readContent(); err != nil || value.Kind != "image" {
				t.Fatalf("讀取圖片失敗：%v %q", err, value.Kind)
			}
		}
	}
	convert(3)
	before = residentMiB(t)
	convert(20)
	after = residentMiB(t)
	t.Logf("連續轉換 20 張：%d → %d MiB", before, after)
	if after-before > 60 {
		t.Errorf("連續讀取圖片後記憶體由 %d 增為 %d MiB", before, after)
	}
}

// 經過真正的連線連續複製多張圖片：內容完整送達，且不隨張數增加記憶體。
func TestImagesCrossConnectionWithoutAccumulating(t *testing.T) {
	namedPasteboard(t)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	host, viewer := loopbackPeers(t, ctx)
	source := &modelBoard{}
	source.copy("連線前的內容")
	sender, receiver := newSync(source), newSync(systemBoard{})
	receiver.viewer = true
	var workers sync.WaitGroup
	workers.Go(func() { sender.run(ctx, host) })
	workers.Go(func() { receiver.run(ctx, viewer) })
	defer func() { cancel(); workers.Wait() }()
	for !sender.newChannelReady() || !receiver.newChannelReady() {
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(20 * time.Millisecond)
	}
	const warm, count = 3, 12
	var before int
	var slowest time.Duration
	for i := range count {
		_, data := testImage(t, 1600+i, 1200, false)
		source.set(content{Kind: "image", Data: data}, nil)
		started := time.Now()
		revision := nativeRevision()
		for nativeRevision() == revision {
			if ctx.Err() != nil {
				t.Fatalf("第 %d 張圖片沒有送達", i+1)
			}
			time.Sleep(5 * time.Millisecond)
		}
		slowest = max(slowest, time.Since(started))
		receiver.nativeMu.Lock() // 清空時序號就已改變；等這次寫入完成。
		receiver.nativeMu.Unlock()
		if value, err := readContent(); err != nil || value.Kind != "image" || !bytes.Equal(value.Data, data) {
			t.Fatalf("第 %d 張圖片內容不同：%v %q %d", i+1, err, value.Kind, len(value.Data))
		}
		if i == warm-1 {
			before = residentMiB(t)
		}
	}
	after := residentMiB(t)
	t.Logf("傳送 %d 張圖片：%d → %d MiB，最慢 %v", count, before, after, slowest.Round(time.Millisecond))
	if after-before > 50 {
		t.Errorf("連續傳送圖片後記憶體由 %d 增為 %d MiB", before, after)
	}
}
