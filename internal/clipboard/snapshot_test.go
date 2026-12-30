package clipboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func snapshotContent(t *testing.T, snapshot *pullSnapshot, name string) []byte {
	t.Helper()
	for _, entry := range snapshot.entries {
		if entry.Name == name {
			data := make([]byte, entry.Size)
			// 分段讀取，確認位置計算正確。
			for offset := 0; offset < len(data); {
				end := min(offset+1<<20, len(data))
				n, err := snapshot.readAt(entry, data[offset:end], int64(offset))
				if n != end-offset {
					t.Fatalf("%s 於 %d 讀到 %d：%v", name, offset, n, err)
				}
				offset = end
			}
			return data
		}
	}
	t.Fatalf("快照缺少 %s", name)
	return nil
}

func TestSnapshotKeepsContentAtCopyTime(t *testing.T) {
	root := filepath.Join(t.TempDir(), "資料夾")
	files := map[string]int{"a-small.bin": 1000, "b-large.bin": cloneMinimum + 7, "c-empty.bin": 0, "d-small.bin": 70_001, "sub/e-large.bin": 2*cloneMinimum + 1, "sub/f-small.bin": 5}
	want := map[string][]byte{}
	for name, size := range files {
		data := make([]byte, size)
		for i := range data {
			data[i] = byte(i*13 + i>>9 + size)
		}
		want[name] = data
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := prepareTree(context.Background(), []string{root}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.close()
	if err := validatePullEntries(snapshot.entries); err != nil || len(snapshot.entries) != len(files)+2 {
		t.Fatalf("%d 項：%v", len(snapshot.entries), err)
	}
	for _, entry := range snapshot.entries {
		if entry.clone != nil && entry.Size < cloneMinimum {
			t.Fatalf("小檔案不應各占一個檔案描述子：%s", entry.Name)
		}
	}
	// 之後改寫、截短或刪除來源，都不影響已複製的內容。
	large := filepath.Join(root, "b-large.bin")
	file, err := os.OpenFile(large, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteAt(bytes.Repeat([]byte{0xff}, 1<<20), 0); err != nil {
		t.Fatal(err)
	}
	file.Close()
	if err = os.Truncate(filepath.Join(root, "sub", "e-large.bin"), 3); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(root, "d-small.bin")); err != nil {
		t.Fatal(err)
	}
	for name, data := range want {
		if !bytes.Equal(snapshotContent(t, snapshot, "資料夾/"+name), data) {
			t.Fatalf("%s 的內容不是複製當下的內容", name)
		}
	}
}

// 大量小檔案不得用完瞬間副本的名額，否則之後的大檔案會改成讀寫整份內容。
func TestSnapshotKeepsClonesForLargeFiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "資料夾")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	for i := range cloneLimit/2 + 5 {
		path := filepath.Join(root, fmt.Sprintf("a-%03d.bin", i))
		if err := os.WriteFile(path, []byte{byte(i)}, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, cloneMinimum); err != nil {
			t.Fatal(err)
		}
	}
	large := filepath.Join(root, "z-large.bin")
	if err := os.WriteFile(large, []byte("large"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(large, cloneLarge); err != nil {
		t.Fatal(err)
	}
	probe, err := os.Open(large)
	if err != nil {
		t.Fatal(err)
	}
	clone, err := cloneFile(probe)
	probe.Close()
	if err != nil {
		t.Skip("此檔案系統沒有瞬間副本：", err)
	}
	clone.Close()
	snapshot, err := prepareTree(context.Background(), []string{root}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.close()
	small, kept := 0, false
	for i, entry := range snapshot.entries[1:] {
		if entry.Size == cloneLarge {
			kept = entry.clone != nil
			continue
		}
		if entry.clone != nil {
			small++
		}
		data := make([]byte, 2)
		if n, err := snapshot.readAt(entry, data, 0); n != 2 || data[0] != byte(i) || data[1] != 0 {
			t.Fatalf("%s 的內容不同：%v %v", entry.Name, data, err)
		}
	}
	if small != cloneLimit/2 || !kept {
		t.Fatalf("小檔案用了 %d 個副本，大檔案使用副本：%v", small, kept)
	}
}

func TestSnapshotRejectsMoreThanLimit(t *testing.T) {
	dir := t.TempDir()
	var paths []string
	for _, name := range []string{"a.bin", "b.bin"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		// 稀疏檔不占空間；兩個各 1.5 GiB，合計超過 2 GiB。
		if err := os.Truncate(path, 3<<29); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	probe, err := os.Open(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	clone, err := cloneFile(probe)
	probe.Close()
	if err != nil {
		t.Skip("此檔案系統沒有瞬間副本，避免在測試中寫入大量資料")
	}
	clone.Close()
	if snapshot, err := prepareTree(context.Background(), paths, nil); !errors.Is(err, errTreeTooLarge) || snapshot != nil {
		t.Fatalf("超過上限仍建立快照：%v", err)
	}
}

func TestCloneLeavesNoFileEvenWhenSourceIsLocked(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("僅 macOS 使用瞬間副本")
	}
	source := filepath.Join(t.TempDir(), "locked.bin")
	if err := os.WriteFile(source, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-72 * time.Hour)
	_ = os.Chtimes(source, old, old)
	unlock := lockFile(t, source)
	defer unlock()
	t.Setenv("TMPDIR", t.TempDir())
	file, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	clone, err := cloneFile(file)
	if err != nil {
		t.Skip("此檔案系統沒有瞬間副本：", err)
	}
	defer clone.Close()
	data := make([]byte, 7)
	if _, err := clone.ReadAt(data, 0); err != nil || string(data) != "content" {
		t.Fatalf("%q %v", data, err)
	}
	if entries, _ := os.ReadDir(os.TempDir()); len(entries) != 0 {
		t.Fatalf("副本仍留有檔名：%v", entries)
	}
}
