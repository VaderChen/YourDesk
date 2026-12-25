// Package modelcache 保存 Core ML 模型的編譯結果，供之後的程序直接載入。
package modelcache

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const compiledSuffix = ".mlmodelc"

// Load 取得 files 內 name 模型套件的編譯結果並交給 load。
// 編譯結果存放在使用者快取；每次重新編譯既慢又占記憶體，系統還會在暫存資料夾留下一份副本。
func Load(files fs.FS, name string, load func(path string) error) error {
	cache, err := os.UserCacheDir()
	if err != nil {
		return loadFrom("", files, name, load)
	}
	return loadFrom(filepath.Join(cache, "YourDesk", "Models"), files, name, load)
}

func loadFrom(root string, files fs.FS, name string, load func(path string) error) error {
	model, err := fs.Sub(files, name)
	if err != nil {
		return err
	}
	source, err := digest(model)
	if err != nil {
		return err
	}
	prefix := strings.TrimSuffix(name, filepath.Ext(name)) + "-" + source + "-"
	if path := find(root, prefix); path != "" {
		if load(path) == nil {
			return nil
		}
		// 內容完整仍無法載入，例如系統更新後不再接受舊的編譯結果；重新編譯一次。
		_ = os.RemoveAll(path)
	}
	path, err := build(root, prefix, model, name)
	if err != nil {
		return err
	}
	return load(path)
}

// find 傳回內容完整的編譯結果。系統可能只清除快取中的部分檔案，而 Core ML 遇到缺檔會讓整個
// 程式當機，不會返回錯誤；因此名稱帶有內容摘要，載入前先比對，不符者刪除。
func find(root, prefix string) string {
	entries, _ := os.ReadDir(root)
	for _, entry := range entries {
		sum, ok := strings.CutPrefix(entry.Name(), prefix)
		if !ok || !entry.IsDir() {
			continue
		}
		path := filepath.Join(root, entry.Name())
		if got, err := digest(os.DirFS(path)); err == nil && got+compiledSuffix == sum {
			return path
		}
		_ = os.RemoveAll(path)
	}
	return ""
}

func build(root, prefix string, model fs.FS, name string) (string, error) {
	dir, err := os.MkdirTemp("", "yourdesk-model-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	source := filepath.Join(dir, name)
	if err = os.CopyFS(source, model); err != nil {
		return "", err
	}
	compiled, err := compile(source)
	if err != nil {
		return "", err
	}
	sum, err := digest(os.DirFS(compiled))
	if err != nil {
		return "", err
	}
	// 搬移是一次完成的動作，其他程序不會看到不完整的內容。
	if root != "" && os.MkdirAll(root, 0700) == nil {
		target := filepath.Join(root, prefix+sum+compiledSuffix)
		if os.Rename(compiled, target) == nil {
			return target, nil
		}
		if path := find(root, prefix); path != "" { // 另一個程序已先完成。
			_ = os.RemoveAll(compiled)
			return path, nil
		}
	}
	return compiled, nil // 無法保存仍可使用；暫存位置由系統清除。
}

func digest(files fs.FS) (string, error) {
	hash := sha256.New()
	err := fs.WalkDir(files, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		fmt.Fprintf(hash, "%s\x00%d\x00", path, len(data))
		hash.Write(data)
		return nil
	})
	return hex.EncodeToString(hash.Sum(nil)[:8]), err
}
