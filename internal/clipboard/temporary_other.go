//go:build !windows

package clipboard

import "os"

// 建立後立即移除檔名；內容仍可經由檔案讀寫，關閉或程式結束時由系統回收。
func openTemporary(dir, pattern string) (*os.File, error) {
	file, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return nil, err
	}
	if err = os.Remove(file.Name()); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func closeTemporary(file *os.File) { _ = file.Close() }
