package hostsession

import (
	"errors"
	"image"
	"time"
	"yourdesk/internal/desktop"
)

const minimumStreamFPS = 3
const frameRefreshInterval = time.Second / minimumStreamFPS

// 由擷取工作者維護固定節拍。原生來源也可能持續回報相同像素，
// 因此一般擷取成功不能推遲 JPEG 差分的更新期限。
type idleFrameRefresh struct {
	next    time.Time
	content uint64 // 擷取來源交付新影格的次數；補取的畫面不計入。
}

func (r *idleFrameRefresh) due(now time.Time) bool {
	if r.next.IsZero() || now.Sub(r.next) >= frameRefreshInterval {
		// 暫停或背壓結束後只取目前畫面，不追補中間的影格。
		r.next = now.Add(frameRefreshInterval)
		return true
	}
	// 容許 ticker 的微小排程誤差，避免 3 FPS 來源因提前喚醒錯過整個週期。
	if now.Add(time.Millisecond).Before(r.next) {
		return false
	}
	r.next = r.next.Add(frameRefreshInterval)
	return true
}

// 原生擷取可能等待新幀，返回後再檢查期限。沒有更新時重新向 OS
// 取樣，可發現持續擷取漏掉的畫面，不重播舊 buffer 或掩蓋擷取錯誤。
func (r *idleFrameRefresh) capture(requested bool, capture, snapshot func() (image.Image, error)) (image.Image, bool, error) {
	img, err := capture()
	if err == nil {
		r.content++
	}
	refresh := r.due(time.Now()) || requested
	if refresh && errors.Is(err, desktop.ErrNoNewFrame) {
		img, err = snapshot()
	}
	return img, refresh, err
}
