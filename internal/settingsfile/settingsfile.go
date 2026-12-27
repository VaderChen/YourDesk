// Package settingsfile 讀寫本機設定：寫入中斷不留下不完整的檔案，內容損壞時保留原檔並以預設值繼續。
package settingsfile

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Save 以 JSON 保存 value。
func Save(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return Write(path, data)
}

// Write 先寫入同目錄的暫存檔並確認落盤，再替換原檔；結果只有目前使用者可讀寫。
func Write(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".yourdesk-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return Replace(file.Name(), path, 250*time.Millisecond)
}

// Replace 將 from 改名為 to，失敗時在 patience 內重試。Windows 在其他視窗或防毒軟體讀取檔案時
// 會暫時拒絕替換，而遠端視窗每秒都會讀取設定。
func Replace(from, to string, patience time.Duration) error {
	return retry(patience, func() error { return os.Rename(from, to) })
}

func retry(patience time.Duration, replace func() error) error {
	err := replace()
	for wait := time.Millisecond; err != nil && patience > 0; wait = min(2*wait, time.Second) {
		time.Sleep(min(wait, patience))
		patience -= wait
		err = replace()
	}
	return err
}

// Load 讀取 JSON 設定；檔案不存在時使用 defaults。內容無法解讀或未通過 check 時同樣使用 defaults，
// 並將原檔改名保留、回傳新位置。無法讀取或無法保留時回傳錯誤，呼叫端不可再寫入同一位置。
func Load[T any](path string, defaults func() T, check func(*T) error) (value T, kept string, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return defaults(), "", nil
	}
	if err != nil {
		return defaults(), "", err
	}
	value = defaults()
	cause := json.Unmarshal(data, &value)
	if cause == nil && check != nil {
		cause = check(&value)
	}
	if cause == nil {
		return value, "", nil
	}
	extension := filepath.Ext(path)
	kept = strings.TrimSuffix(path, extension) + "-damaged-" + time.Now().Format("20060102-150405") + extension
	if err = os.Rename(path, kept); err != nil {
		return defaults(), "", errors.Join(cause, err)
	}
	return defaults(), kept, nil
}
