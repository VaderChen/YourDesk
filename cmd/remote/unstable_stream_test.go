//go:build darwin && cgo

package main

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"math/rand/v2"
	"os"
	"strconv"
	"testing"
	"time"

	"yourdesk/internal/framepool"
	"yourdesk/internal/nativeframe"
	"yourdesk/internal/p2p"
	"yourdesk/internal/video"
)

// 同一串影格分別送進由 CPU 更新像素與保留解碼器緩衝的兩種接收方式，以及每張另外轉換一整張像素的對照組；
// 期間隨機遺失影格、改變解析度、切換格式，並穿插需要 CPU 像素的操作。三者的畫面必須逐位元組相同；
// 由 CPU 更新時，只上傳回報的變動範圍，貼圖也必須與畫面相同。
// YOURDESK_SOAK_SECONDS 可延長時間，YOURDESK_SOAK_SEED 指定亂數種子。
func TestUnstableStreamKeepsPictureCorrect(t *testing.T) {
	seed, _ := strconv.ParseUint(os.Getenv("YOURDESK_SOAK_SEED"), 10, 64)
	seconds, _ := strconv.Atoi(os.Getenv("YOURDESK_SOAK_SECONDS"))
	random := rand.New(rand.NewPCG(seed, 9))
	defer framepool.Drain()

	var decoders [3]*frameDecoder
	for i := range decoders {
		jpegDecoder, _ := video.NewJPEGDecoder(false)
		decoders[i] = newFrameDecoder(context.Background(), &game{}, jpegDecoder, func() {})
		defer decoders[i].close()
	}
	decoders[1].video = new(video.DecodeSession)
	actual, expected, holding := decoders[0].game, decoders[1].game, decoders[2].game
	actual.surfacesFailed = true

	encoders := map[video.Codec]video.IntraEncoder{}
	for _, codec := range []video.Codec{video.CodecHardwareHEVC, video.CodecHardwareH264} {
		encoder, err := video.NewIntraEncoder(codec)
		if err != nil {
			t.Skipf("沒有 %s 硬體編碼：%v", codec, err)
		}
		defer encoder.Close()
		encoder.(video.GOPEncoder).SetKeyframeInterval(30)
		encoders[codec] = encoder
	}

	sizes := []image.Point{{640, 360}, {642, 366}, {1280, 720}}
	size, codec := sizes[0], video.CodecHardwareHEVC
	source, texture := image.NewRGBA(image.Rectangle{Max: size}), []byte(nil)
	var sequence uint64
	restart := true
	var shown, dropped, skipped, partial, held, converted, worst int
	deadline := time.Now().Add(time.Duration(seconds) * time.Second)
	for step := 0; step < 400 || time.Now().Before(deadline); step++ {
		if random.IntN(60) == 0 {
			size, restart = sizes[random.IntN(len(sizes))], true
			source = image.NewRGBA(image.Rectangle{Max: size})
		}
		if random.IntN(40) == 0 {
			codec, restart = []video.Codec{video.CodecHardwareHEVC, video.CodecHardwareH264, ""}[random.IntN(3)], true
		}
		for range random.IntN(3) { // 有時完全沒有變化。
			drawBlock(random, source)
		}
		restart = restart || decoders[0].recovery.pending()
		frame := p2p.Frame{Width: uint32(size.X), Height: uint32(size.Y), Keyframe: true}
		if codec == "" {
			var data bytes.Buffer
			if err := jpeg.Encode(&data, source, &jpeg.Options{Quality: 95}); err != nil {
				t.Fatal(err)
			}
			frame.JPEG = data.Bytes()
		} else {
			if restart && !encoders[codec].(video.KeyframeEncoder).RequestKeyframe() {
				t.Fatal("編碼器沒有接受完整影格的要求")
			}
			data, err := encoders[codec].Encode(source, 90)
			if err != nil {
				t.Fatal(err)
			}
			wire := video.WireForCodec(codec)
			frame.Codec, frame.JPEG = byte(wire), data
			if frame.Keyframe, err = video.IsKeyframe(wire, data); err != nil {
				t.Fatal(err)
			}
		}
		restart = false
		sequence++
		frame.Sequence = sequence
		if random.IntN(12) == 0 { // 網路遺失；下一張必須等到完整影格。
			dropped++
			continue
		}
		for _, d := range decoders {
			d.decode(receivedFrame{Frame: frame, recoveryEpoch: d.recovery.epoch()})
		}
		if pending := decoders[0].recovery.pending(); pending != decoders[1].recovery.pending() || pending != decoders[2].recovery.pending() {
			t.Fatalf("第 %d 步：是否需要補送的判斷不同", step)
		}
		if actual.frame == nil {
			continue
		}
		if actual.frame.Rect != expected.frame.Rect || !bytes.Equal(actual.frame.Pix, expected.frame.Pix) {
			t.Fatalf("第 %d 步：畫面與對照組不同", step)
		}
		if actual.dirty != expected.dirty || expected.dirty && !holding.dirty {
			t.Fatalf("第 %d 步：是否重畫的判斷不同", step)
		}
		if holding.picture != nil && holding.frame != nil {
			t.Fatalf("第 %d 步：同時保留解碼器的緩衝與 CPU 像素", step)
		}
		if holding.picture != nil {
			held++
		}
		if random.IntN(5) == 0 { // 截圖等需要 CPU 像素的操作，之後的影格須能接續。
			if holding.picture != nil {
				converted++
			}
			if holding.pixels(); holding.picture != nil {
				t.Fatalf("第 %d 步：轉換後仍保留解碼器的緩衝", step)
			}
		}
		latest := image.Image(holding.frame)
		if holding.picture != nil {
			latest = nativeframe.Pixels(holding.picture)
		}
		if got := latest.(*image.RGBA); holding.frameSize() != expected.frame.Rect.Size() || !bytes.Equal(got.Pix[:len(expected.frame.Pix)], expected.frame.Pix) {
			t.Fatalf("第 %d 步：保留解碼器的緩衝時，畫面與對照組不同", step)
		}
		if decoders[0].recovery.pending() {
			skipped++
			continue
		}
		shown++
		worst = max(worst, meanDifference(actual.frame, source))
		if random.IntN(3) == 0 {
			continue // 來不及繪製，變動須累積。
		}
		height, stride := actual.frame.Rect.Dy(), actual.frame.Stride
		changed := actual.changed
		if len(texture) != len(actual.frame.Pix) {
			texture, changed = make([]byte, len(actual.frame.Pix)), allRows(height)
		}
		if changed != 0 && changed != allRows(height) {
			partial++
		}
		changed.each(height, func(y0, y1 int) { copy(texture[y0*stride:y1*stride], actual.frame.Pix[y0*stride:]) })
		if !bytes.Equal(texture, actual.frame.Pix) {
			t.Fatalf("第 %d 步：只上傳變動範圍後，貼圖與畫面不同", step)
		}
		for _, g := range []*game{actual, expected, holding} {
			g.changed, g.dirty = 0, false
		}
	}
	t.Logf("顯示 %d 張、遺失 %d 張、等待完整影格 %d 張、局部上傳 %d 次、保留緩衝 %d 張、轉換 %d 次，與來源的平均差最高 %d", shown, dropped, skipped, partial, held, converted, worst)
	if shown < 200 || dropped < 10 || partial < 30 || held < 100 || converted < 20 {
		t.Fatal("測試沒有涵蓋預期的情況")
	}
	if worst > 12 {
		t.Fatal("遺失後畫面沒有正確恢復")
	}
}

func drawBlock(random *rand.Rand, img *image.RGBA) {
	w, h := 8+random.IntN(200), 8+random.IntN(120)
	x, y := random.IntN(img.Rect.Dx()-w), random.IntN(img.Rect.Dy()-h)
	r, g, b := byte(random.Uint32()), byte(random.Uint32()), byte(random.Uint32())
	for row := y; row < y+h; row++ {
		for p := row*img.Stride + x*4; p < row*img.Stride+(x+w)*4; p += 4 {
			img.Pix[p], img.Pix[p+1], img.Pix[p+2], img.Pix[p+3] = r, g, b, 255
		}
	}
}

func meanDifference(a, b *image.RGBA) int {
	if a.Rect != b.Rect {
		return 255
	}
	total := 0
	for i := range a.Pix {
		if i%4 != 3 {
			total += max(int(a.Pix[i])-int(b.Pix[i]), int(b.Pix[i])-int(a.Pix[i]))
		}
	}
	return total / (len(a.Pix) / 4 * 3)
}
