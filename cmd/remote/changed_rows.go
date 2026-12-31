package main

import (
	"bytes"
	"image"
	"math/bits"

	"github.com/hajimehoshi/ebiten/v2"
)

// uploadBands 是一張影格最多分成幾段上傳。引擎的上傳緩衝池只留 31 塊，並以「夠大就用」挑選；
// 每段大小必須相同（最後一段可較小），否則用不到的緩衝會不斷累積，4K 時可達約 200 MB。
// 兩張影格的段數不超過池的上限。
const uploadBands = 15

// uploadBuffers 是上述緩衝池最多保留的塊數。
const uploadBuffers = 31

// GPU 貼圖以小方塊儲存，每段的邊界須對齊，否則寫入時要多花約一成的指令。
const bandAlign = 32

// changedRows 以位元記錄有變動的段。桌面通常只有一小部分改變，
// 只上傳這些列可省下大部分的 GPU 上傳；每張 1080p 影格約 8 MB。
type changedRows uint64

func bandRows(height int) int {
	rows := (height + uploadBands - 1) / uploadBands
	return max(1, (rows+bandAlign-1)/bandAlign) * bandAlign
}

func allRows(height int) changedRows {
	return 1<<((height+bandRows(height)-1)/bandRows(height)) - 1
}

// changedRange 回傳涵蓋第 y0 到 y1-1 列的段。
func changedRange(y0, y1, height int) changedRows {
	y0, y1 = max(y0, 0), min(y1, height)
	if y0 >= y1 {
		return 0
	}
	rows := bandRows(height)
	return 1<<((y1-1)/rows+1) - 1<<(y0/rows)
}

// compareRows 比較尺寸相同且像素緊密排列的兩張影格。
func compareRows(a, b *image.RGBA) (changed changedRows) {
	height := b.Bounds().Dy()
	rows := bandRows(height)
	for i, y := 0, 0; y < height; i, y = i+1, y+rows {
		end := min(y+rows, height)
		if !bytes.Equal(a.Pix[y*a.Stride:end*a.Stride], b.Pix[y*b.Stride:end*b.Stride]) {
			changed |= 1 << i
		}
	}
	return changed
}

// each 依序回傳各段的上傳範圍 [y0, y1)。
func (r changedRows) each(height int, yield func(y0, y1 int)) {
	rows := bandRows(height)
	for r &= allRows(height); r != 0; r &= r - 1 {
		y0 := bits.TrailingZeros64(uint64(r)) * rows
		yield(y0, min(y0+rows, height))
	}
}

// newLargeImage 建立與畫面差不多大的影像，不併入引擎的圖集。圖集只會變大，改回較小的解析度後不會縮小；
// 邊長又必須是 2 的次方，5K 的影像會占用一倍以上的記憶體。
func newLargeImage(width, height int) *ebiten.Image {
	return ebiten.NewImageWithOptions(image.Rect(0, 0, width, height), &ebiten.NewImageOptions{Unmanaged: true})
}

// uploadFrame 將影格上傳到 g.texture，呼叫端須持有 g.mu。只有貼圖仍是同一路影格的舊內容時，才能只上傳變動的列；
// 補幀與超解析度的輸出、尺寸改變，以及沒有記錄變動範圍時都上傳整張。
func (g *game) uploadFrame(frame *image.RGBA) {
	size := frame.Bounds().Size()
	g.prepareTexture(frame.Bounds())
	changed, follows := g.changed, frame == g.frame
	if !follows || !g.textureFollows || changed == 0 {
		changed = allRows(size.Y)
	}
	changed.each(size.Y, func(y0, y1 int) {
		g.texture.SubImage(image.Rect(0, y0, size.X, y1)).(*ebiten.Image).WritePixels(frame.Pix[y0*frame.Stride : y1*frame.Stride])
	})
	g.changed, g.textureFollows = 0, follows
}

// prepareTexture 在影格的尺寸改變時重新建立 g.texture。
func (g *game) prepareTexture(bounds image.Rectangle) {
	if g.texture != nil && g.texture.Bounds() == bounds {
		return
	}
	resized := g.texture != nil
	if resized {
		g.texture.Dispose()
	}
	g.texture = newLargeImage(bounds.Dx(), bounds.Dy())
	g.textureFollows = false
	if resized {
		dropUploadBuffers()
	}
}

// dropUploadBuffers 清空引擎的上傳緩衝池。緩衝以「夠大就用」挑選，改成較小的解析度後，
// 舊的大緩衝會一直被重用，每塊可達數 MB，而引擎沒有提供清空的方法。因此對一張暫用的小影像
// 先取走全部的舊緩衝，再配置更多極小的緩衝；最後一次寫入涵蓋前面所有的寫入，
// 引擎隨即依序收回，後者便把前者擠出。暫用的影像立即捨棄，不會送往 GPU。
func dropUploadBuffers() {
	// 引擎擠出時只移動切片，舊緩衝仍留在底層陣列；多收回兩輪，陣列必定已重新配置。
	const rows = 4 * uploadBuffers
	const width = 2 // 單一像素的寫入不經過緩衝池。
	scratch := ebiten.NewImageWithOptions(image.Rect(0, 0, width, rows), &ebiten.NewImageOptions{Unmanaged: true})
	defer scratch.Dispose()
	pixels := make([]byte, 4*width*rows)
	for y := range rows {
		scratch.SubImage(image.Rect(0, y, width, y+1)).(*ebiten.Image).WritePixels(pixels[:4*width])
	}
	scratch.WritePixels(pixels)
}
