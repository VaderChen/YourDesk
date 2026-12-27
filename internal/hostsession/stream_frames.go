package hostsession

import (
	"image"
	"sync"
	"sync/atomic"
	"time"
	"yourdesk/internal/p2p"
	"yourdesk/internal/video"
)

// 擷取取得獨立影像；縮圖及編碼資源只由編碼階段持有。
type capturedFrame struct {
	Refresh bool // 到達最低更新頻率，JPEG 即使像素相同也要傳送更新。
	ViewID  uint64
	Image   image.Image
	Display int
	Epoch   uint64
	Content uint64 // 系統每回報一次新畫面就增加；相同表示內容沒有變動，中間略過影格也不影響判斷。
}

// 擷取期間若切換了視野，舊影格仍要保留舊世代，由傳送階段丟棄；
// 只有仍屬於目前視野的恢復影格才建立新世代及重置編碼參考。
func recoveredCaptureEpoch(current *atomic.Uint64, captured uint64) uint64 {
	if current.CompareAndSwap(captured, captured+1) {
		return captured + 1
	}
	return captured
}

// 一次擷取產生的 JPEG 區塊整批交付，避免跨影格交錯。
type encodedFrames struct {
	ViewID          uint64
	Frames          []p2p.Frame
	Epoch, Recovery uint64
}

// 已擷取、尚未送完的畫面達兩張且最舊一張超過此時間，表示下游跟不上。
const pipelineLag = 100 * time.Millisecond

// frameBacklog 讓擷取階段在編碼前略過畫面。尚未編碼的畫面不是任何影格的參考，
// 略過不需要關鍵影格；編碼後才捨棄則會中斷整條參考鏈。
type frameBacklog struct {
	mu       sync.Mutex
	captured []time.Time
}

func (b *frameBacklog) add(at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.captured = append(b.captured, at)
}

// done 依先進先出完成一張；各階段都只有一個工作者，順序不會改變。
func (b *frameBacklog) done() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.captured) > 0 {
		b.captured = b.captured[:copy(b.captured, b.captured[1:])]
	}
}

func (b *frameBacklog) lagging(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.captured) >= 2 && now.Sub(b.captured[0]) > pipelineLag
}

// requestKeyframe 沿用既有編碼器重建參考影格；返回 false 時須關閉重建。
func requestKeyframe(encoder video.IntraEncoder) bool {
	value, ok := encoder.(video.KeyframeEncoder)
	return ok && value.RequestKeyframe()
}

// pictureRecovery 記錄連線端遺失影格，之後須送出完整影格。
type pictureRecovery struct {
	lost    atomic.Uint64 // 遺失的次數；改變後的第一張須為完整影格。
	capture atomic.Bool   // 畫面靜止時也要重新擷取一張。
	asked   atomic.Int64
}

func (r *pictureRecovery) restart() {
	r.lost.Add(1)
	r.capture.Store(true)
}

// request 處理連線端的要求；一秒內的重複要求合併為一次，傳回是否採用。
func (r *pictureRecovery) request(now time.Time) bool {
	at, previous := now.UnixMilli(), r.asked.Load()
	if at-previous < 1000 || !r.asked.CompareAndSwap(previous, at) {
		return false
	}
	r.restart()
	return true
}
