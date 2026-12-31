package ebiten

import (
	"time"

	"github.com/hajimehoshi/ebiten/v2/internal/ui"
)

// SetEventWait 設定每一輪開始時最多等待系統事件多久（YourDesk）；0 為不等待，與上游相同。
// 有事件，或任何 goroutine 呼叫 ScheduleFrame，就立即開始這一輪。
func SetEventWait(d time.Duration) {
	ui.Get().SetEventWait(d)
}

// SetSleepInterrupt 設定可以提早結束引擎休眠的通道（YourDesk）。沒有繪製，或視窗沒有焦點時，引擎每一輪會休眠到 1/60 秒；
// 從 ch 收到通知就立即開始下一輪。通知會被取走，呼叫端須另外記錄原因。
func SetSleepInterrupt(ch <-chan struct{}) {
	ui.SetSleepInterrupt(ch)
}

// WriteSurface 以相同大小的 IOSurface（32BGRA）取代整張影像；影像直接採用它，不複製（YourDesk）。
// 透明度視為不透明。i 必須以 Unmanaged 建立。成功時，影像不再使用它（再次寫入、作為繪製目的地、讀回或釋放），
// 且 GPU 也讀完後，由任意 goroutine 呼叫 release 一次，在此之前內容不可改變；
// 傳回 false 時沒有任何作用，release 也不會被呼叫，呼叫端應改用 WritePixels。
func (i *Image) WriteSurface(surface uintptr, release func()) bool {
	i.copyCheck()
	if i.isDisposed() || i.isSubImage() {
		return false
	}
	i.invokeUsageCallbacks()
	return i.image.WriteSurface(surface, release)
}
