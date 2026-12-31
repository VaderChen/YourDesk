//go:build darwin && cgo

package nativeframe

/*
#cgo LDFLAGS: -framework CoreVideo -framework CoreFoundation
#include <CoreVideo/CoreVideo.h>
#include "../pixelconv/swizzle.h"

static uintptr_t yd_frame_create(int w,int h){
 // IOSurface 讓 GPU 與硬體編碼器直接讀取，不必由 CPU 先轉換整張畫面。
 CFDictionaryRef surface=CFDictionaryCreate(NULL,NULL,NULL,0,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
 const void *key=kCVPixelBufferIOSurfacePropertiesKey,*value=surface;
 CFDictionaryRef attributes=CFDictionaryCreate(NULL,&key,&value,1,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
 CVPixelBufferRef pixel=NULL;
 CVReturn status=CVPixelBufferCreate(NULL,w,h,kCVPixelFormatType_32BGRA,attributes,&pixel);
 CFRelease(attributes);CFRelease(surface);
 return status==kCVReturnSuccess?(uintptr_t)pixel:0;
}
static int yd_frame_info(uintptr_t handle,int *w,int *h){
 CVPixelBufferRef pixel=(CVPixelBufferRef)handle;
 if(!pixel||CVPixelBufferGetPixelFormatType(pixel)!=kCVPixelFormatType_32BGRA)return 0;
 *w=(int)CVPixelBufferGetWidth(pixel);*h=(int)CVPixelBufferGetHeight(pixel);return 1;
}
// 擷取來源會附上 sRGB 描述，編碼器會據此改寫位元流的色彩資訊；移除後與
// 先前自行建立的緩衝區相同，各平台的解碼端不會收到不同的色彩標記。
static void yd_frame_untag(uintptr_t handle){CVBufferRemoveAllAttachments((CVPixelBufferRef)handle);}
static uintptr_t yd_frame_surface(uintptr_t handle){return (uintptr_t)CVPixelBufferGetIOSurface((CVPixelBufferRef)handle);}
static void yd_frame_retain(uintptr_t handle){CVPixelBufferRetain((CVPixelBufferRef)handle);}
static void yd_frame_release(uintptr_t handle){CVPixelBufferRelease((CVPixelBufferRef)handle);}
// direction 0 讀出 RGBA，1 寫入 BGRA。
static int yd_frame_copy(uintptr_t handle,unsigned char *rgba,int w,int h,size_t stride,int direction){
 CVPixelBufferRef pixel=(CVPixelBufferRef)handle;CVPixelBufferLockFlags flags=direction?0:kCVPixelBufferLock_ReadOnly;
 if(CVPixelBufferGetWidth(pixel)!=(size_t)w||CVPixelBufferGetHeight(pixel)!=(size_t)h)return 0;
 if(CVPixelBufferLockBaseAddress(pixel,flags)!=kCVReturnSuccess)return 0;
 unsigned char *base=CVPixelBufferGetBaseAddress(pixel);size_t row=CVPixelBufferGetBytesPerRow(pixel);
 int ok=base&&row>=(size_t)w*4;
 if(ok)for(int y=0;y<h;y++){
  if(direction)yd_swap_rb_opaque(base+y*row,rgba+y*stride,w);else yd_swap_rb_opaque(rgba+y*stride,base+y*row,w);
 }
 CVPixelBufferUnlockBaseAddress(pixel,flags);return ok;
}
// 比較一列轉換後的內容是否與 rgba 不同，不寫入。
static int yd_row_differs(const unsigned char *rgba,const unsigned char *bgra,size_t width){
 size_t x=0;
#if defined(__aarch64__)
 uint8x16_t diff=vdupq_n_u8(0),opaque=vdupq_n_u8(255);
 for(;x+16<=width;x+=16){
  uint8x16x4_t a=vld4q_u8(rgba+x*4),b=vld4q_u8(bgra+x*4);
  diff=vorrq_u8(diff,vorrq_u8(vorrq_u8(veorq_u8(a.val[0],b.val[2]),veorq_u8(a.val[1],b.val[1])),veorq_u8(a.val[2],b.val[0])));
  opaque=vandq_u8(opaque,a.val[3]);
 }
 diff=vorrq_u8(diff,vmvnq_u8(opaque));
 if(vmaxvq_u8(diff))return 1;
#elif defined(__SSE2__)
 const __m128i rb=_mm_set1_epi32(0x00ff00ff),green=_mm_set1_epi32(0x0000ff00),alpha=_mm_set1_epi32((int)0xff000000u);
 __m128i diff=_mm_setzero_si128();
 for(;x+4<=width;x+=4){
  __m128i p=_mm_loadu_si128((const __m128i *)(bgra+x*4)),c=_mm_and_si128(p,rb);
  __m128i q=_mm_or_si128(_mm_or_si128(_mm_slli_epi32(c,16),_mm_srli_epi32(c,16)),_mm_or_si128(_mm_and_si128(p,green),alpha));
  diff=_mm_or_si128(diff,_mm_xor_si128(q,_mm_loadu_si128((const __m128i *)(rgba+x*4))));
 }
 if(_mm_movemask_epi8(_mm_cmpeq_epi8(diff,_mm_setzero_si128()))!=0xffff)return 1;
#endif
 for(;x<width;x++)if(rgba[x*4]!=bgra[x*4+2]||rgba[x*4+1]!=bgra[x*4+1]||rgba[x*4+2]!=bgra[x*4]||rgba[x*4+3]!=255)return 1;
 return 0;
}
static int yd_frame_merge(uintptr_t handle,unsigned char *rgba,int w,int h,size_t stride,int rows,uint64_t *changed){
 CVPixelBufferRef pixel=(CVPixelBufferRef)handle;
 if(CVPixelBufferGetWidth(pixel)!=(size_t)w||CVPixelBufferGetHeight(pixel)!=(size_t)h)return 0;
 if(CVPixelBufferLockBaseAddress(pixel,kCVPixelBufferLock_ReadOnly)!=kCVReturnSuccess)return 0;
 const unsigned char *base=CVPixelBufferGetBaseAddress(pixel);size_t row=CVPixelBufferGetBytesPerRow(pixel);
 int ok=base&&row>=(size_t)w*4;uint64_t found=0;
 if(ok)for(int y=0;y<h;y++){
  uint64_t band=1ull<<(y/rows);
  // 段內一旦有變動就整段都要上傳，其餘的列直接轉換，不必再比較。
  if(!(found&band)){if(!yd_row_differs(rgba+y*stride,base+y*row,w))continue;found|=band;}
  yd_swap_rb_opaque(rgba+y*stride,base+y*row,w);
 }
 CVPixelBufferUnlockBaseAddress(pixel,kCVPixelBufferLock_ReadOnly);*changed=found;return ok;
}
*/
import "C"

import (
	"errors"
	"image"
	"image/color"
	"runtime"
	"sync"
	"unsafe"

	"yourdesk/internal/framepool"
	_ "yourdesk/internal/pixelconv" // 將共用原生標頭納入 Go 建置相依性。
)

// Frame 持有一個 32BGRA CVPixelBuffer 參考。每個 Frame 只由一個擁有者釋放一次；
// 需要跨越呼叫者的生命週期時使用 Clone 取得自己的參考。
type Frame struct {
	mu     sync.Mutex
	handle uintptr
	bounds image.Rectangle
	rgba   *image.RGBA
}

var errInvalid = errors.New("原生影像緩衝區無效")

// Adopt 接手呼叫端已 retain 的 CVPixelBufferRef；失敗時一併釋放。
func Adopt(handle uintptr) (*Frame, error) {
	var w, h C.int
	if handle == 0 {
		return nil, errInvalid
	}
	if C.yd_frame_info(C.uintptr_t(handle), &w, &h) == 0 || w < 1 || h < 1 {
		C.yd_frame_release(C.uintptr_t(handle))
		return nil, errInvalid
	}
	C.yd_frame_untag(C.uintptr_t(handle))
	return track(handle, image.Rect(0, 0, int(w), int(h))), nil
}

// New 建立可重複寫入的緩衝區。
func New(width, height int) (*Frame, error) {
	if width < 1 || height < 1 || width > 8192 || height > 8192 {
		return nil, errInvalid
	}
	handle := uintptr(C.yd_frame_create(C.int(width), C.int(height)))
	if handle == 0 {
		return nil, errInvalid
	}
	return track(handle, image.Rect(0, 0, width, height)), nil
}

func track(handle uintptr, bounds image.Rectangle) *Frame {
	f := &Frame{handle: handle, bounds: bounds}
	// 串流取消時，交接槽內的影格沒有下一個擁有者；由回收器補上釋放。
	runtime.SetFinalizer(f, (*Frame).Release)
	return f
}

// Handle 回傳 CVPixelBufferRef，僅在釋放前有效；使用期間須保持 Frame 存活。
func (f *Frame) Handle() uintptr {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.handle
}

// Surface 回傳 GPU 可直接讀取的 IOSurfaceRef，僅在釋放前有效；緩衝區不是由 IOSurface 建立時為 0。
func (f *Frame) Surface() uintptr {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.handle == 0 {
		return 0
	}
	return uintptr(C.yd_frame_surface(C.uintptr_t(f.handle)))
}

// Clone 取得同一緩衝區的獨立參考；已釋放時返回 nil。
func (f *Frame) Clone() *Frame {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.handle == 0 {
		return nil
	}
	C.yd_frame_retain(C.uintptr_t(f.handle))
	return track(f.handle, f.bounds)
}

func (f *Frame) share() (image.Image, func()) {
	if clone := f.Clone(); clone != nil {
		return clone, clone.Release
	}
	return nil, nil
}

// Release 可重複呼叫；轉換出的 CPU 像素會一併交還影格池。
func (f *Frame) Release() {
	f.mu.Lock()
	handle, rgba := f.handle, f.rgba
	f.handle, f.rgba = 0, nil
	f.mu.Unlock()
	if handle != 0 {
		runtime.SetFinalizer(f, nil)
		C.yd_frame_release(C.uintptr_t(handle))
	}
	if rgba != nil {
		framepool.Put(rgba)
	}
}

// Write 以緊密或帶間距的 RGBA 覆寫整張緩衝區。
func (f *Frame) Write(src *image.RGBA) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	w, h := f.bounds.Dx(), f.bounds.Dy()
	if f.handle == 0 || src == nil || src.Rect.Dx() != w || src.Rect.Dy() != h || src.Stride < w*4 || len(src.Pix) < (h-1)*src.Stride+w*4 {
		return errInvalid
	}
	f.invalidate()
	if C.yd_frame_copy(C.uintptr_t(f.handle), (*C.uchar)(unsafe.Pointer(&src.Pix[0])), C.int(w), C.int(h), C.size_t(src.Stride), 1) == 0 {
		return errInvalid
	}
	return nil
}

// Invalidate 在緩衝區由 GPU 等外部來源改寫前，捨棄先前轉換的 CPU 像素。
func (f *Frame) Invalidate() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.invalidate()
}

func (f *Frame) invalidate() {
	if f.rgba != nil {
		framepool.Put(f.rgba)
		f.rgba = nil
	}
}

// RGBA 首次呼叫時轉換並保留結果；影格釋放後返回 nil。
func (f *Frame) RGBA() *image.RGBA {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rgba != nil || f.handle == 0 {
		return f.rgba
	}
	w, h := f.bounds.Dx(), f.bounds.Dy()
	rgba := framepool.Get(w, h)
	if C.yd_frame_copy(C.uintptr_t(f.handle), (*C.uchar)(unsafe.Pointer(&rgba.Pix[0])), C.int(w), C.int(h), C.size_t(rgba.Stride), 0) == 0 {
		framepool.Put(rgba)
		return nil
	}
	f.rgba = rgba
	return rgba
}

// Merge 直接以這張影格更新 dst，不另外配置整張像素。內容相同的列不寫入；
// changed 的第 i 位元表示從第 i*rows 列起的一段有變動。失敗時 dst 不變。
func (f *Frame) Merge(dst *image.RGBA, rows int) (changed uint64, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w, h := f.bounds.Dx(), f.bounds.Dy()
	if f.handle == 0 || dst == nil || rows < 1 || (h-1)/rows >= 64 || dst.Rect.Dx() != w || dst.Rect.Dy() != h ||
		dst.Stride < w*4 || len(dst.Pix) < (h-1)*dst.Stride+w*4 {
		return 0, false
	}
	var found C.uint64_t
	ok = C.yd_frame_merge(C.uintptr_t(f.handle), (*C.uchar)(unsafe.Pointer(&dst.Pix[0])), C.int(w), C.int(h), C.size_t(dst.Stride), C.int(rows), &found) != 0
	return uint64(found), ok
}

func (f *Frame) ColorModel() color.Model { return color.RGBAModel }
func (f *Frame) Bounds() image.Rectangle { return f.bounds }
func (f *Frame) At(x, y int) color.Color {
	if rgba := f.RGBA(); rgba != nil {
		return rgba.At(x, y)
	}
	return color.RGBA{}
}
