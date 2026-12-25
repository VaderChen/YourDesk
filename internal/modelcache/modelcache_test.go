//go:build darwin && cgo

package modelcache

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const testModel = "QuickSRNetSmall_2x.mlpackage"

var testFiles = os.DirFS("../superres")

func loaded(t *testing.T, root string) string {
	t.Helper()
	var path string
	if err := loadFrom(root, testFiles, testModel, func(p string) error { path = p; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"weights/weight.bin", "model.mil", "coremldata.bin"} {
		if info, err := os.Stat(filepath.Join(path, name)); err != nil || info.Size() == 0 {
			t.Fatalf("編譯結果不完整：%s %v", name, err)
		}
	}
	return path
}

func stored(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestCompiledModelIsReused(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Models")
	first := loaded(t, root)
	if filepath.Dir(first) != root || len(stored(t, root)) != 1 {
		t.Fatalf("沒有保存到快取：%s %v", first, stored(t, root))
	}
	before, _ := os.Stat(first)
	second := loaded(t, root)
	if after, _ := os.Stat(second); second != first || !os.SameFile(before, after) {
		t.Fatal("第二次載入重新編譯了模型")
	}
}

// Core ML 載入缺檔的模型會讓程式當機，因此不完整的內容不可交給 load。
func TestDamagedModelIsRebuilt(t *testing.T) {
	for name, damage := range map[string]func(path string) error{
		"缺少權重": func(path string) error { return os.Remove(filepath.Join(path, "weights/weight.bin")) },
		"缺少架構": func(path string) error { return os.Remove(filepath.Join(path, "model.mil")) },
		"內容截斷": func(path string) error { return os.Truncate(filepath.Join(path, "weights/weight.bin"), 10) },
		"多出檔案": func(path string) error { return os.WriteFile(filepath.Join(path, "extra"), nil, 0600) },
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if err := damage(loaded(t, root)); err != nil {
				t.Fatal(err)
			}
			path := loaded(t, root)
			if _, err := os.Stat(filepath.Join(path, "extra")); err == nil || len(stored(t, root)) != 1 {
				t.Fatalf("損壞的內容沒有移除：%v", stored(t, root))
			}
		})
	}
}

func TestRejectedModelIsCompiledOnceMore(t *testing.T) {
	root, rejected := t.TempDir(), errors.New("不接受")
	loaded(t, root)
	calls := 0
	if err := loadFrom(root, testFiles, testModel, func(string) error {
		if calls++; calls == 1 {
			return rejected
		}
		return nil
	}); err != nil || calls != 2 {
		t.Fatal(err, calls)
	}
	calls = 0
	if err := loadFrom(root, testFiles, testModel, func(string) error { calls++; return rejected }); err != rejected || calls != 2 {
		t.Fatal(err, calls)
	}
}

func TestUnwritableCacheStillLoads(t *testing.T) {
	root := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(root, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"", root} {
		path := loaded(t, root)
		if !strings.HasSuffix(path, compiledSuffix) {
			t.Fatal(path)
		}
		_ = os.RemoveAll(path)
	}
}

func TestConcurrentFirstUse(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Models")
	var group sync.WaitGroup
	for range 6 {
		group.Go(func() { loaded(t, root) })
	}
	group.Wait()
	loaded(t, root)
	for _, name := range stored(t, root) {
		if got, err := digest(os.DirFS(filepath.Join(root, name))); err != nil || !strings.HasSuffix(name, "-"+got+compiledSuffix) {
			t.Fatalf("快取內容不完整：%s %v", name, err)
		}
	}
}
