package framepool

import (
	"image"
	"sync"
	"testing"
)

func TestPoolReusesOnlyMatchingFrames(t *testing.T) {
	Drain()
	defer Drain()
	first := Get(64, 32)
	if first.Stride != 64*4 || first.Bounds() != image.Rect(0, 0, 64, 32) {
		t.Fatal("影格不是零起點或緊密排列")
	}
	Put(first)
	if other := Get(32, 64); other == first {
		t.Fatal("像素數相同但尺寸不同仍被重用")
	}
	if Get(64, 32) != first {
		t.Fatal("同尺寸影格未重用")
	}
	if Get(64, 32) == first {
		t.Fatal("同一張影格被交給兩個使用者")
	}
}

func TestPoolRejectsSharedAndDuplicateFrames(t *testing.T) {
	Drain()
	defer Drain()
	frame := image.NewRGBA(image.Rect(0, 0, 64, 32))
	Put(nil)
	Put((*image.RGBA)(nil))
	Put(image.NewYCbCr(frame.Rect, image.YCbCrSubsampleRatio420))
	Put(frame.SubImage(image.Rect(0, 0, 64, 16)))  // 與 frame 共用像素。
	Put(frame.SubImage(image.Rect(0, 16, 64, 32))) // 非零起點。
	Put(image.NewRGBA(image.Rectangle{}))
	if len(pool.frames) != 0 {
		t.Fatal("接受了可能共用像素的影像", len(pool.frames))
	}
	Put(frame)
	Put(frame)
	if len(pool.frames) != 1 {
		t.Fatal("重複歸還的影格會交給兩個使用者")
	}
}

func TestPoolIsBoundedAndDropsOldSizes(t *testing.T) {
	Drain()
	defer Drain()
	old := image.NewRGBA(image.Rect(0, 0, 128, 128))
	Put(old)
	for range 10 {
		Put(image.NewRGBA(image.Rect(0, 0, 64, 64)))
	}
	if len(pool.frames) != spareFrames {
		t.Fatal("保留數量沒有上限", len(pool.frames))
	}
	if Get(128, 128) == old {
		t.Fatal("變更解析度後仍保留舊尺寸影格")
	}
	Drain()
	for _, frame := range pool.frames[:cap(pool.frames)] {
		if frame != nil {
			t.Fatal("清空後仍引用影格")
		}
	}
}

// 搭配 -race：兩個工作者不可同時持有同一張影格。
func TestPoolOwnershipConcurrent(t *testing.T) {
	defer Drain()
	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Go(func() {
			for range 500 {
				frame := Get(32, 32)
				for i := range frame.Pix {
					frame.Pix[i] = byte(worker)
				}
				for _, v := range frame.Pix {
					if v != byte(worker) {
						t.Error("使用中的影格被其他工作者覆寫")
						return
					}
				}
				Put(frame)
			}
		})
	}
	wg.Wait()
}
