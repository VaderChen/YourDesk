//go:build darwin && cgo

package clipboard

/*
#cgo LDFLAGS: -framework Cocoa -framework ImageIO
#cgo CFLAGS: -x objective-c
#import <Cocoa/Cocoa.h>
#import <ImageIO/ImageIO.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
static NSString *yd_clip_name;
// 具名剪貼簿只供測試使用，避免動到使用者的剪貼簿；傳入空指標時恢復系統剪貼簿。
static void yd_clip_use(const char *name) {
 @autoreleasepool {
  if (yd_clip_name) { [[NSPasteboard pasteboardWithName:yd_clip_name] releaseGlobally]; [yd_clip_name release]; }
  yd_clip_name=name?[[NSString alloc] initWithUTF8String:name]:nil;
 }
}
static NSPasteboard *yd_clip_board(void) {
 return yd_clip_name?[NSPasteboard pasteboardWithName:yd_clip_name]:[NSPasteboard generalPasteboard];
}
static long long yd_clip_revision(void) {
 @autoreleasepool { return yd_clip_board().changeCount; }
}
// 圖片動輒數十 MB。系統配置器釋放大區塊後仍會留住，每複製一張圖片就再多留一份；
// 改為直接向系統要求與歸還。開頭一頁記錄總長度；未寫入的部分不佔用實體記憶體。
#define YD_CLIP_PAGE 16384
#define YD_CLIP_RESERVE (64ul<<20)
static void *yd_clip_allocate(CFIndex size, CFOptionFlags hint, void *info) {
 size_t length=((size_t)size+2*YD_CLIP_PAGE-1)&~(size_t)(YD_CLIP_PAGE-1);
 // 逐步變大的輸出通常不必搬移；只有小物件的配置不必保留這麼多位址。
 if (size>1024 && length<YD_CLIP_RESERVE) length=YD_CLIP_RESERVE;
 char *base=mmap(NULL,length,PROT_READ|PROT_WRITE,MAP_ANON|MAP_PRIVATE,-1,0);
 if (base==MAP_FAILED) return NULL;
 *(size_t *)base=length;
 return base+YD_CLIP_PAGE;
}
static void yd_clip_deallocate(void *block, void *info) {
 char *base=(char *)block-YD_CLIP_PAGE;
 munmap(base,*(size_t *)base);
}
static void *yd_clip_reallocate(void *block, CFIndex size, CFOptionFlags hint, void *info) {
 size_t capacity=*(size_t *)((char *)block-YD_CLIP_PAGE)-YD_CLIP_PAGE;
 if ((size_t)size<=capacity) return block;
 void *larger=yd_clip_allocate(size+size/2,hint,info);
 if (larger) { memcpy(larger,block,capacity); yd_clip_deallocate(block,info); }
 return larger;
}
static CFAllocatorRef yd_clip_memory(void) {
 static CFAllocatorRef memory;
 static dispatch_once_t once;
 dispatch_once(&once,^{
  CFAllocatorContext context={0,NULL,NULL,NULL,NULL,yd_clip_allocate,yd_clip_reallocate,yd_clip_deallocate,NULL};
  memory=CFAllocatorCreate(kCFAllocatorDefault,&context);
 });
 return memory;
}
// 轉換結果與 NSBitmapImageRep 的內建轉換相同，保留色彩描述檔、深度、透明度與解析度；
// TIFF 使用無損的 LZW 壓縮，因為內容會一直留在本程序，直到剪貼簿換成其他內容。
static NSData *yd_clip_encode(NSBitmapImageRep *rep, CFStringRef type) {
 CGImageRef image=rep.CGImage;
 if (!image || rep.size.width<=0 || rep.size.height<=0) return nil;
 CFMutableDataRef data=CFDataCreateMutable(yd_clip_memory(),0);
 if (!data) return nil;
 CGImageDestinationRef output=CGImageDestinationCreateWithData(data,type,1,NULL);
 BOOL ok=NO;
 if (output) {
  CGImageDestinationAddImage(output,image,(CFDictionaryRef)@{
   (id)kCGImagePropertyDPIWidth:@(rep.pixelsWide*72.0/rep.size.width),
   (id)kCGImagePropertyDPIHeight:@(rep.pixelsHigh*72.0/rep.size.height),
   (id)kCGImagePropertyTIFFDictionary:@{(id)kCGImagePropertyTIFFCompression:@(NSTIFFCompressionLZW)}});
  ok=CGImageDestinationFinalize(output);
  CFRelease(output);
 }
 if (!ok) { CFRelease(data); return nil; }
 return [(NSData *)data autorelease];
}
typedef struct { long long revision; int items,fileURLs,remote; } YDClipFileState;
// 僅檢查格式宣告；不讀取延遲提供的內容，也不觸發檔案傳輸。
static YDClipFileState yd_clip_file_state(void) {
 @autoreleasepool {
  NSPasteboard *board=yd_clip_board();
  YDClipFileState state={.revision=board.changeCount,.remote=[board.types containsObject:@"com.apple.is-remote-clipboard"]};
  for (NSPasteboardItem *item in board.pasteboardItems) {
   state.items++;
   if ([item.types containsObject:NSPasteboardTypeFileURL]) state.fileURLs++;
  }
  return state;
 }
}
static const void *yd_clip_bytes(void *data) { return ((NSData *)data).bytes; }
static void yd_clip_release(void *data) { @autoreleasepool { [(NSData *)data release]; } }
// 傳回的 NSData 由呼叫端以 yd_clip_release 釋放。
// 內容超過限制時 length 為 -1：再次讀取的結果相同，呼叫端不應重試。
static void *yd_clip_read(int *kind, int *length, int textOnly) {
 @autoreleasepool {
  NSPasteboard *board=yd_clip_board();
  // Apple 跨裝置剪貼簿不是本機新複製；重新送出會將檔案退化成檔名文字並形成回傳循環。
  if ([board.types containsObject:@"com.apple.is-remote-clipboard"]) return NULL;
  NSData *data=nil;
  if(textOnly && ([board.types containsObject:NSPasteboardTypeFileURL] || [board.types containsObject:NSPasteboardTypePNG] || [board.types containsObject:NSPasteboardTypeTIFF])){*kind=4;return NULL;}
  NSArray *urls=nil;
  if ([board.types containsObject:NSPasteboardTypeFileURL]) {
   *kind=3;
   urls=[board readObjectsForClasses:@[[NSURL class]] options:@{NSPasteboardURLReadingFileURLsOnlyKey:@YES}];
   if(!urls.count)return NULL;
  }
  if (urls.count) {
   *kind=3;
   if (urls.count>64) { *length=-1; return NULL; }
   NSMutableArray *paths=[NSMutableArray array];
   for (NSURL *url in urls) { if (url.path) [paths addObject:url.path]; }
   data=[NSJSONSerialization dataWithJSONObject:paths options:0 error:nil]; *kind=3;
  } else if ([board.types containsObject:NSPasteboardTypePNG] || [board.types containsObject:NSPasteboardTypeTIFF]) {
   *kind=2;
   data=[board dataForType:NSPasteboardTypePNG];
   if (!data) {
    NSData *tiff=[board dataForType:NSPasteboardTypeTIFF];
    if (tiff.length>134217728) { *length=-1; return NULL; }
    NSBitmapImageRep *rep=[NSBitmapImageRep imageRepWithData:tiff];
    if (!rep || rep.pixelsWide<1 || rep.pixelsHigh<1) return NULL;
    if ((long long)rep.pixelsWide*rep.pixelsHigh>33554432) { *length=-1; return NULL; }
    data=yd_clip_encode(rep,CFSTR("public.png"));
   }
   if (data.length>33554432) { *length=-1; return NULL; }
   *kind=2;
  } else {
   NSString *text=[board stringForType:NSPasteboardTypeString];
   if (!text) return NULL;
   *kind=1;
   if ([text lengthOfBytesUsingEncoding:NSUTF8StringEncoding]>1048576) { *length=-1; return NULL; }
   data=[text dataUsingEncoding:NSUTF8StringEncoding]; *kind=1;
  }
  if (!data || data.length>33554432) return NULL;
  *length=(int)data.length;
  return [data retain];
 }
}
static int yd_clip_write(int kind, const void *bytes, int length) {
 @autoreleasepool {
  // 剪貼簿會留住這份資料，因此只在這裡複製一次。
  CFMutableDataRef copy=CFDataCreateMutable(kind==2?yd_clip_memory():NULL,0);
  if (!copy) return 0;
  CFDataAppendBytes(copy,bytes,length);
  NSData *data=[(NSData *)copy autorelease];
  NSPasteboard *board=yd_clip_board();
  if (kind==1) {
   NSString *text=[[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
   if (!text) return 0;
   [board prepareForNewContentsWithOptions:NSPasteboardContentsCurrentHostOnly]; BOOL ok=[board setString:text forType:NSPasteboardTypeString]; [text release]; return ok;
  }
  if (kind==2) {
   NSBitmapImageRep *rep=[NSBitmapImageRep imageRepWithData:data];
   if(!rep)return 0;
   NSData *tiff=yd_clip_encode(rep,CFSTR("public.tiff"));
   [board prepareForNewContentsWithOptions:NSPasteboardContentsCurrentHostOnly];
   BOOL ok=[board setData:data forType:NSPasteboardTypePNG];
   if(tiff)[board setData:tiff forType:NSPasteboardTypeTIFF];
   return ok;
  }
  NSArray *paths=[NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
  if (![paths isKindOfClass:[NSArray class]] || !paths.count) return 0;
  NSMutableArray *urls=[NSMutableArray array];
  for (NSString *path in paths) [urls addObject:[NSURL fileURLWithPath:path]];
  [board prepareForNewContentsWithOptions:NSPasteboardContentsCurrentHostOnly]; return [board writeObjects:urls];
 }
}
*/
import "C"
import (
	"encoding/json"
	"fmt"
	"unsafe"
	"yourdesk/internal/authlog"
)

func traceNativeFileClipboard(offer string, expected int) {
	if !authlog.IsEnabled() {
		return
	}
	state := C.yd_clip_file_state()
	traceClipboard("mac-pasteboard-formats", offer, map[string]any{
		"revision": int64(state.revision), "items": int(state.items),
		"fileURLs": int(state.fileURLs), "expected": expected, "remoteClipboard": state.remote != 0,
	})
}

// usePasteboard 只供測試使用：改用具名剪貼簿，傳入空字串時恢復系統剪貼簿。
func usePasteboard(name string) {
	if name == "" {
		C.yd_clip_use(nil)
		return
	}
	text := C.CString(name)
	defer C.free(unsafe.Pointer(text))
	C.yd_clip_use(text)
}

func nativeRevision() int64            { return int64(C.yd_clip_revision()) }
func readContent() (content, error)    { return readNativeContent(false) }
func readLegacyText() (content, error) { return readNativeContent(true) }
func readNativeContent(textOnly bool) (content, error) {
	var kind, size C.int
	flag := C.int(0)
	if textOnly {
		flag = 1
	}
	ptr := C.yd_clip_read(&kind, &size, flag)
	if ptr == nil {
		if kind == 4 {
			return content{Kind: "unsupported"}, nil
		}
		if size < 0 {
			return content{}, contentError{fmt.Errorf("剪貼簿內容超過大小或數量限制")}
		}
		if kind != 0 {
			return content{}, fmt.Errorf("剪貼簿內容格式無效")
		}
		return content{}, nil
	}
	data := C.GoBytes(C.yd_clip_bytes(ptr), size)
	C.yd_clip_release(ptr)
	switch kind {
	case 1:
		return content{Kind: "text", Data: data}, nil
	case 2:
		return content{Kind: "image", Data: data}, nil
	case 3:
		var paths []string
		if err := json.Unmarshal(data, &paths); err != nil {
			return content{}, err
		}
		return content{Kind: "files", Paths: paths}, nil
	}
	return content{}, nil
}
func writeContent(value content) error {
	kind := C.int(1)
	data := value.Data
	if value.Kind == "image" {
		kind = 2
	}
	if value.Kind == "files" {
		kind = 3
		var err error
		data, err = json.Marshal(value.Paths)
		if err != nil {
			return err
		}
	}
	if C.yd_clip_write(kind, unsafe.Pointer(unsafe.SliceData(data)), C.int(len(data))) == 0 {
		return fmt.Errorf("系統未接受剪貼簿內容")
	}
	return nil
}
