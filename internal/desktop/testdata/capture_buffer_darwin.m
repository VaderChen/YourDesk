#include <assert.h>
#include "../capture_stream_darwin.m"

// Synthetic pixel buffers: no screen-recording permission or desktop capture.
int main(void) { @autoreleasepool {
 YDLiveCapture *capture=[YDLiveCapture new];
 char error[512]={0};void *pixel=NULL;
 assert(yd_capture_take(capture,&pixel,2,2,error,sizeof(error))==0);
 assert(pixel==NULL);

 CVPixelBufferRef source=NULL;
 assert(CVPixelBufferCreate(NULL,2,2,kCVPixelFormatType_32BGRA,NULL,&source)==kCVReturnSuccess);
 assert(CVPixelBufferLockBaseAddress(source,0)==kCVReturnSuccess);
 unsigned char *base=CVPixelBufferGetBaseAddress(source);
 size_t stride=CVPixelBufferGetBytesPerRow(source);
 for(int y=0;y<2;y++)for(int x=0;x<2;x++){
  unsigned char *p=base+y*stride+x*4;p[0]=30;p[1]=20;p[2]=10;p[3]=7;
 }
 CVPixelBufferUnlockBaseAddress(source,0);
 capture->latest=source;capture->revision++;
 assert(yd_capture_take(capture,&pixel,2,2,error,sizeof(error))==1);
 assert(pixel!=NULL);
 assert(capture->latest==NULL); // 參考移交，不再由擷取端額外佔用緩衝區。
 void *empty=NULL;
 assert(yd_capture_take(capture,&empty,2,2,error,sizeof(error))==0);
 assert(empty==NULL);

 // The taken frame must remain readable after capture closes.
 yd_capture_close(capture);
 CVPixelBufferRef taken=pixel;
 assert(CFGetRetainCount(taken)==1);
 assert(CVPixelBufferLockBaseAddress(taken,kCVPixelBufferLock_ReadOnly)==kCVReturnSuccess);
 base=CVPixelBufferGetBaseAddress(taken);
 for(int y=0;y<2;y++)for(int x=0;x<2;x++){
  unsigned char *p=base+y*CVPixelBufferGetBytesPerRow(taken)+x*4;assert(p[0]==30&&p[1]==20&&p[2]==10);
 }
 CVPixelBufferUnlockBaseAddress(taken,kCVPixelBufferLock_ReadOnly);
 CVPixelBufferRelease(taken);

 // A frame whose size no longer matches is released, not handed out.
 capture=[YDLiveCapture new];
 assert(CVPixelBufferCreate(NULL,4,2,kCVPixelFormatType_32BGRA,NULL,&source)==kCVReturnSuccess);
 capture->latest=source;capture->revision++;pixel=NULL;
 assert(yd_capture_take(capture,&pixel,2,2,error,sizeof(error))==-1);
 assert(pixel==NULL&&capture->latest==NULL);
 yd_capture_close(capture);

 // Snapshot refuses a capture that never started, without waiting.
 capture=[YDLiveCapture new];pixel=NULL;
 assert(yd_capture_snapshot(capture,&pixel,2,2)==0&&pixel==NULL);
 yd_capture_close(capture);

 capture=[YDLiveCapture new];
 [capture shutdown];
 pixel=NULL;
 assert(yd_capture_take(capture,&pixel,2,2,error,sizeof(error))==-1);
 assert(pixel==NULL);
 [capture release];
 return 0;
} }
