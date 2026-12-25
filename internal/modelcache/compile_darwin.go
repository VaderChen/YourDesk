//go:build darwin && cgo

package modelcache

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework CoreML
#import <CoreML/CoreML.h>
#include <stdlib.h>
// 成功時傳回編譯結果的位置，失敗時傳回錯誤說明；兩者都由呼叫端釋放。
static char *yd_model_compile(const char *source, char **error) {
 @autoreleasepool {
  NSError *err = nil;
  NSURL *url = [MLModel compileModelAtURL:[NSURL fileURLWithPath:@(source)] error:&err];
  if (url) return strdup(url.fileSystemRepresentation);
  *error = strdup(err.localizedDescription.UTF8String ?: "Core ML error");
  return NULL;
 }
}
*/
import "C"
import (
	"errors"
	"unsafe"
)

func compile(source string) (string, error) {
	path := C.CString(source)
	defer C.free(unsafe.Pointer(path))
	var message *C.char
	compiled := C.yd_model_compile(path, &message)
	if compiled == nil {
		defer C.free(unsafe.Pointer(message))
		return "", errors.New(C.GoString(message))
	}
	defer C.free(unsafe.Pointer(compiled))
	return C.GoString(compiled), nil
}
