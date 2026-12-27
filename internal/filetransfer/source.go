package filetransfer

import (
	"errors"
	"os"
	"time"
)

const (
	// 下載以 4 KiB 為一塊；逐塊重新開啟各層資料夾，在資料夾很深、項目很多或系統忙碌時會明顯拖慢傳輸。
	// 期限自開啟起算，到期後的下一塊重新檢查整條路徑，也不會讓外接磁碟在下載後長時間無法退出。
	sourceReuse = time.Second
	maxSources  = 4 // 目前的下載，加上連線端提前讀取的小檔案。
)

// sourceFile 是下載中的來源檔；只在持有工作階段鎖時使用與關閉。
type sourceFile struct {
	*os.File
	expire *time.Timer
}

// matches 確認已開啟的檔案仍是要求的版本；每塊讀取前後都要檢查。
func (f *sourceFile) matches(size int64, modified string) (bool, error) {
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	return versionMatches(info, size, modified), nil
}

func versionMatches(info os.FileInfo, size int64, modified string) bool {
	return info.Mode().IsRegular() && info.Size() == size && info.ModTime().UTC().Format(time.RFC3339Nano) == modified
}

// source 傳回指定版本的來源檔；最近開啟過的檔案直接沿用，否則逐層檢查路徑後開啟。
func (s *session) source(name string, size int64, modified string) (*sourceFile, error) {
	if f := s.sources[name]; f != nil {
		if ok, err := f.matches(size, modified); err == nil && ok {
			return f, nil
		}
		s.closeSource(name) // 路徑上可能已是另一個檔案。
	}
	r, base, err := s.parent(name)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	before, err := r.Lstat(base)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("僅支援一般檔案")
	}
	opened, err := openRegular(r, base)
	if err != nil {
		return nil, err
	}
	f := &sourceFile{File: opened}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !versionMatches(info, size, modified) || !os.SameFile(before, info) {
		f.Close()
		return nil, errSourceChanged
	}
	if len(s.sources) >= maxSources {
		for other := range s.sources {
			s.closeSource(other)
			break
		}
	}
	if s.sources == nil {
		s.sources = make(map[string]*sourceFile, maxSources)
	}
	s.sources[name] = f
	f.expire = time.AfterFunc(sourceReuse, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.sources[name] == f {
			s.closeSource(name)
		}
	})
	return f, nil
}

func (s *session) closeSource(name string) {
	f := s.sources[name]
	delete(s.sources, name)
	f.expire.Stop()
	f.Close()
}

func (s *session) closeSources() {
	for name := range s.sources {
		s.closeSource(name)
	}
}
