// Package awake 在遠端連線與檔案傳輸期間防止系統因閒置而休眠。
//
// 只在需要時向系統提出要求，不改電源設定；手動睡眠、闔上筆電與低電量不受影響，
// 程式異常結束時由系統解除。Linux 沒有處理。
package awake

import (
	"sync"
	"time"
)

// leaseIdle 涵蓋網路中斷後自動恢復的時間；期間若休眠，傳輸就不會自行接續。
const leaseIdle = 3 * time.Minute

// Lease 在持續有活動時防止系統休眠，停止活動一段時間後自動解除；螢幕仍可關閉。零值即可使用。
type Lease struct {
	mu      sync.Mutex
	last    time.Time
	release func()

	idle time.Duration // 測試可縮短；零值採用 leaseIdle。
	hold func(string, bool) func()
}

// Touch 表示剛有活動；傳輸的每一塊都會呼叫，只有第一次需要向系統提出要求。
func (l *Lease) Touch(reason string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last = time.Now()
	if l.release != nil {
		return
	}
	if l.idle == 0 {
		l.idle = leaseIdle
	}
	if l.hold == nil {
		l.hold = Hold
	}
	l.release = l.hold(reason, false)
	time.AfterFunc(l.idle, l.expire)
}

// Held 表示目前是否防止系統休眠。
func (l *Lease) Held() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.release != nil
}

func (l *Lease) expire() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if remaining := l.idle - time.Since(l.last); remaining > 0 {
		time.AfterFunc(remaining, l.expire)
		return
	}
	l.release()
	l.release = nil
}
