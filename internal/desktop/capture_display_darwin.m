#import <CoreGraphics/CoreGraphics.h>
#import <CoreVideo/CoreVideo.h>
#import <Foundation/Foundation.h>

// 新版 SDK 把 CGDisplayCreateImage 標示為不可用，但各版系統仍提供；自行宣告才能在任何部署目標編譯，
// 將來系統移除時只會取得空指標。持續擷取（ScreenCaptureKit）仍是主要方式。
extern CGImageRef yd_display_image(CGDirectDisplayID) __asm("_CGDisplayCreateImage") __attribute__((weak_import));

// 把螢幕影像縮放後直接畫進 32BGRA 緩衝區，不經過另一份像素。
int yd_screen_draw(CGImageRef image, CVPixelBufferRef pixel) {
 CGColorSpaceRef space=CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
 CGImageRef plain=CGImageCreateCopyWithColorSpace(image,space); // 沿用螢幕的數值，不轉換色域。
 int ok=0;
 if(plain&&CVPixelBufferLockBaseAddress(pixel,0)==kCVReturnSuccess){
  size_t w=CVPixelBufferGetWidth(pixel),h=CVPixelBufferGetHeight(pixel);
  CGContextRef context=CGBitmapContextCreate(CVPixelBufferGetBaseAddress(pixel),w,h,8,CVPixelBufferGetBytesPerRow(pixel),space,kCGImageAlphaPremultipliedFirst|kCGBitmapByteOrder32Little);
  if(context){
   CGContextSetBlendMode(context,kCGBlendModeCopy);
   CGContextDrawImage(context,CGRectMake(0,0,w,h),plain);
   CGContextRelease(context);ok=1;
  }
  CVPixelBufferUnlockBaseAddress(pixel,0);
 }
 CGImageRelease(plain);CGColorSpaceRelease(space);
 return ok;
}

int yd_screen_shot(unsigned int display, uintptr_t pixel) {@autoreleasepool{
 // 編號不存在時系統會改為傳回主螢幕；螢幕剛移除時不可送出別的畫面（此時查詢結果為 -1）。
 CGImageRef image=yd_display_image&&CGDisplayIsActive(display)==1?yd_display_image(display):NULL;
 if(!image)return 0;
 int ok=yd_screen_draw(image,(CVPixelBufferRef)pixel);
 CGImageRelease(image);
 return ok;
}}
