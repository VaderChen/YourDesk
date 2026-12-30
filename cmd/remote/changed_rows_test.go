package main

import (
	"image"
	"math/rand/v2"
	"slices"
	"testing"
)

var uploadHeights = []int{1, 2, 14, 15, 16, 31, 720, 800, 1080, 1964, 2160, 2880, 8192}

// 每一列只要內容不同就必須在上傳範圍內。
func TestChangedRowsCoverEveryDifference(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for _, height := range uploadHeights {
		for range 40 {
			before := image.NewRGBA(image.Rect(0, 0, 2, height))
			after := image.NewRGBA(before.Rect)
			for range random.IntN(6) {
				after.Pix[random.IntN(len(after.Pix))]++
			}
			covered := make([]bool, height)
			compareRows(before, after).each(height, func(y0, y1 int) {
				for y := y0; y < y1; y++ {
					covered[y] = true
				}
			})
			for y := range height {
				row := y * after.Stride
				if !covered[y] && !slices.Equal(before.Pix[row:row+before.Stride], after.Pix[row:row+after.Stride]) {
					t.Fatalf("高度 %d：第 %d 列有變動卻不上傳", height, y)
				}
			}
		}
	}
}

// 引擎的緩衝池只能有效重用相同大小的緩衝；大小不一時會不斷累積。
func TestUploadsReuseEngineBuffers(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	for _, height := range uploadHeights {
		count, last, rows := 0, 0, bandRows(height)
		allRows(height).each(height, func(y0, y1 int) {
			if y0 != last || y0%bandAlign != 0 || y1 <= y0 || y1 != height && y1-y0 != rows {
				t.Fatalf("高度 %d：範圍 [%d, %d) 不正確，前一段到 %d", height, y0, y1, last)
			}
			count, last = count+1, y1
		})
		if last != height || count > uploadBands {
			t.Fatalf("高度 %d：分成 %d 段，只涵蓋到 %d", height, count, last)
		}
		// 與 Ebitengine 的緩衝池相同：取第一個夠大的，最多保留 31 塊。
		var pool []int
		for range 2000 {
			var used []int
			changed := allRows(height) & changedRows(random.Uint64()&random.Uint64())
			changed.each(height, func(y0, y1 int) {
				i := slices.IndexFunc(pool, func(size int) bool { return size >= y1-y0 })
				if i < 0 {
					used = append(used, y1-y0)
					return
				}
				used = append(used, pool[i])
				pool = slices.Delete(pool, i, i+1)
			})
			pool = append(pool, used...)
			pool = pool[max(0, len(pool)-31):]
		}
		kept := 0
		for _, size := range pool {
			kept += size
		}
		if kept > height+2*rows {
			t.Fatalf("高度 %d：緩衝池保留了 %d 列", height, kept)
		}
	}
}

func TestSmallChangesUploadFewRows(t *testing.T) {
	total := func(changed changedRows) (rows int) {
		changed.each(1080, func(y0, y1 int) { rows += y1 - y0 })
		return rows
	}
	for name, test := range map[string]struct {
		changed changedRows
		rows    int
	}{
		"一列":     {changedRange(500, 501, 1080), 96},
		"跨兩段":    {changedRange(95, 97, 1080), 192},
		"整張":     {changedRange(0, 1080, 1080), 1080},
		"超出上下":   {changedRange(-50, 2000, 1080), 1080},
		"畫面外":    {changedRange(1080, 1100, 1080), 0},
		"累積兩張影格": {changedRange(0, 1, 1080) | changedRange(1079, 1080, 1080), 120},
	} {
		if got := total(test.changed); got != test.rows {
			t.Errorf("%s：上傳 %d 列，應為 %d", name, got, test.rows)
		}
	}
	if changedRange(0, 1080, 1080) != allRows(1080) {
		t.Error("整張的兩種表示不同")
	}
}
