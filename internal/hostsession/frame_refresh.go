package hostsession

import (
	"errors"
	"image"
	"time"
	"yourdesk/internal/desktop"
)

const minimumStreamFPS = 3
const frameRefreshInterval = time.Second / minimumStreamFPS

// 系統這麼久沒有回報新畫面後放慢補送。最後的變動在此之前已連續補送約 30 次，遺失早已由接收端發現；
// 之後每一張都是相同的內容，兩端仍要為它擷取、編碼、傳輸、解碼與重畫。
// 間隔略短於 1 秒：檢視端每秒統計一次 FPS，剛好 1 秒時會因時間誤差顯示 0，看起來像畫面停住。
const (
	stillRefreshAfter    = 10 * time.Second
	stillRefreshInterval = 900 * time.Millisecond
)

// 由擷取工作者維護固定節拍。原生來源也可能持續回報相同像素，
// 因此一般擷取成功不能推遲 JPEG 差分的更新期限。
type idleFrameRefresh struct {
	next      time.Time
	content   uint64    // 擷取來源交付新影格的次數；補取的畫面不計入。
	changed   time.Time // 最近一次交付新影格，或要求立即補送。
	everyTick bool      // 擷取頻率已是下限；逐次補送，避免計時器的誤差使實際頻率更低。
}

func (r *idleFrameRefresh) still(now time.Time) bool { return now.Sub(r.changed) >= stillRefreshAfter }

// active 記錄畫面有變動；放慢期間排定的下一次補送隨之提前。
func (r *idleFrameRefresh) active(now time.Time) {
	r.changed = now
	if soon := now.Add(frameRefreshInterval); r.next.After(soon) {
		r.next = soon
	}
}

func (r *idleFrameRefresh) due(now time.Time) bool {
	interval := frameRefreshInterval
	if r.still(now) {
		interval = stillRefreshInterval
	} else if r.everyTick {
		return true
	}
	if r.next.IsZero() || now.Sub(r.next) >= interval {
		// 暫停或背壓結束後只取目前畫面，不追補中間的影格。
		r.next = now.Add(interval)
		return true
	}
	// 容許 ticker 的微小排程誤差，避免 3 FPS 來源因提前喚醒錯過整個週期。
	if now.Add(time.Millisecond).Before(r.next) {
		return false
	}
	r.next = r.next.Add(interval)
	return true
}

// 原生擷取可能等待新幀，返回後再檢查期限。沒有更新時重新向 OS
// 取樣，可發現持續擷取漏掉的畫面，不重播舊 buffer 或掩蓋擷取錯誤。
func (r *idleFrameRefresh) capture(requested bool, capture, snapshot func() (image.Image, error)) (image.Image, bool, error) {
	img, err := capture()
	now := time.Now()
	if err == nil {
		r.content++
	}
	if err == nil || requested || r.changed.IsZero() {
		r.active(now)
	}
	refresh := r.due(now) || requested
	if refresh && errors.Is(err, desktop.ErrNoNewFrame) {
		img, err = snapshot()
	}
	return img, refresh, err
}
