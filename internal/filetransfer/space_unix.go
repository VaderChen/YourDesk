//go:build darwin || linux

package filetransfer

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// 每個檔案開始前都會呼叫。查詢可釋放的空間約需數毫秒，剩餘空間足夠 needed 時略過。
func queryAvailableSpace(directory *os.Root, needed uint64) (uint64, bool) {
	f, err := directory.Open(".")
	if err != nil {
		return 0, false
	}
	defer f.Close()
	var info unix.Statfs_t
	if err = unix.Fstatfs(int(f.Fd()), &info); err != nil || info.Blocks == 0 {
		return 0, false
	}
	free := uint64(info.Bavail) * uint64(info.Bsize)
	if free < needed {
		free = max(free, reclaimableSpace(f))
	}
	return free, true
}

// NoSpace 判斷寫入失敗是否因為空間或配額用完。
func NoSpace(err error) bool {
	return errors.Is(err, ErrNoSpace) || errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}
