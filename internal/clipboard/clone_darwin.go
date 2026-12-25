package clipboard

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// cloneFile 以 APFS 寫入時複製建立當下內容的副本，不讀寫檔案內容，也不占額外空間。
// 不同磁碟、不支援的檔案系統與尚未下載的雲端檔案會返回錯誤，由呼叫端改為複製內容。
func cloneFile(source *os.File) (*os.File, error) {
	info, err := source.Stat()
	if err != nil {
		return nil, err
	}
	const dataless = 0x40000000 // SF_DATALESS：內容仍在雲端，副本無法代為下載。
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Flags&dataless != 0 {
		return nil, errors.New("檔案內容不在本機")
	}
	name := filepath.Join(os.TempDir(), snapshotPrefix+pullID())
	if err = unix.Fclonefileat(int(source.Fd()), unix.AT_FDCWD, name, unix.CLONE_NOFOLLOW); err != nil {
		return nil, err
	}
	clone, err := os.Open(name)
	// 副本會沿用來源的「已鎖定」旗標，須先清除才能移除檔名。
	if removeErr := os.Remove(name); removeErr != nil {
		_ = unix.Chflags(name, 0)
		if removeErr = os.Remove(name); removeErr != nil {
			err = errors.Join(err, removeErr)
		}
	}
	if err != nil {
		if clone != nil {
			clone.Close()
		}
		return nil, err
	}
	return clone, nil
}
