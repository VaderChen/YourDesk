// Package framepool 重用整張 RGBA 影格，避免擷取與解碼每幀重新配置並清空數 MB 記憶體。
package framepool

import (
	"image"
	"sync"
)

// 串流穩定時同時最多歸還兩張；其餘交給 GC，不長期保留尖峰用量。
const spareFrames = 2

var pool struct {
	sync.Mutex
	frames []*image.RGBA
}

// Get 返回零起點、緊密排列的 RGBA。內容可能是先前的影格，呼叫端必須寫滿整張。
func Get(width, height int) *image.RGBA {
	bounds := image.Rect(0, 0, width, height)
	pool.Lock()
	for i, frame := range pool.frames {
		if frame.Rect == bounds {
			remove(i)
			pool.Unlock()
			return frame
		}
	}
	pool.Unlock()
	return image.NewRGBA(bounds)
}

// Put 交還已沒有任何讀取者的影格，之後呼叫端不可再使用。
// 非緊密排列的影像可能與其他影格共用像素，一律忽略。
// 持有系統緩衝區的影格不進入影格池，立即釋放它的參考。
func Put(img image.Image) {
	if native, ok := img.(interface{ Release() }); ok {
		native.Release()
		return
	}
	frame, ok := img.(*image.RGBA)
	if !ok || frame == nil || frame.Rect.Empty() || frame.Rect.Min != (image.Point{}) ||
		frame.Stride != frame.Rect.Dx()*4 || len(frame.Pix) != frame.Stride*frame.Rect.Dy() || cap(frame.Pix) != len(frame.Pix) {
		return
	}
	pool.Lock()
	defer pool.Unlock()
	for _, existing := range pool.frames {
		if existing == frame {
			return
		}
	}
	// 尺寸改變後，舊尺寸的影格依序淘汰。
	if len(pool.frames) == spareFrames {
		remove(0)
	}
	pool.frames = append(pool.frames, frame)
}

// Drain 在串流暫停或結束時釋放保留的影格。
func Drain() {
	pool.Lock()
	defer pool.Unlock()
	clear(pool.frames)
	pool.frames = pool.frames[:0]
}

func remove(i int) {
	last := copy(pool.frames[i:], pool.frames[i+1:]) + i
	pool.frames[last] = nil
	pool.frames = pool.frames[:last]
}
