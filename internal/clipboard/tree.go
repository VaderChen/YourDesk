package clipboard

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	maxTreeEntries = 4096
	// 夠大的檔案才值得各占一個檔案描述子；其餘合併存入單一快照檔。
	// 不到 cloneLarge 的檔案最多使用一半名額，數量再多也不會擠掉大檔案。
	cloneMinimum = 1 << 20
	cloneLarge   = 4 << 20
	cloneLimit   = 256
	// 逐檔複製共用一個緩衝區；io.Copy 預設的 32 KiB 會多出數倍的讀寫呼叫。
	treeCopyBuffer = 256 << 10
)

func validateTreeRoots(roots []fileEntry) error {
	if len(roots) == 0 || len(roots) > MaxFiles {
		return errors.New("目錄根項目數量無效")
	}
	names := map[string]bool{}
	for _, entry := range roots {
		key := strings.ToLower(entry.Name)
		if !safeName(entry.Name) || names[key] || entry.Size < 0 || entry.Size > MaxFileBytes || entry.Directory && entry.Size != 0 {
			return errors.New("目錄根項目清單無效")
		}
		names[key] = true
	}
	return nil
}
func safeTreePath(name string) bool {
	if len(name) > 1024 || strings.HasSuffix(name, "/") {
		return false
	}
	parts := strings.Split(name, "/")
	if len(parts) > 64 {
		return false
	}
	for _, part := range parts {
		if !safeName(part) {
			return false
		}
	}
	return true
}

var errTreeTooLarge = contentError{errors.New("傳輸總量超過 2 GiB")}
var errTreeUnsupported = contentError{errors.New("目錄含符號連結或特殊檔案，不支援傳輸")}

type treeWriter struct {
	file      *os.File
	remaining int64
	progress  func()
}

func (w *treeWriter) Write(data []byte) (int, error) {
	if int64(len(data)) > w.remaining {
		return 0, errTreeTooLarge
	}
	n, err := w.file.Write(data)
	w.remaining -= int64(n)
	if n > 0 && w.progress != nil {
		w.progress()
	}
	return n, err
}

type treeReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r treeReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(data)
}

// 先建立不可變的傳輸快照，不持續開啟所有子檔案，也不將整個目錄載入記憶體。
// 大型檔案優先使用檔案系統的瞬間副本，其餘內容依序存入 snapshot.file。
// 內容本身不符合限制時回傳 contentError；其他錯誤（例如檔案正在寫入）稍後可能恢復。
func prepareTree(ctx context.Context, paths []string, progress func()) (snapshot *pullSnapshot, err error) {
	var sourceInfos []os.FileInfo
	var roots []fileEntry
	for _, source := range paths {
		info, e := os.Lstat(source)
		if e != nil {
			return nil, e
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return nil, errTreeUnsupported
		}
		size := info.Size()
		if info.IsDir() {
			size = 0
		}
		sourceInfos = append(sourceInfos, info)
		roots = append(roots, fileEntry{Name: filepath.Base(filepath.Clean(source)), Size: size, Directory: info.IsDir()})
	}
	if err = validateTreeRoots(roots); err != nil {
		return nil, contentError{err}
	}
	archive, err := openTemporary("", snapshotPrefix+"*")
	if err != nil {
		return nil, err
	}
	snapshot = &pullSnapshot{file: archive}
	defer func() {
		if err != nil {
			snapshot.close()
			snapshot = nil
		}
	}()
	writer := &treeWriter{file: archive, remaining: MaxFileBytes, progress: progress}
	offset, clones := int64(0), 0
	var buffer []byte
	names := map[string]bool{}
	for i, source := range paths {
		// OpenRoot 約束所有子項目的存取範圍，避免掃描期間目錄被換成外部連結。
		base := filepath.Dir(filepath.Clean(source))
		walkStart := filepath.Base(filepath.Clean(source))
		if roots[i].Directory {
			base = source
			walkStart = "."
		}
		root, e := os.OpenRoot(base)
		if e != nil {
			return snapshot, e
		}
		actual, statErr := root.Stat(walkStart)
		if statErr != nil || !os.SameFile(sourceInfos[i], actual) {
			root.Close()
			return snapshot, errors.New("複製來源已變更")
		}
		e = fs.WalkDir(root.FS(), walkStart, func(local string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if e := ctx.Err(); e != nil {
				return e
			}
			info, e := entry.Info()
			if e != nil {
				return e
			}
			if !info.IsDir() && !info.Mode().IsRegular() {
				return errTreeUnsupported
			}
			name := local
			if roots[i].Directory {
				name = roots[i].Name
				if local != "." {
					name += "/" + local
				}
			}
			if !safeTreePath(name) || names[strings.ToLower(name)] {
				return contentError{fmt.Errorf("目錄含不相容或重複路徑：%s", name)}
			}
			names[strings.ToLower(name)] = true
			if len(snapshot.entries) == maxTreeEntries {
				return contentError{errors.New("目錄項目超過 4096 筆")}
			}
			if local == walkStart && (info.IsDir() != roots[i].Directory || !info.IsDir() && info.Size() != roots[i].Size) {
				return errors.New("複製來源已變更")
			}
			if info.IsDir() {
				snapshot.entries = append(snapshot.entries, pullEntry{Name: name, Directory: true})
				return nil
			}
			added := pullEntry{Name: name, Size: info.Size(), offset: offset}
			f, e := root.Open(filepath.FromSlash(local))
			if e != nil {
				return e
			}
			defer f.Close()
			actual, e := f.Stat()
			if e != nil {
				return e
			}
			if !os.SameFile(info, actual) {
				return errors.New("複製來源已變更")
			}
			limit := cloneLimit
			if info.Size() < cloneLarge {
				limit /= 2
			}
			if info.Size() >= cloneMinimum && clones < limit {
				if info.Size() > writer.remaining {
					return errTreeTooLarge
				}
				if clone, cloneErr := cloneFile(f); cloneErr == nil {
					added.clone = clone
				}
			}
			if added.clone == nil {
				if buffer == nil {
					buffer = make([]byte, treeCopyBuffer)
				}
				copied, e := io.CopyBuffer(writer, io.LimitReader(treeReader{ctx: ctx, reader: f}, info.Size()), buffer)
				if e != nil {
					return e
				}
				if copied != info.Size() {
					return io.EOF // 複製期間檔案變短。
				}
				offset += info.Size()
			} else {
				clones++
				writer.remaining -= info.Size()
				if progress != nil {
					progress()
				}
			}
			snapshot.entries = append(snapshot.entries, added) // 之後失敗時由 snapshot.close 一併釋放。
			actual, e = f.Stat()
			if e != nil {
				return e
			}
			if added.clone != nil {
				if copied, e := added.clone.Stat(); e != nil || copied.Size() != info.Size() {
					return errors.New("檔案在建立傳輸快照時已修改")
				}
			}
			if actual.Size() != info.Size() || !actual.ModTime().Equal(info.ModTime()) {
				return errors.New("檔案在建立傳輸快照時已修改")
			}
			return nil
		})
		root.Close()
		if e != nil {
			return snapshot, e
		}
	}
	return snapshot, nil
}

func extractTree(reader io.Reader, destination string, roots []fileEntry) error {
	destinationRoot, err := os.OpenRoot(destination)
	if err != nil {
		return err
	}
	defer destinationRoot.Close()
	expected := map[string]fileEntry{}
	for _, entry := range roots {
		expected[entry.Name] = entry
	}
	seen := map[string]bool{}
	directories := map[string]bool{}
	found := map[string]bool{}
	archive := tar.NewReader(reader)
	count := 0
	var total int64
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(header.Name, "/")
		if !safeTreePath(name) || seen[strings.ToLower(name)] {
			return errors.New("目錄封存含無效或重複路徑")
		}
		isDir := header.Typeflag == tar.TypeDir
		if !isDir && header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			return errors.New("目錄封存含不支援的項目")
		}
		if header.Size < 0 || header.Size > MaxFileBytes || isDir && header.Size != 0 {
			return errors.New("目錄項目大小無效")
		}
		count++
		total += header.Size
		if count > maxTreeEntries || total > MaxFileBytes {
			return errors.New("目錄項目數量或總量超出限制")
		}
		parent := path.Dir(name)
		if parent == "." {
			root, ok := expected[name]
			if !ok || root.Directory != isDir || !isDir && root.Size != header.Size {
				return errors.New("目錄封存與根項目清單不符")
			}
			found[name] = true
		} else if !directories[parent] {
			return errors.New("目錄封存缺少父目錄")
		}
		target := filepath.FromSlash(name)
		if isDir {
			if err = destinationRoot.Mkdir(target, 0700); err != nil {
				return err
			}
			directories[name] = true
		} else {
			file, err := destinationRoot.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return err
			}
			_, copyErr := io.CopyN(file, archive, header.Size)
			syncErr := file.Sync()
			closeErr := file.Close()
			if copyErr != nil {
				return copyErr
			}
			if syncErr != nil {
				return syncErr
			}
			if closeErr != nil {
				return closeErr
			}
		}
		seen[strings.ToLower(name)] = true
	}
	if len(found) != len(expected) {
		return errors.New("目錄封存缺少根項目")
	}
	return nil
}
