package metal

import (
	"fmt"
	"math/bits"
	"runtime"
	"slices"
	"sync"
	"time"
	"unsafe"

	"github.com/hajimehoshi/ebiten/v2/internal/cocoa"
	"github.com/hajimehoshi/ebiten/v2/internal/graphics"
	"github.com/hajimehoshi/ebiten/v2/internal/graphicsdriver"
	"github.com/hajimehoshi/ebiten/v2/internal/graphicsdriver/metal/mtl"
)

// 本檔是 YourDesk 加入的上傳方式，取代上游的 WritePixels。上游每次都新建一張暫存貼圖，再以 blit 複製；
// 全畫面更新時每張影格都要重新配置，GPU 用完之前還會同時存在兩三張，而且驅動程式只要執行過 blit，
// 就一直多占約 70 MB。這裡把像素放進重複使用的緩衝，再以繪製寫入貼圖。

// 閒置這麼久的緩衝就釋放，畫面靜止時不占記憶體。
const uploadIdle = time.Second

const uploadShader = `#include <metal_stdlib>
using namespace metal;

vertex float4 upload_vertex(uint i [[vertex_id]]) {
    return float4(float2((i << 1) & 2, i & 2) * 2.0 - 1.0, 0.0, 1.0);
}

// region 是目的範圍的左、上與寬，單位為像素；pixels 由該範圍的左上角逐列排列。
fragment float4 upload_fragment(float4 position [[position]], device const uchar4 *pixels [[buffer(0)]], constant uint4 &region [[buffer(1)]]) {
    uint2 p = uint2(position.xy) - region.xy;
    return float4(pixels[p.y * region.z + p.x]) / 255.0;
}

fragment float4 surface_fragment(float4 position [[position]], texture2d<float> source [[texture(0)]]) {
    return source.read(uint2(position.xy));
}
`

// 大塊像素在引擎複製進來時就直接寫入緩衝（lend），送往 GPU 前不必再複製一次；小塊則在 WritePixels 合併到同一塊。
type uploader struct {
	pipeline        mtl.RenderPipelineState
	surfacePipeline mtl.RenderPipelineState
	device          mtl.Device

	m        sync.Mutex // 保護以下欄位；引擎的複製、繪製與計時器在不同的執行緒。
	buffers  []*uploadBuffer
	surfaces []surfaceUse
	current  *uploadUse
	timing   bool // 已排定下一次 expire。
}

// surfaceUse 是 GPU 可能還在讀取的系統影像緩衝；讀完才能歸還，否則解碼器會寫入下一張影格。
type surfaceUse struct {
	surface *graphics.Surface
	use     *uploadUse
}

// uploadBuffer 在歸還且 GPU 用完後才能重複使用。長度與位址另外保留，查詢 Metal 物件比比較數字慢得多。
type uploadBuffer struct {
	buffer   mtl.Buffer
	contents []byte
	lent     bool       // 引擎正在寫入，或還沒執行到使用它的指令。
	use      *uploadUse // 最近一次讀取它的指令緩衝；沒有時為 nil。
	used     time.Time
}

// uploadUse 由同一個指令緩衝讀取的所有上傳緩衝共用，完成狀態只需查詢到完成為止。
type uploadUse struct {
	cb   mtl.CommandBuffer
	done bool
}

func (b *uploadBuffer) free() bool {
	if b.lent {
		return false
	}
	return b.use == nil || b.use.finished()
}

func (u *uploadUse) finished() bool {
	if !u.done && u.cb.Status() >= mtl.CommandBufferStatusCompleted { // 執行失敗也不會再讀取緩衝。
		u.cb.Release()
		u.done = true
	}
	return u.done
}

func (u *uploader) initialize(device mtl.Device) error {
	if u.device != (mtl.Device{}) {
		return nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := cocoa.NSAutoreleasePool_new()
	defer pool.Release()
	lib, err := device.NewLibraryWithSource(uploadShader, mtl.CompileOptions{})
	if err != nil {
		return err
	}
	defer lib.Release()
	vs, err := lib.NewFunctionWithName("upload_vertex")
	if err != nil {
		return err
	}
	defer vs.Release()
	fs, err := lib.NewFunctionWithName("upload_fragment")
	if err != nil {
		return err
	}
	defer fs.Release()
	rpd := mtl.RenderPipelineDescriptor{VertexFunction: vs, FragmentFunction: fs}
	rpd.ColorAttachments[0].PixelFormat = mtl.PixelFormatRGBA8UNorm
	rpd.ColorAttachments[0].WriteMask = mtl.ColorWriteMaskAll
	if u.pipeline, err = device.NewRenderPipelineStateWithDescriptor(rpd); err != nil {
		return err
	}
	if fs, err = lib.NewFunctionWithName("surface_fragment"); err != nil {
		return err
	}
	defer fs.Release()
	rpd.FragmentFunction = fs
	if u.surfacePipeline, err = device.NewRenderPipelineStateWithDescriptor(rpd); err != nil {
		return err
	}
	u.device = device
	graphics.SetLargeBytes(u.lend)
	if runtime.GOARCH == "arm64" { // Intel 的 Mac 需要另一種儲存方式，沒有機器可以驗證，仍由 CPU 複製。
		graphics.SetSurfaceProvider(u.openSurface)
	}
	return nil
}

// openSurface 是 graphics.SetSurfaceProvider 的提供者。
func (u *uploader) openSurface(surface uintptr, width, height int) (uintptr, func()) {
	if graphics.InternalImageSize(width) != width || graphics.InternalImageSize(height) != height {
		return 0, nil // 著色器以貼圖的尺寸換算座標，不可與影像不同。
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := cocoa.NSAutoreleasePool_new()
	defer pool.Release()
	texture := u.device.NewTextureWithSurface(mtl.TextureDescriptor{
		TextureType: mtl.TextureType2D, PixelFormat: mtl.PixelFormatBGRA8UNorm, Width: width, Height: height,
		StorageMode: mtl.StorageModeShared, Usage: mtl.TextureUsageShaderRead,
	}, surface) // 透明度由貼圖設定為不透明，解碼器不保證寫入。
	return texture.Handle(), texture.Release
}

// schedule 排定 expire；呼叫端須持有 u.m。
func (u *uploader) schedule() {
	if !u.timing {
		u.timing = true
		time.AfterFunc(uploadIdle, u.expire)
	}
}

// take 傳回至少 length 位元組、可以寫入的緩衝。呼叫端須持有 u.m。
func (u *uploader) take(length int) *uploadBuffer {
	u.schedule()
	var best *uploadBuffer
	for _, b := range u.buffers {
		// 大出一倍以上的留給需要的一方；改成較小的解析度後，舊緩衝才會閒置而釋放。
		if l := len(b.contents); l >= length && l <= 2*length && (best == nil || l < len(best.contents)) && b.free() {
			best = b
			if l == length {
				break
			}
		}
	}
	if best == nil {
		buffer := u.device.NewBufferWithLength(uintptr(length), mtl.ResourceStorageModeShared)
		p := buffer.Contents()
		if p == nil {
			return nil
		}
		best = &uploadBuffer{buffer: buffer, contents: unsafe.Slice((*byte)(p), length)}
		u.buffers = append(u.buffers, best)
	}
	best.used = time.Now()
	return best
}

// lend 是 graphics.SetLargeBytes 的提供者。
func (u *uploader) lend(length int) ([]byte, func([]byte)) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := cocoa.NSAutoreleasePool_new()
	defer pool.Release()

	u.m.Lock()
	defer u.m.Unlock()
	b := u.take(length)
	if b == nil {
		return nil, nil
	}
	b.lent = true
	return b.contents[:length], func([]byte) {
		u.m.Lock()
		defer u.m.Unlock()
		b.lent, b.used = false, time.Now()
	}
}

// reading 傳回 cb 的使用記錄。呼叫端須持有 u.m。
func (u *uploader) reading(cb mtl.CommandBuffer) *uploadUse {
	if u.current == nil || u.current.done || u.current.cb != cb {
		cb.Retain()
		u.current = &uploadUse{cb: cb}
	}
	return u.current
}

// read 記錄 cb 會讀取 b。呼叫端須持有 u.m。
func (u *uploader) read(b *uploadBuffer, cb mtl.CommandBuffer) {
	b.use, b.used = u.reading(cb), time.Now()
}

// returnSurfaces 歸還 GPU 已讀完的系統影像緩衝。呼叫端須持有 u.m。
func (u *uploader) returnSurfaces() {
	u.surfaces = slices.DeleteFunc(u.surfaces, func(s surfaceUse) bool {
		if !s.use.finished() {
			return false
		}
		s.surface.Release()
		return true
	})
}

// lentBuffer 傳回 pixels 所在的借出緩衝；不是由 lend 提供時傳回 nil。呼叫端須持有 u.m。
func (u *uploader) lentBuffer(pixels []byte) *uploadBuffer {
	if len(pixels) < graphics.LargeBytes {
		return nil
	}
	for _, b := range u.buffers {
		if b.lent && &b.contents[0] == &pixels[0] {
			return b
		}
	}
	return nil
}

// drop 釋放 GPU 已用完，且至少 idle 這麼久沒有使用的緩衝。呼叫端須持有 u.m。
func (u *uploader) drop(idle time.Duration) {
	now := time.Now()
	u.buffers = slices.DeleteFunc(u.buffers, func(b *uploadBuffer) bool {
		if now.Sub(b.used) < idle || !b.free() {
			return false
		}
		b.buffer.Release()
		return true
	})
}

// expire 釋放閒置的緩衝，還有剩下的就再排一次。不可等到下一張畫面才釋放：視窗縮到 Dock 或被遮住後就不再繪製。
func (u *uploader) expire() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := cocoa.NSAutoreleasePool_new()
	defer pool.Release()

	u.m.Lock()
	defer u.m.Unlock()
	u.returnSurfaces()
	u.drop(uploadIdle)
	kept := graphics.DropIdleBytes(uploadIdle)
	if u.timing = kept || len(u.buffers) > 0 || len(u.surfaces) > 0; u.timing {
		time.AfterFunc(uploadIdle, u.expire)
	}
}

// adopt 直接以 s 的貼圖作為影像的內容，不複製；i 自己的貼圖沒有用處，一併釋放。
func (i *Image) adopt(s *graphics.Surface) {
	u := &i.graphics.uploader
	if i.surface != nil {
		u.retire(i)
	} else {
		i.texture.Release()
	}
	s.Retain()
	i.surface, i.texture = s, mtl.TextureFromHandle(s.Texture)
}

// retire 讓 i 不再使用系統影像緩衝；到目前為止的指令都執行完才歸還。
func (u *uploader) retire(i *Image) {
	i.graphics.ensureCommandBuffer()
	u.m.Lock()
	defer u.m.Unlock()
	u.returnSurfaces()
	u.surfaces = append(u.surfaces, surfaceUse{i.surface, u.reading(i.graphics.cb)})
	u.schedule()
	i.surface, i.texture = nil, mtl.Texture{}
}

// own 確保 i 使用自己的貼圖，才能作為繪製的目的地、局部寫入或讀回；內容不變。
func (i *Image) own() {
	if i.surface == nil {
		return
	}
	g, source := i.graphics, i.texture
	g.flushRenderCommandEncoderIfNeeded()
	g.uploader.retire(i)
	i.texture = g.newImageTexture(i.width, i.height)
	rpd := mtl.RenderPassDescriptor{}
	rpd.ColorAttachments[0].LoadAction = mtl.LoadActionDontCare
	rpd.ColorAttachments[0].StoreAction = mtl.StoreActionStore
	rpd.ColorAttachments[0].Texture = i.texture
	rce := g.cb.RenderCommandEncoderWithDescriptor(rpd)
	rce.SetRenderPipelineState(g.uploader.surfacePipeline)
	rce.SetFragmentTexture(source, 0)
	rce.DrawPrimitives(mtl.PrimitiveTypeTriangle, 0, 3)
	rce.EndEncoding()
}

func (i *Image) WritePixels(args []graphicsdriver.PixelsArgs) error {
	g := i.graphics
	g.flushRenderCommandEncoderIfNeeded()

	u := &g.uploader
	if err := u.initialize(g.view.getMTLDevice()); err != nil {
		return fmt.Errorf("metal: preparing the upload pipeline failed: %w", err)
	}
	g.ensureCommandBuffer()

	// 系統影像緩衝涵蓋整張影像，之前的內容不再需要。
	for n := len(args) - 1; n >= 0; n-- {
		if args[n].Surface != nil {
			i.adopt(args[n].Surface)
			args = args[n+1:]
			break
		}
	}
	if len(args) == 0 {
		return nil
	}
	i.own()

	u.m.Lock()
	defer u.m.Unlock()
	u.returnSurfaces()
	small := 0
	sources := make([]*uploadBuffer, len(args))
	for n, a := range args {
		if got, want := len(a.Pixels), 4*a.Region.Dx()*a.Region.Dy(); got != want {
			return fmt.Errorf("metal: len(pixels) must be %d but %d at WritePixels", want, got)
		}
		if sources[n] = u.lentBuffer(a.Pixels); sources[n] == nil {
			small += len(a.Pixels)
		}
	}
	var merged *uploadBuffer
	if small > 0 {
		// 長度取 2 的次方，範圍逐漸變大時才不會每次都配置新的。
		if merged = u.take(max(64<<10, 1<<bits.Len(uint(small-1)))); merged == nil {
			return fmt.Errorf("metal: allocating %d bytes for WritePixels failed", small)
		}
		u.read(merged, g.cb)
	}

	rpd := mtl.RenderPassDescriptor{}
	rpd.ColorAttachments[0].LoadAction = mtl.LoadActionLoad
	rpd.ColorAttachments[0].StoreAction = mtl.StoreActionStore
	rpd.ColorAttachments[0].Texture = i.texture
	rce := g.cb.RenderCommandEncoderWithDescriptor(rpd)
	rce.SetRenderPipelineState(u.pipeline)
	w, h := i.internalSize()
	rce.SetViewport(mtl.Viewport{Width: float64(w), Height: float64(h), ZNear: -1, ZFar: 1})
	next := 0
	for n, a := range args {
		region := [4]uint32{uint32(a.Region.Min.X), uint32(a.Region.Min.Y), uint32(a.Region.Dx())}
		scissor := mtl.ScissorRect{X: a.Region.Min.X, Y: a.Region.Min.Y, Width: a.Region.Dx(), Height: a.Region.Dy()}
		if len(a.Pixels) == 0 {
			continue
		}
		b, offset := sources[n], 0
		if b != nil {
			u.read(b, g.cb)
		} else {
			b, offset = merged, next
			next += copy(b.contents[offset:], a.Pixels)
		}
		rce.SetScissorRect(scissor)
		rce.SetFragmentBuffer(b.buffer, offset, 0)
		rce.SetFragmentBytes(unsafe.Pointer(&region[0]), unsafe.Sizeof(region), 1)
		rce.DrawPrimitives(mtl.PrimitiveTypeTriangle, 0, 3)
	}
	rce.EndEncoding()
	return nil
}

// padUniforms 補足著色器參數結構尾端的對齊空間。結構內含投影矩陣，長度必為 16 位元組的倍數；
// 上游傳入的長度較短，缺少的部分不會被讀取，但 Metal 驗證會因此中止程式，看不到其他錯誤。
func padUniforms(values []uint32) []uint32 {
	for len(values)%4 != 0 {
		values = append(values, 0)
	}
	return values
}
