#include <assert.h>
#include <malloc/malloc.h>
#include "../capture_display_darwin.m"

// 以合成影像檢查，不需要螢幕錄製權限。色彩空間刻意與 sRGB 不同，數值仍須原樣保留。
static CGImageRef picture(int w,int h) {
 CGColorSpaceRef space=CGColorSpaceCreateWithName(kCGColorSpaceDisplayP3);
 CGContextRef context=CGBitmapContextCreate(NULL,w,h,8,0,space,kCGImageAlphaNoneSkipFirst|kCGBitmapByteOrder32Little);
 unsigned char *base=CGBitmapContextGetData(context);size_t row=CGBitmapContextGetBytesPerRow(context);
 // 每 2×2 像素同色，縮小一半後的結果可以預期；第四個位元組不是 255，輸出仍須不透明。
 for(int y=0;y<h;y++)for(int x=0;x<w;x++){unsigned char *p=base+y*row+x*4;p[0]=x/2*3;p[1]=y/2*5;p[2]=200;p[3]=9;}
 CGImageRef image=CGBitmapContextCreateImage(context);
 CGContextRelease(context);CGColorSpaceRelease(space);return image;
}
static void check(CVPixelBufferRef pixel,int scale) {
 CVPixelBufferLockBaseAddress(pixel,kCVPixelBufferLock_ReadOnly);
 unsigned char *base=CVPixelBufferGetBaseAddress(pixel);size_t row=CVPixelBufferGetBytesPerRow(pixel);
 for(int y=0;y<(int)CVPixelBufferGetHeight(pixel);y++)for(int x=0;x<(int)CVPixelBufferGetWidth(pixel);x++){
  unsigned char *p=base+y*row+x*4;
  int near=scale-1; // 縮放時容許捨入與相鄰像素的影響。
  assert(abs(p[0]-x*scale/2*3)<=near&&abs(p[1]-y*scale/2*5)<=near&&p[2]==200&&p[3]==255);
 }
 CVPixelBufferUnlockBaseAddress(pixel,kCVPixelBufferLock_ReadOnly);
}
static unsigned blocks(void){malloc_statistics_t all;malloc_zone_statistics(NULL,&all);return all.blocks_in_use;}

int main(void) {
 CGImageRef image=picture(64,32);CVPixelBufferRef same=NULL,half=NULL;
 assert(CVPixelBufferCreate(NULL,64,32,kCVPixelFormatType_32BGRA,NULL,&same)==kCVReturnSuccess);
 assert(CVPixelBufferCreate(NULL,32,16,kCVPixelFormatType_32BGRA,NULL,&half)==kCVReturnSuccess);
 assert(yd_screen_draw(image,same));check(same,1);
 assert(yd_screen_draw(image,half));check(half,2);

 // 每次截圖都不得遺留繪圖環境或影像；暖機後配置的區塊數應維持不變。
 unsigned before=0;
 for(int i=0;i<600;i++){@autoreleasepool{
  if(i==100)before=blocks();
  assert(yd_screen_draw(image,half));
 }}
 unsigned after=blocks();
 if(after>before+100){fprintf(stderr,"500 次後多出 %u 個區塊\n",after-before);return 1;}

 // 不存在的螢幕只回報失敗。
 assert(!yd_screen_shot(0xfffffff0u,(uintptr_t)half));
 CGImageRelease(image);CVPixelBufferRelease(same);CVPixelBufferRelease(half);
 return 0;
}
