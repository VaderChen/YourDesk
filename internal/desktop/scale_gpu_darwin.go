//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework CoreImage -framework Metal -framework CoreGraphics -framework CoreVideo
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
*/
import "C"
import (
	"fmt"
	"image"
	"runtime"
	"unsafe"

	"yourdesk/internal/nativeframe"
)

type metalScaler struct{ context unsafe.Pointer }

func newGPUScaler() (gpuScaler, error) {
	context := C.yd_scale_create()
	if context == nil {
		return nil, fmt.Errorf("Metal 縮圖器無法初始化")
	}
	return &metalScaler{context: context}, nil
}
func (s *metalScaler) Scale(src, dst *image.RGBA) error {
	if C.yd_scale_render(s.context, (*C.uchar)(unsafe.Pointer(&src.Pix[0])), C.int(src.Bounds().Dx()), C.int(src.Bounds().Dy()), C.int(src.Stride), (*C.uchar)(unsafe.Pointer(&dst.Pix[0])), C.int(dst.Bounds().Dx()), C.int(dst.Bounds().Dy()), C.int(dst.Stride)) == 0 {
		return fmt.Errorf("Metal 縮圖失敗")
	}
	return nil
}

func (s *metalScaler) ScaleFrame(src, reuse image.Image, width, height int) (image.Image, bool, error) {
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
	rendered := C.yd_scale_render_frame(s.context, C.uintptr_t(source.Handle()), C.uintptr_t(target.Handle()), C.int(b.Dx()), C.int(b.Dy()), C.int(width), C.int(height))
	runtime.KeepAlive(source)
	runtime.KeepAlive(target)
	if rendered == 0 {
		if target != reuse {
			target.Release()
		}
		return nil, true, fmt.Errorf("Metal 影格縮圖失敗")
	}
	return target, true, nil
}
func (s *metalScaler) Close() { C.yd_scale_close(s.context); s.context = nil }
