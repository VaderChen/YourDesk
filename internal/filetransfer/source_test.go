package filetransfer

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// kept 傳回目前保留的檔案與數量；到期關閉在另一個 goroutine 執行，須持有相同的鎖。
func (s *session) kept(name string) (*sourceFile, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sources[name], len(s.sources)
}

func sourceClosed(f *sourceFile) bool {
	_, err := f.Stat()
	return errors.Is(err, fs.ErrClosed)
}

// 保留已開啟的檔案只為了加快連續讀取；內容或路徑改變時仍須停止，且不可一直佔用檔案。
func TestReadReusesOpenSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, home := testSession(t)
		write := func(name, text string, modified time.Time) {
			t.Helper()
			full := filepath.Join(home, name)
			if err := errors.Join(os.MkdirAll(filepath.Dir(full), 0700), os.WriteFile(full, []byte(text), 0600), os.Chtimes(full, modified, modified)); err != nil {
				t.Fatal(err)
			}
		}
		version := time.Unix(1700000000, 0)
		read := func(name string, size int, modified time.Time) (string, error) {
			out, err := call(s, "read", map[string]any{"path": name, "size": size, "modified": modified.UTC().Format(time.RFC3339Nano)})
			if err != nil {
				return "", err
			}
			return out.(map[string]any)["data"].(string), nil
		}
		want := func(name string, size int, modified time.Time, reason string) *sourceFile {
			t.Helper()
			if _, err := read(name, size, modified); err != nil {
				t.Fatalf("%s：%v", reason, err)
			}
			f, _ := s.kept(name)
			return f
		}

		write("folder/file", "first", version)
		first := want("folder/file", 5, version, "第一次讀取")
		if again := want("folder/file", 5, version, "連續讀取"); again != first {
			t.Error("連續讀取重新開啟檔案")
		}

		// 內容在原處改變：立即停止，不等保留期限。
		write("folder/file", "other", version.Add(time.Second))
		if _, err := read("folder/file", 5, version); err == nil || !sourceClosed(first) {
			t.Error("來源已改變，仍沿用先前的檔案", err)
		}
		// 重新確認版本後可立即讀取新內容。
		want("folder/file", 5, version.Add(time.Second), "新版本")

		// 期限自開啟起算；持續讀取也要定期重新檢查整條路徑。
		if err := os.Rename(filepath.Join(home, "folder/file"), filepath.Join(home, "folder/moved")); err != nil {
			t.Fatal(err)
		}
		var err error
		for range 12 {
			time.Sleep(sourceReuse / 10)
			synctest.Wait()
			if _, err = read("folder/file", 5, version.Add(time.Second)); err != nil {
				break
			}
		}
		if err == nil {
			t.Error("路徑已不存在，期限過後仍可讀取")
		}
		if _, n := s.kept(""); n != 0 {
			t.Error("無效路徑仍保留檔案")
		}
	})
}

func TestReadReleasesOpenSources(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, home := testSession(t)
		open := func(name string) *sourceFile {
			t.Helper()
			if err := os.WriteFile(filepath.Join(home, name), []byte("data"), 0600); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(filepath.Join(home, name))
			if err != nil {
				t.Fatal(err)
			}
			mustCall(t, s, "read", map[string]any{"path": name, "size": 4, "modified": info.ModTime().UTC().Format(time.RFC3339Nano)})
			f, _ := s.kept(name)
			return f
		}

		idle := open("idle")
		time.Sleep(sourceReuse)
		synctest.Wait()
		if _, n := s.kept(""); !sourceClosed(idle) || n != 0 {
			t.Error("停止讀取後仍佔用檔案")
		}

		var many []*sourceFile
		for _, name := range strings.Split("abcdefgh", "") {
			many = append(many, open(name))
		}
		still := 0
		for _, f := range many {
			if !sourceClosed(f) {
				still++
			}
		}
		if _, n := s.kept(""); still != maxSources || n != maxSources {
			t.Errorf("同時保留 %d 個檔案，上限應為 %d", still, maxSources)
		}

		info, err := os.Stat(filepath.Join(home, "h"))
		if err != nil {
			t.Fatal(err)
		}
		mustCall(t, s, "remove", map[string]any{"path": "h", "size": 4, "modified": info.ModTime().UTC().Format(time.RFC3339Nano), "confirm": "h"})
		if _, n := s.kept(""); n != 0 {
			t.Error("刪除前沒有關閉檔案")
		}

		last := open("last")
		s.detach()
		if !sourceClosed(last) {
			t.Error("連線結束後仍佔用檔案")
		}
	})
}

// 較大的區塊仍須放得進一次指令回覆；上限只透過 stat 告知，清單不重複提供。
func TestReadBlockFitsReply(t *testing.T) {
	s, home := testSession(t)
	data := make([]byte, 3*maxBlock+5)
	for i := range data {
		data[i] = byte(i * 13)
	}
	if err := os.WriteFile(filepath.Join(home, "file"), data, 0600); err != nil {
		t.Fatal(err)
	}
	info := mustCall(t, s, "stat", map[string]any{"path": "file"}).(Entry)
	if info.Block != maxBlock {
		t.Fatalf("告知的上限為 %d", info.Block)
	}
	if out := mustCall(t, s, "list", map[string]any{}).(listResult); out.Entries[0].Block != 0 {
		t.Error("清單重複提供讀取上限")
	}
	var got []byte
	for len(got) < len(data) {
		out := mustCall(t, s, "read", map[string]any{"path": "file", "offset": len(got), "length": info.Block, "size": info.Size, "modified": info.Modified}).(map[string]any)
		block, err := base64.StdEncoding.DecodeString(out["data"].(string))
		if err != nil || len(block) == 0 {
			t.Fatal(len(block), err)
		}
		got = append(got, block...)
	}
	if !bytes.Equal(got, data) {
		t.Error("內容不符")
	}
}
