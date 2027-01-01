#include <assert.h>
#include <fcntl.h>
#include "../capture_stream_darwin.m"

static CVPixelBufferRef buffer(int w,int h){
 CVPixelBufferRef out=NULL;assert(CVPixelBufferCreate(NULL,w,h,kCVPixelFormatType_32BGRA,NULL,&out)==kCVReturnSuccess);return out;
}
static void arrive(YDLiveCapture *capture,CVPixelBufferRef frame){
 [capture->condition lock];if(capture->latest)CVPixelBufferRelease(capture->latest);capture->latest=frame;capture->revision++;[capture changed];[capture->condition unlock];
}
static int notified(int fd){char data[16];ssize_t n=read(fd,data,sizeof(data));return n<0?0:(int)n;}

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

 // Sampling refuses a capture that never started, without waiting.
 capture=[YDLiveCapture new];pixel=NULL;
 assert(yd_capture_sample(capture)==0);
 assert(yd_capture_sampled(capture,&pixel,2,2)==-1&&pixel==NULL);

 // 沒有人等待時不通知；取不到影格之後，下一張只通知一次。
 int fds[2];assert(pipe(fds)==0&&fcntl(fds[0],F_SETFL,O_NONBLOCK)==0);
 yd_capture_notify(capture,fds[1]);
 arrive(capture,buffer(2,2));assert(notified(fds[0])==0);
 assert(yd_capture_take(capture,&pixel,2,2,error,sizeof(error))==1);CVPixelBufferRelease(pixel);
 assert(yd_capture_take(capture,&pixel,2,2,error,sizeof(error))==0);
 arrive(capture,buffer(2,2));arrive(capture,buffer(2,2));assert(notified(fds[0])==1);
 assert(yd_capture_take(capture,&pixel,2,2,error,sizeof(error))==1);CVPixelBufferRelease(pixel);

 // 取樣未完成時等待，完成後通知並移交影像，不留下參考。
 YDSnapshot *result=[YDSnapshot new];capture->sampling=[result retain];
 assert(yd_capture_sampled(capture,&pixel,2,2)==0);
 CVPixelBufferRef sampled=buffer(2,2);
 [capture->condition lock];result->buffer=CVPixelBufferRetain(sampled);result->done=YES;[capture changed];[capture->condition unlock];
 assert(notified(fds[0])==1);
 assert(yd_capture_sampled(capture,&pixel,2,2)==1&&pixel==sampled&&capture->sampling==nil);
 CVPixelBufferRelease(pixel);[result release];assert(CFGetRetainCount(sampled)==1);CVPixelBufferRelease(sampled);
 // 取樣期間有新影格時直接交付；較晚完成的取樣自行釋放。
 result=[YDSnapshot new];capture->sampling=[result retain];
 assert(yd_capture_sampled(capture,&pixel,2,2)==0);
 arrive(capture,buffer(2,2));assert(notified(fds[0])==1);
 assert(yd_capture_sampled(capture,&pixel,2,2)==1&&capture->sampling==nil&&[result retainCount]==1);
 CVPixelBufferRelease(pixel);[result release];
 // 取樣失敗時立即返回，改用一般截圖。
 result=[YDSnapshot new];result->done=YES;capture->sampling=result;
 assert(yd_capture_sampled(capture,&pixel,2,2)==-1&&pixel==NULL);

 // 等待期間擷取中斷也要通知；關閉後不可再寫入管線。
 assert(yd_capture_take(capture,&pixel,2,2,error,sizeof(error))==0);
 [capture stream:nil didStopWithError:[NSError errorWithDomain:@"test" code:1 userInfo:nil]];
 assert(notified(fds[0])==1);
 assert(yd_capture_take(capture,&pixel,2,2,error,sizeof(error))==-1&&error[0]);
 yd_capture_close(capture);
 capture=[YDLiveCapture new];yd_capture_notify(capture,fds[1]);[capture retain];
 assert(yd_capture_take(capture,&pixel,2,2,error,sizeof(error))==0);
 yd_capture_close(capture);
 [capture->condition lock];[capture changed];[capture->condition unlock];assert(notified(fds[0])==0);
 [capture release];

 capture=[YDLiveCapture new];
 [capture shutdown];
 pixel=NULL;
 assert(yd_capture_take(capture,&pixel,2,2,error,sizeof(error))==-1);
 assert(pixel==NULL);
 [capture release];
 return 0;
} }
