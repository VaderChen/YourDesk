package graphics

import (
	"runtime"
	"sync/atomic"
)

// Surface 是 GPU 可以直接讀取的系統影像緩衝（macOS 的 IOSurface），以及繪圖後端為它建立的貼圖（YourDesk）。
// 建立時由呼叫端持有一份參考；最後一份歸還後呼叫 release，之後緩衝才能重新使用。
type Surface struct {
	Texture       uintptr
	Width, Height int

	refs    atomic.Int32
	release func()
}

func (s *Surface) Retain() { s.refs.Add(1) }

// Release 可由任何 goroutine 呼叫，但每一份參考只能歸還一次。
func (s *Surface) Release() {
	if s.refs.Add(-1) == 0 {
		s.release()
	}
}

var surfaceProvider atomic.Pointer[func(surface uintptr, width, height int) (texture uintptr, free func())]

// SetSurfaceProvider 設定由系統影像緩衝建立貼圖的函式（YourDesk），可由任何 goroutine 呼叫；texture 為 0 表示失敗。
func SetSurfaceProvider(open func(surface uintptr, width, height int) (texture uintptr, free func())) {
	surfaceProvider.Store(&open)
}

// OpenSurface 傳回的 Surface 由呼叫端持有一份參考；繪圖後端不支援時傳回 nil，release 不會被呼叫。
func OpenSurface(surface uintptr, width, height int, release func()) *Surface {
	open := surfaceProvider.Load()
	if open == nil || surface == 0 || width < 1 || height < 1 {
		return nil
	}
	texture, free := (*open)(surface, width, height)
	if texture == 0 {
		return nil
	}
	s := &Surface{Texture: texture, Width: width, Height: height, release: func() {
		free()
		release()
	}}
	s.refs.Store(1)
	return s
}

// NewSurfaceBytes 以 s 取代像素，並接手呼叫端的參考。像素不在 CPU 可讀取的位置，不可使用 Read 或 Clone。
func NewSurfaceBytes(s *Surface) *ManagedBytes {
	m := &ManagedBytes{surface: s, free: func([]byte) { s.Release() }}
	m.cleanup = runtime.AddCleanup(m, (*Surface).Release, s) // 影像在送出指令前就捨棄時由回收器歸還。
	return m
}

// Surface 傳回取代像素的系統影像緩衝；一般的像素傳回 nil。
func (m *ManagedBytes) Surface() *Surface { return m.surface }
