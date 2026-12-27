//go:build darwin && cgo

package filetransfer

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <fcntl.h>
#include <string.h>
#include <sys/param.h>

static long long yourdeskReclaimableSpace(int fd) {
	char path[MAXPATHLEN];
	long long value = 0;
	if (fcntl(fd, F_GETPATH, path) != 0) return 0;
	CFURLRef url = CFURLCreateFromFileSystemRepresentation(NULL, (const UInt8 *)path, strlen(path), true);
	if (!url) return 0;
	CFNumberRef number = NULL;
	if (CFURLCopyResourcePropertyForKey(url, kCFURLVolumeAvailableCapacityForImportantUsageKey, &number, NULL) && number) {
		CFNumberGetValue(number, kCFNumberLongLongType, &value);
		CFRelease(number);
	}
	CFRelease(url);
	return value > 0 ? value : 0;
}
*/
import "C"

import "os"

// macOS 會在需要時自動釋放快取與本機快照；只看目前的剩餘空間會誤擋放得下的檔案。
func reclaimableSpace(directory *os.File) uint64 {
	return uint64(C.yourdeskReclaimableSpace(C.int(directory.Fd())))
}
