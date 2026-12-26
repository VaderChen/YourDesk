package remotedata

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSearchContentBoundsAndIsolation(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"first.txt":  strings.Repeat("a", 65530) + "needle" + "ignored",
		"beyond.txt": strings.Repeat("a", 65536) + "needle",
		"binary.txt": "needle\x00", "invalid.txt": "needle\xff",
		"short.txt": "tiny", "empty.txt": "", "child/hit.txt": "needle",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	wantSkipped := 1
	if err := os.Symlink(filepath.Join(dir, "first.txt"), filepath.Join(dir, "link.txt")); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		t.Logf("Windows symlink privilege unavailable; other search checks still run: %v", err)
		wantSkipped = 0
	}
	result, err := search(context.Background(), dir, Search{Query: ".TXT", Content: "needle"})
	if err != nil {
		t.Fatal(err)
	}
	out := result.(map[string]any)
	var paths []string
	for _, entry := range out["entries"].([]Entry) {
		path, _ := filepath.Rel(dir, entry.Path)
		paths = append(paths, filepath.ToSlash(path))
	}
	slices.Sort(paths)
	if !slices.Equal(paths, []string{"child/hit.txt", "first.txt"}) || out["truncated"] != true || out["skipped"] != wantSkipped {
		t.Fatalf("search leaked stale/binary/out-of-bound content: %#v", out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := search(ctx, dir, Search{Content: "needle"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled search: %v", err)
	}
}

func searchTree(t *testing.T, files ...string) string {
	t.Helper()
	home := t.TempDir()
	for _, name := range files {
		path := filepath.Join(home, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func foundNames(t *testing.T, home string, result any) (names []string) {
	t.Helper()
	for _, entry := range result.(map[string]any)["entries"].([]Entry) {
		name, err := filepath.Rel(home, entry.Path)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, filepath.ToSlash(name))
	}
	return names
}

// 龐大的資料夾不論排在前後，都不能用完額度而遺漏其他資料夾的淺層檔案。
func TestSearchVisitsShallowFoldersFirst(t *testing.T) {
	previous := searchVisits
	t.Cleanup(func() { searchVisits = previous })
	searchVisits = 60
	files := []string{"middle/one/report.txt"}
	for _, big := range []string{"a-big", "z-big"} {
		for i := range 100 {
			files = append(files, fmt.Sprintf("%s/one/two/item-%03d", big, i))
		}
	}
	home := searchTree(t, files...)
	result, err := search(context.Background(), home, Search{Query: "report"})
	if err != nil {
		t.Fatal(err)
	}
	if names := foundNames(t, home, result); !slices.Equal(names, []string{"middle/one/report.txt"}) {
		t.Fatalf("found %v", names)
	}
	out := result.(map[string]any)
	if out["truncated"] != true || out["visited"] != searchVisits {
		t.Fatalf("limits not reported: %#v", out)
	}
}

func TestSearchDepthAndLimit(t *testing.T) {
	home := searchTree(t, "a/match-1", "a/b/match-2", "a/b/c/match-3")
	for _, tc := range []struct {
		in        Search
		want      []string
		truncated bool
	}{
		{Search{Query: "match", Depth: 2}, []string{"a/match-1"}, true},
		{Search{Query: "match", Depth: 4}, []string{"a/match-1", "a/b/match-2", "a/b/c/match-3"}, false},
		{Search{Query: "match", Depth: 4, Limit: 2}, []string{"a/match-1", "a/b/match-2"}, true},
		{Search{Query: "match", Path: "a/b"}, []string{"a/b/match-2", "a/b/c/match-3"}, false},
	} {
		result, err := search(context.Background(), home, tc.in)
		if err != nil {
			t.Fatal(err)
		}
		if names := foundNames(t, home, result); !slices.Equal(names, tc.want) || result.(map[string]any)["truncated"] != tc.truncated {
			t.Fatalf("%+v found %v: %#v", tc.in, names, result)
		}
	}
	if _, err := search(context.Background(), home, Search{Path: "a/match-1"}); err == nil {
		t.Fatal("file accepted as search folder")
	}
}

// macOS 等待使用者允許存取時，開啟資料夾會停住；仍須在期限內回傳其他位置的結果。
func TestSearchReturnsFoundEntriesWhenFolderBlocks(t *testing.T) {
	previousTimeout, previousOpen := searchTimeout, openSearchDirectory
	release := make(chan struct{})
	searchTimeout = 100 * time.Millisecond
	openSearchDirectory = func(root *os.Root, name string) (*os.File, error) {
		if name == "blocked" {
			<-release
		}
		return previousOpen(root, name)
	}
	t.Cleanup(func() {
		close(release)
		for range cap(searchSlots) { // 等背景搜尋全部結束再還原。
			searchSlots <- struct{}{}
		}
		for range cap(searchSlots) {
			<-searchSlots
		}
		searchTimeout, openSearchDirectory = previousTimeout, previousOpen
	})
	home := searchTree(t, "report.txt", "blocked/report.txt")
	for range cap(searchSlots) {
		result, err := search(context.Background(), home, Search{Query: "report"})
		if err != nil {
			t.Fatal(err)
		}
		if names := foundNames(t, home, result); !slices.Equal(names, []string{"report.txt"}) || result.(map[string]any)["truncated"] != true {
			t.Fatalf("found %v: %#v", names, result)
		}
	}
	if _, err := search(context.Background(), home, Search{Query: "report"}); err == nil {
		t.Fatal("blocked searches accumulate without a limit")
	}
}

func TestReadSearchContentGrowthAndReuse(t *testing.T) {
	var scratch []byte
	for _, size := range []int{1, 70000, 17, 0, 65536, 512} {
		data := bytes.Repeat([]byte{'x'}, size)
		// A deliberately stale size hint must not truncate a growing file.
		result, err := readSearchContent(bytes.NewReader(data), scratch, 0)
		if err != nil || !bytes.Equal(result, data[:min(size, 65536)]) || cap(result) > 65536 {
			t.Fatalf("size=%d len=%d cap=%d err=%v", size, len(result), cap(result), err)
		}
		scratch = result
	}
	failure := errors.New("read failure")
	if _, err := readSearchContent(io.MultiReader(strings.NewReader("partial"), failingReader{failure}), scratch, 0); !errors.Is(err, failure) {
		t.Fatalf("read failure hidden: %v", err)
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

func BenchmarkSearchContent(b *testing.B) {
	for _, size := range []int{128, 65536} {
		b.Run(fmt.Sprintf("100Files_%dB", size), func(b *testing.B) {
			dir := b.TempDir()
			data := bytes.Repeat([]byte{'x'}, size)
			for i := 0; i < 100; i++ {
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file-%03d.txt", i)), data, 0600); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				result, err := search(context.Background(), dir, Search{Content: "missing"})
				if err != nil || result.(map[string]any)["visited"] != 100 {
					b.Fatal(result, err)
				}
			}
		})
	}
}
