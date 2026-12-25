//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework CoreImage -framework Metal -framework CoreGraphics -framework CoreVideo -framework Accelerate
#import <Accelerate/Accelerate.h>
#import <CoreImage/CoreImage.h>
#import <Metal/Metal.h>
#import <CoreVideo/CoreVideo.h>

static void *yd_scale_create(void) {
 @autoreleasepool {
  @try {
   id<MTLDevice> device=MTLCreateSystemDefaultDevice();
   if (!device) return NULL;
   CIContext *context=[[CIContext contextWithMTLDevice:device options:@{kCIContextUseSoftwareRenderer:@NO,kCIContextCacheIntermediates:@NO,kCIContextWorkingColorSpace:[NSNull null]}] retain];
   [device release];
   return context;
  } @catch(NSException *exception) { return NULL; }
 }
}
static void yd_scale_close(void *handle) { [(CIContext *)handle release]; }
static int yd_scale_render(void *handle,const unsigned char *src,int sw,int sh,int stride,unsigned char *dst,int dw,int dh,int dstStride) {
 @autoreleasepool {
  @try {
   // 複製輸入交由 NSData 持有，避免 Core Image 延遲釋放時保留 Go 記憶體。
   NSData *data=[NSData dataWithBytes:src length:(NSUInteger)stride*sh];
   CGColorSpaceRef color=CGColorSpaceCreateDeviceRGB();
   CIImage *input=[CIImage imageWithBitmapData:data bytesPerRow:stride size:CGSizeMake(sw,sh) format:kCIFormatRGBA8 colorSpace:color];
   CIFilter *filter=[CIFilter filterWithName:@"CILanczosScaleTransform"];
   [filter setValue:input forKey:kCIInputImageKey];
   [filter setValue:@((double)dh/sh) forKey:kCIInputScaleKey];
   [filter setValue:@(((double)dw/sw)/((double)dh/sh)) forKey:kCIInputAspectRatioKey];
   CIImage *output=filter.outputImage;
   if (!output) { CGColorSpaceRelease(color); return 0; }
   // 同步讀回縮小後的像素；來源與目的均維持 RGBA 的列順序。
   [(CIContext *)handle render:output toBitmap:dst rowBytes:dstStride bounds:CGRectMake(0,0,dw,dh) format:kCIFormatRGBA8 colorSpace:color];
   CGColorSpaceRelease(color);
   return 1;
  } @catch(NSException *exception) { return 0; }
 }
}
// 來源與目的都是 IOSurface，像素全程留在 GPU；等待完成後才返回，編碼器不會讀到未完成的畫面。
static int yd_scale_render_frame(void *handle,uintptr_t source,uintptr_t target,int sw,int sh,int dw,int dh) {
 @autoreleasepool {
  @try {
   CIImage *input=[CIImage imageWithCVPixelBuffer:(CVPixelBufferRef)source options:@{kCIImageColorSpace:[NSNull null]}];
   CIFilter *filter=[CIFilter filterWithName:@"CILanczosScaleTransform"];
   [filter setValue:input forKey:kCIInputImageKey];
   [filter setValue:@((double)dh/sh) forKey:kCIInputScaleKey];
   [filter setValue:@(((double)dw/sw)/((double)dh/sh)) forKey:kCIInputAspectRatioKey];
   CIImage *output=filter.outputImage;
   if (!input || !output) return 0;
   CIRenderDestination *destination=[[[CIRenderDestination alloc] initWithPixelBuffer:(CVPixelBufferRef)target] autorelease];
   destination.colorSpace=NULL;
   NSError *error=nil;
   CIRenderTask *task=[(CIContext *)handle startTaskToRender:output fromRect:CGRectMake(0,0,dw,dh) toDestination:destination atPoint:CGPointZero error:&error];
   if (!task || ![task waitUntilCompletedAndReturnError:&error]) return 0;
   return 1;
  } @catch(NSException *exception) { return 0; }
 }
}
// 工作區依尺寸重用，避免每張配置數 MB。
typedef struct { void *data; size_t size; } yd_scale_temp;
static void yd_scale_temp_free(yd_scale_temp *temp) { free(temp->data); temp->data=NULL; temp->size=0; }
// 通道順序不影響縮圖，RGBA 與 BGRA 共用。單執行緒與分塊並行的時間相近，不另外喚醒執行緒。
static int yd_scale_cpu(yd_scale_temp *temp,const void *src,int sw,int sh,size_t stride,void *dst,int dw,int dh,size_t dstStride) {
 vImage_Buffer from={(void *)src,(vImagePixelCount)sh,(vImagePixelCount)sw,stride},to={dst,(vImagePixelCount)dh,(vImagePixelCount)dw,dstStride};
 vImage_Error need=vImageScale_ARGB8888(&from,&to,NULL,kvImageDoNotTile|kvImageGetTempBufferSize);
 if (need<0) return 0;
 if ((size_t)need>temp->size) {
  yd_scale_temp_free(temp);
  if (!(temp->data=malloc((size_t)need))) return 0;
  temp->size=(size_t)need;
 }
 return vImageScale_ARGB8888(&from,&to,temp->data,kvImageDoNotTile)==kvImageNoError;
}
static int yd_scale_cpu_frame(yd_scale_temp *temp,uintptr_t source,uintptr_t target,int sw,int sh,int dw,int dh) {
 CVPixelBufferRef from=(CVPixelBufferRef)source,to=(CVPixelBufferRef)target;
 if (CVPixelBufferLockBaseAddress(from,kCVPixelBufferLock_ReadOnly)!=kCVReturnSuccess) return 0;
 int ok=0;
 if (CVPixelBufferLockBaseAddress(to,0)==kCVReturnSuccess) {
  void *src=CVPixelBufferGetBaseAddress(from),*dst=CVPixelBufferGetBaseAddress(to);
  if (src&&dst) ok=yd_scale_cpu(temp,src,sw,sh,CVPixelBufferGetBytesPerRow(from),dst,dw,dh,CVPixelBufferGetBytesPerRow(to));
  CVPixelBufferUnlockBaseAddress(to,0);
 }
 CVPixelBufferUnlockBaseAddress(from,kCVPixelBufferLock_ReadOnly);
 return ok;
}
*/
import "C"
import (
	"fmt"
	"image"
	"runtime"
	"unsafe"

	"yourdesk/internal/nativeframe"
)

// 只要使用 Metal，GPU 驅動就會在程序內保留約 70 MB，直到停止縮圖。1080p 等級的來源由 vImage
// 縮圖，畫質相當，單核心 CPU 只多約 1%；來源更大時 CPU 代價倍增，才使用 GPU。
var cpuScalePixels = 2_500_000

type darwinScaler struct {
	context unsafe.Pointer // 第一次需要 GPU 時才建立。
	temp    C.yd_scale_temp
}

func newGPUScaler() (gpuScaler, error) { return &darwinScaler{}, nil }

func (s *darwinScaler) closeGPU() {
	if s.context != nil {
		C.yd_scale_close(s.context)
		s.context = nil
	}
}

func (s *darwinScaler) openGPU() error {
	if s.context == nil {
		C.yd_scale_temp_free(&s.temp)
		if s.context = C.yd_scale_create(); s.context == nil {
			return fmt.Errorf("Metal 縮圖器無法初始化")
		}
	}
	return nil
}

func (s *darwinScaler) Scale(src, dst *image.RGBA) error {
	from, to := src.Bounds(), dst.Bounds()
	if from.Dx()*from.Dy() <= cpuScalePixels {
		if C.yd_scale_cpu(&s.temp, unsafe.Pointer(&src.Pix[0]), C.int(from.Dx()), C.int(from.Dy()), C.size_t(src.Stride), unsafe.Pointer(&dst.Pix[0]), C.int(to.Dx()), C.int(to.Dy()), C.size_t(dst.Stride)) != 0 {
			s.closeGPU()
			return nil
		}
	}
	if err := s.openGPU(); err != nil {
		return err
	}
	if C.yd_scale_render(s.context, (*C.uchar)(unsafe.Pointer(&src.Pix[0])), C.int(from.Dx()), C.int(from.Dy()), C.int(src.Stride), (*C.uchar)(unsafe.Pointer(&dst.Pix[0])), C.int(to.Dx()), C.int(to.Dy()), C.int(dst.Stride)) == 0 {
		return fmt.Errorf("Metal 縮圖失敗")
	}
	return nil
}

func (s *darwinScaler) ScaleFrame(src, reuse image.Image, width, height int) (image.Image, bool, error) {
	source, ok := src.(*nativeframe.Frame)
	if !ok {
		return nil, false, nil
	}
	target, ok := reuse.(*nativeframe.Frame)
	if !ok || target.Bounds().Size() != image.Pt(width, height) {
		var err error
		if target, err = nativeframe.New(width, height); err != nil {
			return nil, true, err
		}
	}
	target.Invalidate()
	b := source.Bounds()
	err := s.render(source.Handle(), target.Handle(), b.Dx(), b.Dy(), width, height)
	runtime.KeepAlive(source)
	runtime.KeepAlive(target)
	if err != nil {
		if target != reuse {
			target.Release()
		}
		return nil, true, err
	}
	return target, true, nil
}

func (s *darwinScaler) render(source, target uintptr, sw, sh, dw, dh int) error {
	if sw*sh <= cpuScalePixels && C.yd_scale_cpu_frame(&s.temp, C.uintptr_t(source), C.uintptr_t(target), C.int(sw), C.int(sh), C.int(dw), C.int(dh)) != 0 {
		s.closeGPU()
		return nil
	}
	if err := s.openGPU(); err != nil {
		return err
	}
	if C.yd_scale_render_frame(s.context, C.uintptr_t(source), C.uintptr_t(target), C.int(sw), C.int(sh), C.int(dw), C.int(dh)) == 0 {
		return fmt.Errorf("Metal 影格縮圖失敗")
	}
	return nil
}

func (s *darwinScaler) Close() {
	s.closeGPU()
	C.yd_scale_temp_free(&s.temp)
}
