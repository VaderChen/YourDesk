package clipboard

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const snapshotPrefix = "yourdesk-clipboard-tree-"

// 傳輸用的暫存檔可達 2 GiB，程式當機或遭強制終止時也須由系統回收，因此一律以各平台的
// openTemporary 建立、closeTemporary 釋放，不依賴結束前的清理。
var leftovers sync.Once

// removeLeftovers 清除舊版異常結束後留下的快照與貼上掛載，每個程序只在背景執行一次。
func removeLeftovers() {
	leftovers.Do(func() {
		go func() {
			removeStaleSnapshots(os.TempDir(), time.Now().Add(-24*time.Hour))
			removeOrphanedMounts()
		}()
	})
}

// 使用中的快照不受影響：Windows 會拒絕刪除，其他系統只移除檔名。
func removeStaleSnapshots(dir string, before time.Time) {
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), snapshotPrefix) || !entry.Type().IsRegular() {
			continue
		}
		if info, err := entry.Info(); err == nil && info.ModTime().Before(before) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}
