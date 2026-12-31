// Copyright 2023 The Ebitengine Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package graphics

import (
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// ManagedBytes is a managed byte slice.
// The internal byte alice are managed in a pool.
// ManagedBytes is useful when its lifetime is explicit, as the underlying byte slice can be reused for another ManagedBytes later.
// This can reduce allocations and GCs.
type ManagedBytes struct {
	bytes   []byte
	free    func([]byte) // YourDesk：歸還給 bytesPool 或 LargeBytes 的提供者。
	cleanup runtime.Cleanup
	surface *Surface // YourDesk：見 NewSurfaceBytes；此時 bytes 為 nil。
}

// Len returns the length of the slice.
func (m *ManagedBytes) Len() int {
	return len(m.bytes)
}

// Read reads the byte slice's content to dst.
func (m *ManagedBytes) Read(dst []byte, from, to int) {
	copy(dst, m.bytes[from:to])
}

// Clone creates a new ManagedBytes with the same content.
func (m *ManagedBytes) Clone() *ManagedBytes {
	return NewManagedBytes(len(m.bytes), func(bs []byte) {
		copy(bs, m.bytes)
	})
}

// GetAndRelease returns the raw byte slice and a finalizer.
// A finalizer should be called when you can ensure that the slice is no longer used,
// e.g. when a graphics command using this slice is sent and executed.
//
// After GetAndRelease is called, the underlying byte slice is no longer available.
func (m *ManagedBytes) GetAndRelease() ([]byte, func()) {
	bs := m.bytes
	m.bytes = nil
	return bs, func() {
		m.free(bs)
		m.cleanup.Stop()
	}
}

// Release releases the underlying byte slice.
//
// After Release is called, the underlying byte slice is no longer available.
func (m *ManagedBytes) Release() {
	m.free(m.bytes)
	m.bytes = nil
	m.cleanup.Stop()
}

// NewManagedBytes returns a managed byte slice initialized by the given constructor f.
//
// The byte slice is not zero-cleared at the constructor.
func NewManagedBytes(size int, f func([]byte)) *ManagedBytes {
	bs := theBytesPool.get(size)
	f(bs.bytes)
	return bs
}

type bytesPool struct {
	pool [][]byte
	used time.Time // YourDesk：見 DropIdleBytes。

	m sync.Mutex
}

var theBytesPool bytesPool

func (b *bytesPool) get(size int) *ManagedBytes {
	free := b.put
	bs := largeBytes(size, &free) // YourDesk
	if bs == nil {
		bs = b.getFromCache(size)
	}
	if bs == nil {
		bs = make([]byte, size)
	}
	m := &ManagedBytes{
		bytes: bs,
		free:  free,
	}
	m.cleanup = runtime.AddCleanup(m, func(bytes []byte) {
		free(bytes)
	}, m.bytes)
	return m
}

// LargeBytes 是 SetLargeBytes 提供者適用的最小長度（YourDesk）。更小的上傳合併在同一塊緩衝較省。
const LargeBytes = 256 << 10

var largeProvider atomic.Pointer[func(size int) (bytes []byte, free func([]byte))]

// SetLargeBytes 設定大塊位元組的來源（YourDesk）。繪圖後端可以直接提供 GPU 讀取得到的記憶體，
// 上傳時就不必再複製一次。get 可由任何 goroutine 呼叫，傳回 nil 時改用一般的緩衝池。
func SetLargeBytes(get func(size int) (bytes []byte, free func([]byte))) {
	largeProvider.Store(&get)
}

func largeBytes(size int, free *func([]byte)) []byte {
	get := largeProvider.Load()
	if size < LargeBytes || get == nil {
		return nil
	}
	bytes, f := (*get)(size)
	if bytes != nil {
		*free = f
	}
	return bytes
}

func (b *bytesPool) getFromCache(size int) []byte {
	b.m.Lock()
	defer b.m.Unlock()
	b.used = time.Now()

	for i, bs := range b.pool {
		if cap(bs) < size {
			continue
		}

		copy(b.pool[i:], b.pool[i+1:])
		b.pool[len(b.pool)-1] = nil
		b.pool = b.pool[:len(b.pool)-1]
		return bs[:size]
	}

	return nil
}

func (b *bytesPool) put(bs []byte) {
	if len(bs) == 0 {
		return
	}

	b.m.Lock()
	defer b.m.Unlock()

	b.pool = append(b.pool, bs)
	b.used = time.Now()

	// GC the pool. The size limitation is arbitrary.
	for len(b.pool) >= 32 || b.totalSize() >= 1024*1024*1024 {
		b.pool = b.pool[1:]
	}
}

// DropIdleBytes 在至少 idle 這麼久沒有使用後清空緩衝池，並傳回是否還有保留（YourDesk）。上游沒有釋放的方法，
// 畫面靜止後仍一直保留。
func DropIdleBytes(idle time.Duration) (kept bool) {
	b := &theBytesPool
	b.m.Lock()
	defer b.m.Unlock()
	if len(b.pool) > 0 && time.Since(b.used) >= idle {
		b.pool = nil
	}
	return len(b.pool) > 0
}

func (b *bytesPool) totalSize() int {
	var s int
	for _, bs := range b.pool {
		s += len(bs)
	}
	return s
}
