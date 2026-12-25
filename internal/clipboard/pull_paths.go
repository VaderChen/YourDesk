package clipboard

import (
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var pullMounts = struct {
	sync.RWMutex
	roots map[string]func() // 掛載點與其釋放函式；釋放完成後才移除。
}{roots: map[string]func(){}}

// ReleaseOffers 供程式結束前呼叫：先卸載貼上用的磁碟，未完成的複製才會回報失敗。
// 直接結束程式會正常關閉連線，macOS 會把殘缺內容當成完整檔案。
func ReleaseOffers() {
	var pending sync.WaitGroup
	pullMounts.RLock()
	for _, release := range pullMounts.roots {
		pending.Go(release)
	}
	pullMounts.RUnlock()
	finished := make(chan struct{})
	go func() { defer close(finished); pending.Wait() }()
	select {
	case <-finished:
	case <-time.After(time.Second):
	}
}

func isPullPath(name string) bool {
	pullMounts.RLock()
	defer pullMounts.RUnlock()
	for root := range pullMounts.roots {
		rel, e := filepath.Rel(root, name)
		if e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
