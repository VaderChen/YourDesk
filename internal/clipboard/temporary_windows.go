package clipboard

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// Windows 不能移除開啟中的檔名，改由系統在最後一個控制代碼關閉時刪除，包含程式遭終止。
func openTemporary(dir, pattern string) (*os.File, error) {
	if dir == "" {
		dir = os.TempDir()
	}
	name := strings.TrimSuffix(pattern, "*") + pullID()
	file, err := os.OpenFile(filepath.Join(dir, name), os.O_RDWR|os.O_CREATE|os.O_EXCL|windows.O_FILE_FLAG_DELETE_ON_CLOSE, 0600)
	if err == nil {
		return file, nil
	}
	// 少數檔案系統不支援關閉時刪除；仍可複製，只在正常結束時清理。
	return os.CreateTemp(dir, pattern)
}

func closeTemporary(file *os.File) {
	_ = file.Close()
	_ = os.Remove(file.Name())
}
