package main

import (
	"image"
	"image/draw"

	"yourdesk/internal/framepool"
)

// 解碼器回傳每張獨立的像素；完整緊密 RGBA 可直接移交合成畫面持有。
// 非完整更新仍沿用 draw.Src，完整更新不足畫面時亦保留原有清空行為。changed 是與 previous 不同的列。
func compositeDecodedFrame(previous *image.RGBA, decoded image.Image, bounds image.Rectangle, x, y int, keyframe bool) (current *image.RGBA, changed changedRows) {
	src, rgba := decoded.(*image.RGBA)
	full := rgba && x == 0 && y == 0 && src.Bounds() == bounds && src.Stride == bounds.Dx()*4 && len(src.Pix) >= bounds.Dx()*bounds.Dy()*4
	if full {
		if previous == nil || previous.Bounds() != bounds || previous.Stride != src.Stride {
			changed = allRows(bounds.Dy())
		} else if changed = compareRows(previous, src); changed == 0 {
			return previous, changed
		}
		return src, changed
	}
	dst := image.Rect(x, y, x+decoded.Bounds().Dx(), y+decoded.Bounds().Dy())
	if previous == nil || previous.Bounds() != bounds || keyframe {
		previous = image.NewRGBA(bounds)
		changed = allRows(bounds.Dy())
	} else {
		changed = changedRange(dst.Min.Y, dst.Max.Y, bounds.Dy())
	}
	draw.Draw(previous, dst, decoded, decoded.Bounds().Min, draw.Src)
	return previous, changed
}

// nativePicture 是解碼器直接交出的系統影像緩衝區。
type nativePicture interface {
	image.Image
	Merge(dst *image.RGBA, rows int) (changed uint64, ok bool)
	Release()
}

// mergeNativeFrame 直接更新目前的影格，不必為每張影格另外保留一整張像素。
// 影格不足整張時沿用一般的合成；失敗時 previous 不變。
func mergeNativeFrame(previous *image.RGBA, native nativePicture, bounds image.Rectangle) (current *image.RGBA, changed changedRows, ok bool) {
	if previous != nil && previous.Bounds() == bounds && previous.Stride == bounds.Dx()*4 {
		mask, ok := native.Merge(previous, bandRows(bounds.Dy()))
		return previous, changedRows(mask), ok
	}
	framepool.Drain() // 舊尺寸的影格不會再用到，尺寸固定後也沒有其他影格把它們擠出。
	fresh := framepool.Get(bounds.Dx(), bounds.Dy())
	if _, ok := native.Merge(fresh, bandRows(bounds.Dy())); !ok {
		framepool.Put(fresh)
		return previous, 0, false
	}
	return fresh, allRows(bounds.Dy()), true
}

// replaceDecodedFrame 合成後交還不再顯示的整張影格；呼叫端須持有保護
// previous 的鎖。小區塊留給 GC，不佔用保留給整張影格的槽位。
func replaceDecodedFrame(previous *image.RGBA, decoded image.Image, bounds image.Rectangle, x, y int, keyframe bool) (*image.RGBA, changedRows) {
	current, changed := compositeDecodedFrame(previous, decoded, bounds, x, y, keyframe)
	if previous != nil && previous.Rect != bounds {
		framepool.Drain() // 舊尺寸的影格不會再用到。
	} else if previous != nil && previous != current {
		framepool.Put(previous)
	}
	if full, ok := decoded.(*image.RGBA); ok && full != current && full.Bounds() == bounds {
		framepool.Put(full)
	}
	return current, changed
}
