package desktop

import (
	"bytes"
	"hash/maphash"
	"image"
	"image/draw"
	"image/jpeg"

	"yourdesk/internal/nativeframe"
)

const DefaultTileSize = 128

type Patch struct {
	X, Y          int
	Width, Height int
	JPEG          []byte
	Keyframe      bool
}

type DeltaEncoder struct {
	TileSize      int
	Quality       int
	Encoder       JPEGEncoder
	CompareBytes  int // 偵測策略允許的前一畫面快照預算；0 使用完整雜湊。
	previousRGBA  *image.RGBA
	previous      []uint64
	hashes        []uint64
	changed       []bool
	width, height int
	refreshes     int  // 內容沒有變動時已補送的次數；有變動就重新計算。
	unchanged     bool // 最近一次編碼的內容與前一張相同。
}

// Release 在改用影片編碼時釋放前一畫面；之後第一次編碼會送出完整影格。
func (e *DeltaEncoder) Release() {
	e.previousRGBA, e.previous, e.hashes, e.changed = nil, nil, nil, nil
	e.width, e.height = 0, 0
}

type JPEGEncoder interface {
	Encode(image.Image, int) ([]byte, error)
}

// Encode returns only changed horizontal tile runs. When too much of the
// desktop changed, a single full-frame JPEG is cheaper and is used instead.
func (e *DeltaEncoder) Encode(src image.Image, forceKeyframe bool) ([]Patch, error) {
	return e.EncodeWithRefresh(src, forceKeyframe, false)
}

// Unchanged 表示最近一次編碼的內容與前一張相同，不受要求完整影格影響。
func (e *DeltaEncoder) Unchanged() bool { return e.unchanged }

// EncodeWithRefresh 在畫面不變且到達更新期限時補送一部分畫面：先逐排補完一輪，讓遺失的變動
// 儘快復原，之後每次只補一格，維持更新頻率而不持續重送整個畫面。
// 先比對整張來源，任何變動都照常傳送，完整關鍵幀仍依原排程重建基底。
func (e *DeltaEncoder) EncodeWithRefresh(src image.Image, forceKeyframe, refresh bool) ([]Patch, error) {
	src = nativeframe.Pixels(src)
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	tile := e.TileSize
	if tile <= 0 {
		tile = DefaultTileSize
	}
	cols := (w + tile - 1) / tile
	rows := (h + tile - 1) / tile
	// 保留工作切片，未變動的畫面不必每幀配置 tile metadata。
	// hashes 與 previous 分開，直到全部 JPEG 成功才交換基準。
	if len(e.hashes) != cols*rows {
		e.hashes = make([]uint64, cols*rows)
	} else {
		clear(e.hashes)
	}
	if len(e.changed) != cols*rows {
		e.changed = make([]bool, cols*rows)
	} else {
		clear(e.changed)
	}
	hashes, changed := e.hashes, e.changed
	count := 0
	reset := w != e.width || h != e.height || len(e.previous) != len(hashes)
	rgba, direct := src.(*image.RGBA)
	compare := direct && e.CompareBytes > 0 && int64(w)*int64(h)*4 <= int64(e.CompareBytes)
	if compare && (e.previousRGBA == nil || e.previousRGBA.Bounds().Size() != b.Size()) {
		reset = true
	}
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			r := image.Rect(x*tile, y*tile, min((x+1)*tile, w), min((y+1)*tile, h))
			sourceRegion := r.Add(b.Min)
			i := y*cols + x
			different := reset
			if compare {
				if !different {
					different = !equalRegion(rgba, e.previousRGBA, sourceRegion, r)
				}
			} else {
				hashes[i] = hashRegion(src, sourceRegion)
				different = reset || hashes[i] != e.previous[i]
			}
			if different {
				changed[i] = true
				count++
			}
		}
	}
	// 編碼全部成功後才提交基準；失敗重試不可漏掉尚未送出的區塊。
	commit := func(patches []Patch) {
		e.previous, e.hashes = hashes, e.previous
		e.width, e.height = w, h
		if compare {
			if e.previousRGBA == nil || e.previousRGBA.Bounds().Size() != b.Size() {
				e.previousRGBA = image.NewRGBA(image.Rect(0, 0, w, h))
			}
			// 未變的 tile 已逐位元組比對相同，只更新成功編碼的區域。
			for _, p := range patches {
				for y := p.Y; y < p.Y+p.Height; y++ {
					i := rgba.PixOffset(b.Min.X+p.X, b.Min.Y+y)
					j := e.previousRGBA.PixOffset(p.X, y)
					copy(e.previousRGBA.Pix[j:j+p.Width*4], rgba.Pix[i:i+p.Width*4])
				}
			}
		} else {
			e.previousRGBA = nil
		}
	}
	if e.unchanged = count == 0; !e.unchanged {
		e.refreshes = 0
	}
	if e.unchanged && !forceKeyframe {
		if !refresh || rows == 0 || cols == 0 {
			return nil, nil
		}
		region := image.Rect(0, e.refreshes*tile, w, min((e.refreshes+1)*tile, h))
		if e.refreshes >= rows {
			i := (e.refreshes - rows) % (rows * cols)
			x, y := i%cols, i/cols
			region = image.Rect(x*tile, y*tile, min((x+1)*tile, w), min((y+1)*tile, h))
		}
		patch, err := e.encodePatch(src, region, region == image.Rect(0, 0, w, h))
		if err != nil {
			return nil, err
		}
		e.refreshes++
		return []Patch{patch}, nil
	}
	if reset || forceKeyframe || count*100 >= len(changed)*35 {
		p, err := e.encodePatch(src, image.Rect(0, 0, w, h), true)
		patches := []Patch{p}
		if err == nil {
			commit(patches)
		}
		return patches, err
	}
	patches := make([]Patch, 0, count)
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; {
			if !changed[y*cols+x] {
				x++
				continue
			}
			start := x
			for x < cols && changed[y*cols+x] {
				x++
			}
			r := image.Rect(start*tile, y*tile, min(x*tile, w), min((y+1)*tile, h))
			p, err := e.encodePatch(src, r, false)
			if err != nil {
				return nil, err
			}
			patches = append(patches, p)
		}
	}
	commit(patches)
	return patches, nil
}

func (e *DeltaEncoder) encodePatch(src image.Image, r image.Rectangle, key bool) (Patch, error) {
	if e.Encoder == nil {
		return encodePatch(src, r, e.Quality, key)
	}
	region := patchImage(src, r)
	b, err := e.Encoder.Encode(region, e.Quality)
	return Patch{X: r.Min.X, Y: r.Min.Y, Width: r.Dx(), Height: r.Dy(), JPEG: b, Keyframe: key}, err
}

func encodePatch(src image.Image, r image.Rectangle, quality int, key bool) (Patch, error) {
	if quality < 1 {
		quality = 1
	}
	if quality > 100 {
		quality = 100
	}
	region := patchImage(src, r)
	var out bytes.Buffer
	err := jpeg.Encode(&out, region, &jpeg.Options{Quality: quality})
	return Patch{X: r.Min.X, Y: r.Min.Y, Width: r.Dx(), Height: r.Dy(), JPEG: out.Bytes(), Keyframe: key}, err
}

// 雜湊只在同一個 DeltaEncoder 的前後兩張之間比較，不需跨程序固定；
// maphash 使用硬體加速，逐位元組的 FNV 掃過整張畫面要多花十倍以上時間。
var tileSeed = maphash.MakeSeed()

func hashRegion(src image.Image, r image.Rectangle) uint64 {
	var h maphash.Hash
	h.SetSeed(tileSeed)
	if rgba, ok := src.(*image.RGBA); ok {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			i := rgba.PixOffset(r.Min.X, y)
			_, _ = h.Write(rgba.Pix[i : i+r.Dx()*4])
		}
		return h.Sum64()
	}
	var px [4]byte
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			rr, g, b, a := src.At(x, y).RGBA()
			px[0] = byte(rr >> 8)
			px[1] = byte(g >> 8)
			px[2] = byte(b >> 8)
			px[3] = byte(a >> 8)
			_, _ = h.Write(px[:])
		}
	}
	return h.Sum64()
}

// 只讀的零起點 view 保留來源 stride，編碼器須在 Encode 返回前消費像素。
func patchImage(src image.Image, r image.Rectangle) image.Image {
	region := r.Add(src.Bounds().Min)
	if rgba, ok := src.(*image.RGBA); ok {
		sub := rgba.SubImage(region).(*image.RGBA)
		sub.Rect = image.Rect(0, 0, r.Dx(), r.Dy())
		return sub
	}
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(out, out.Bounds(), src, region.Min, draw.Src)
	return out
}
func equalRegion(a, b *image.RGBA, ar, br image.Rectangle) bool {
	for y := 0; y < ar.Dy(); y++ {
		i, j := a.PixOffset(ar.Min.X, ar.Min.Y+y), b.PixOffset(br.Min.X, br.Min.Y+y)
		if !bytes.Equal(a.Pix[i:i+ar.Dx()*4], b.Pix[j:j+br.Dx()*4]) {
			return false
		}
	}
	return true
}
