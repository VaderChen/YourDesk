package filetransfer

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

func queryAvailableSpace(directory *os.Root, _ uint64) (uint64, bool) {
	name, err := windows.UTF16PtrFromString(directory.Name())
	if err != nil {
		return 0, false
	}
	var free, total uint64
	if err = windows.GetDiskFreeSpaceEx(name, &free, &total, nil); err != nil || total == 0 {
		return 0, false
	}
	return free, true
}

// NoSpace 判斷寫入失敗是否因為空間或配額用完。
func NoSpace(err error) bool {
	return errors.Is(err, ErrNoSpace) || errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL) || errors.Is(err, windows.ERROR_DISK_QUOTA_EXCEEDED)
}
