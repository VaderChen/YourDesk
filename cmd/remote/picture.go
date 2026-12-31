package main

import (
	"image"

	"yourdesk/internal/framepool"
)

// 解碼結果原本每張都由 CPU 與目前的影格比較，再把變動的列複製到上傳緩衝；4K 時每張要讀寫約 100 MB。
// 支援的平台改為保留解碼器的緩衝（game.picture），由 GPU 直接讀取；截圖、超解析度、補幀與 JPEG 區塊更新
// 需要 CPU 像素時才轉換。最新的影格只會在 picture 或 frame 其中之一。以下函式的呼叫端都須持有 g.mu。

// minSurfaceSize 是引擎影像的最小邊長；更小的影格與貼圖尺寸不同，不能直接採用。
const minSurfaceSize = 16

// hasFrame 回報是否收過影格。
func (g *game) hasFrame() bool { return g.picture != nil || g.frame != nil }

// frameSize 是最新影格的大小；沒有影格時為零。
func (g *game) frameSize() image.Point {
	switch {
	case g.picture != nil:
		return g.picture.Bounds().Size()
	case g.frame != nil:
		return g.frame.Bounds().Size()
	}
	return image.Point{}
}

// holdPicture 改以 picture 作為最新的影格；GPU 不能直接讀取，或之後仍需要 CPU 像素時傳回 false。
func (g *game) holdPicture(picture nativePicture) bool {
	if g.surfacesFailed || g.mlNeeded || viewerInterpolation.Load() {
		return false
	}
	if size := picture.Bounds().Size(); min(size.X, size.Y) < minSurfaceSize {
		return false // 不算失敗，恢復一般大小後仍直接採用。
	}
	held := shareSurface(picture)
	if held == nil {
		return false
	}
	g.dropPicture()
	if g.frame != nil {
		g.frame = nil
		framepool.Drain() // 之後不再需要整張像素；4K 時每張約 33 MB。
	}
	g.picture = held
	return true
}

func (g *game) dropPicture() {
	if g.picture != nil {
		g.picture.Release()
		g.picture = nil
	}
}

// mergePicture 以 picture 更新 CPU 像素；失敗時最新的影格不變。
func (g *game) mergePicture(picture nativePicture, bounds image.Rectangle) (changed changedRows, ok bool) {
	var frame *image.RGBA
	if frame, changed, ok = mergeNativeFrame(g.frame, picture, bounds); ok {
		g.dropPicture()
		g.frame = frame
	}
	return changed, ok
}

// pixels 傳回最新影格的 CPU 像素，必要時先轉換；沒有影格或無法讀取時為 nil，下一張影片影格會重新建立整張。
func (g *game) pixels() *image.RGBA {
	if picture := g.picture; picture != nil {
		changed, ok := g.mergePicture(picture, picture.Bounds())
		if !ok {
			g.dropPicture()
		}
		g.changed |= changed
	}
	return g.frame
}

// uploadPicture 讓 g.texture 直接採用 picture 的緩衝；失敗時之後都改用 CPU 像素。
func (g *game) uploadPicture() bool {
	g.prepareTexture(g.picture.Bounds())
	if !writeSurface(g.texture, g.picture) {
		g.surfacesFailed = true
		return false
	}
	g.changed, g.textureFollows = 0, false // 貼圖不再是 frame 的舊內容，改回 CPU 像素時須整張上傳。
	return true
}
