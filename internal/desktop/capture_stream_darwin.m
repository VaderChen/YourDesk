#import <Foundation/Foundation.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <CoreVideo/CoreVideo.h>

// 傳回螢幕數，並填入各螢幕的編號、位置與尺寸（每個螢幕五個數字）；第一個必為主螢幕。
int yd_capture_displays(int *out, int limit) {
 CGDirectDisplayID ids[32];uint32_t count=0;
 if(CGGetActiveDisplayList(MIN(limit,32),ids,&count)!=kCGErrorSuccess)return 0;
 for(uint32_t i=0;i<count;i++,out+=5){
  CGRect bounds=CGDisplayBounds(ids[i]);
  out[0]=(int)ids[i];out[1]=bounds.origin.x;out[2]=bounds.origin.y;out[3]=bounds.size.width;out[4]=bounds.size.height;
 }
 return count;
}
int yd_capture_allowed(void) { return CGPreflightScreenCaptureAccess(); }

@interface YDLiveCapture : NSObject <SCStreamOutput,SCStreamDelegate> {
@public
 NSCondition *condition;
 SCStream *stream;
 SCContentFilter *filter; // 與 stream 相同的來源及格式，供靜止畫面取樣沿用。
 SCStreamConfiguration *config;
 dispatch_queue_t queue;
 CVPixelBufferRef latest;
 uint64_t revision,consumed;
 BOOL ready,closed;
 NSString *failure;
}
-(void)begin:(CGDirectDisplayID)display width:(int)w height:(int)h;
-(void)shutdown;
@end

@implementation YDLiveCapture
-(instancetype)init {if((self=[super init])){condition=[NSCondition new];queue=dispatch_queue_create("YourDesk.capture",DISPATCH_QUEUE_SERIAL);}return self;}
-(void)begin:(CGDirectDisplayID)display width:(int)w height:(int)h {
 [SCShareableContent getShareableContentExcludingDesktopWindows:NO onScreenWindowsOnly:YES completionHandler:^(SCShareableContent *content,NSError *err){
  @autoreleasepool {
   [condition lock];if(closed){[condition unlock];return;}
   SCDisplay *target=nil;for(SCDisplay *item in content.displays){if(item.displayID==display){target=item;break;}}
   if(err||!target){failure=[(err.localizedDescription?:@"找不到擷取螢幕") copy];ready=YES;[condition broadcast];[condition unlock];return;}
   filter=[[SCContentFilter alloc]initWithDisplay:target excludingWindows:@[]];
   config=[SCStreamConfiguration new];config.width=w;config.height=h;
   config.pixelFormat=kCVPixelFormatType_32BGRA;config.showsCursor=NO;config.capturesAudio=NO;
   config.minimumFrameInterval=CMTimeMake(1,60);
   // 下游最多同時持有兩張（等待與編碼中），另需一張最新畫面及系統寫入的緩衝區。
   config.queueDepth=5;config.colorSpaceName=kCGColorSpaceSRGB;
   stream=[[SCStream alloc]initWithFilter:filter configuration:config delegate:self];
   NSError *outputError=nil;
   if(![stream addStreamOutput:self type:SCStreamOutputTypeScreen sampleHandlerQueue:queue error:&outputError]){
    failure=[outputError.localizedDescription copy];ready=YES;[condition broadcast];[condition unlock];return;
   }
   [stream startCaptureWithCompletionHandler:^(NSError *startError){
    [condition lock];if(startError){[failure release];failure=[startError.localizedDescription copy];}
    ready=YES;BOOL stop=closed;[condition broadcast];[condition unlock];
    if(stop)[stream stopCaptureWithCompletionHandler:nil];
   }];
   [condition unlock];
  }
 }];
}
-(void)stream:(SCStream *)sender didOutputSampleBuffer:(CMSampleBufferRef)sample ofType:(SCStreamOutputType)type {
 if(type!=SCStreamOutputTypeScreen||!CMSampleBufferIsValid(sample))return;
 CFArrayRef attachments=CMSampleBufferGetSampleAttachmentsArray(sample,NO);
 if(!attachments||!CFArrayGetCount(attachments))return;
 NSDictionary *info=(NSDictionary *)CFArrayGetValueAtIndex(attachments,0);
 NSNumber *status=info[SCStreamFrameInfoStatus];
 [condition lock];
 if(!closed && status && status.integerValue==SCFrameStatusComplete){
  CVPixelBufferRef buffer=CMSampleBufferGetImageBuffer(sample);
  if(buffer){CVPixelBufferRetain(buffer);if(latest)CVPixelBufferRelease(latest);latest=buffer;revision++;[condition broadcast];}
 } else if(status && (status.integerValue==SCFrameStatusBlank || status.integerValue==SCFrameStatusSuspended)) {
  if(latest)CVPixelBufferRelease(latest);latest=NULL;
 }
 [condition unlock];
}
-(void)stream:(SCStream *)sender didStopWithError:(NSError *)err {
 [condition lock];[failure release];failure=[err.localizedDescription copy];[condition broadcast];[condition unlock];
}
-(void)shutdown {
 [condition lock];closed=YES;if(latest)CVPixelBufferRelease(latest);latest=NULL;[condition broadcast];[condition unlock];
 [stream removeStreamOutput:self type:SCStreamOutputTypeScreen error:nil];
 [stream stopCaptureWithCompletionHandler:nil];
}
-(void)dealloc {if(latest)CVPixelBufferRelease(latest);[stream release];[filter release];[config release];[failure release];[condition release];dispatch_release(queue);[super dealloc];}
@end

void *yd_capture_open(unsigned int display,int w,int h,char *error,int length){@autoreleasepool{
 if(@available(macOS 13.0,*)){
  YDLiveCapture *capture=[YDLiveCapture new];[capture begin:display width:w height:h];
  [capture->condition lock];NSDate *until=[NSDate dateWithTimeIntervalSinceNow:5];
  while(!capture->ready && [capture->condition waitUntilDate:until]){}
  BOOL ok=capture->ready&&!capture->failure;
  if(!ok)snprintf(error,length,"%s",capture->failure.UTF8String?:"啟動擷取逾時");
  [capture->condition unlock];if(!ok){[capture shutdown];[capture release];return NULL;}return capture;
 }
 snprintf(error,length,"ScreenCaptureKit 需要 macOS 13 以上");return NULL;
}}
int yd_capture_take(void *handle,void **out,int w,int h,char *error,int length){@autoreleasepool{
 *out=NULL;
 YDLiveCapture *capture=handle;[capture->condition lock];NSDate *until=[NSDate dateWithTimeIntervalSinceNow:0.1];
 while(!capture->closed&&!capture->failure&&(!capture->latest||capture->revision==capture->consumed)){
  if(![capture->condition waitUntilDate:until])break;
 }
 if(capture->failure||capture->closed){snprintf(error,length,"%s",capture->failure.UTF8String?:"擷取已結束");[capture->condition unlock];return -1;}
 CVPixelBufferRef buffer=capture->latest;
 if(!buffer||capture->revision==capture->consumed){[capture->condition unlock];return 0;}
 // 每張只交付一次，直接移交參考；不再多佔用一個擷取緩衝區。
 capture->latest=NULL;capture->consumed=capture->revision;[capture->condition unlock];
 if(CVPixelBufferGetWidth(buffer)!=w||CVPixelBufferGetHeight(buffer)!=h){CVPixelBufferRelease(buffer);snprintf(error,length,"擷取尺寸已改變");return -1;}
 *out=buffer;return 1;
}}
// 結果由完成區塊與等待端共同持有，內容以擷取器的 condition 保護；
// 等待端先離開時，較晚完成的影像隨最後一個參考釋放。
@interface YDSnapshot : NSObject {
@public
 BOOL done;
 CVPixelBufferRef buffer;
}
@end
@implementation YDSnapshot
-(void)dealloc {if(buffer)CVPixelBufferRelease(buffer);[super dealloc];}
@end

// 以持續擷取的來源與色彩設定取得目前畫面。取樣期間若持續擷取已有新影格，直接交付新影格，
// 不讓剛發生的更新等待取樣完成。返回 1 時 out 的參考移交呼叫端，0 表示須改用其他截圖方式。
int yd_capture_snapshot(void *handle,void **out,int w,int h){@autoreleasepool{
 *out=NULL;
 if(@available(macOS 14.0,*)){
  YDLiveCapture *capture=handle;[capture->condition lock];
  if(!capture->ready||capture->closed||capture->failure||!capture->filter||!capture->config){[capture->condition unlock];return 0;}
  YDSnapshot *result=[[YDSnapshot new] autorelease];
  // 已有尚未交付的新影格時，下方迴圈會直接取用，不必再要求系統截圖。
  if(!capture->latest||capture->revision==capture->consumed)[SCScreenshotManager captureSampleBufferWithFilter:capture->filter configuration:capture->config completionHandler:^(CMSampleBufferRef sample,NSError *err){
   CVPixelBufferRef image=!err&&sample?CMSampleBufferGetImageBuffer(sample):NULL;
   [capture->condition lock];
   if(image)result->buffer=CVPixelBufferRetain(image);
   result->done=YES;[capture->condition broadcast];[capture->condition unlock];
  }];
  NSDate *until=[NSDate dateWithTimeIntervalSinceNow:1];CVPixelBufferRef image=NULL;
  for(;;){
   if(capture->closed||capture->failure)break;
   if(capture->latest&&capture->revision!=capture->consumed){image=capture->latest;capture->latest=NULL;capture->consumed=capture->revision;break;}
   if(result->done){image=result->buffer;result->buffer=NULL;break;}
   if(![capture->condition waitUntilDate:until])break;
  }
  [capture->condition unlock];
  if(!image)return 0;
  if(CVPixelBufferGetWidth(image)!=(size_t)w||CVPixelBufferGetHeight(image)!=(size_t)h){CVPixelBufferRelease(image);return 0;}
  *out=image;return 1;
 }
 return 0;
}}
void yd_capture_close(void *handle){@autoreleasepool{YDLiveCapture *capture=handle;[capture shutdown];[capture release];}}
