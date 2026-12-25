//go:build darwin && cgo

package clipboard

import (
	"errors"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const mountPrefix = "yourdesk-paste-"

// 程式遭終止後，貼上掛載仍在，但提供內容的本機連接埠已不存在；存取它的程式會一直等待。
// 只處理自己建立、且確定無人服務的掛載，其他執行中的 YourDesk 不受影響。
func removeOrphanedMounts() {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return
	}
	list := make([]unix.Statfs_t, n+8)
	if n, err = unix.Getfsstat(list, unix.MNT_NOWAIT); err != nil {
		return
	}
	mounted := map[string]bool{}
	for i := range list[:n] {
		mount := unix.ByteSliceToString(list[i].Mntonname[:])
		if !strings.HasPrefix(path.Base(mount), mountPrefix) || unix.ByteSliceToString(list[i].Fstypename[:]) != "webdav" {
			continue
		}
		source, err := url.Parse(unix.ByteSliceToString(list[i].Mntfromname[:]))
		if err != nil || source.Hostname() != "127.0.0.1" || !refusesConnections(source.Host) {
			mounted[path.Base(mount)] = true
			continue
		}
		unmountThenClose(mount, func() {})
		if mountListed(mount) {
			mounted[path.Base(mount)] = true
			continue
		}
		_ = os.Remove(mount)
	}
	// 只移除空目錄；剛建立、尚未掛載完成的目錄不處理。
	entries, _ := os.ReadDir(os.TempDir())
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), mountPrefix) || mounted[entry.Name()] {
			continue
		}
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > time.Hour {
			_ = os.Remove(filepath.Join(os.TempDir(), entry.Name()))
		}
	}
}

func refusesConnections(address string) bool {
	conn, err := net.DialTimeout("tcp4", address, time.Second)
	if err == nil {
		conn.Close()
	}
	return errors.Is(err, syscall.ECONNREFUSED)
}
