package desktop

import (
	"errors"
	"image"
)

// ErrNoNewFrame 是靜止桌面的正常狀態，不可當成擷取失敗或重送舊幀。
var ErrNoNewFrame = errors.New("畫面沒有新更新")

// LiveCapturer 的影格可能直接引用系統擷取緩衝區，數量有限；
// 使用後須以 framepool.Put 歸還，否則持續擷取會停住。
type LiveCapturer interface {
	Capturer
	Count() int
	Close()
}

// DisplayID 傳回螢幕的識別名稱，螢幕增減或更換主螢幕後不變；無法辨識時為空字串。
func DisplayID(capturer LiveCapturer, display int) string {
	if value, ok := capturer.(interface{ DisplayID(int) string }); ok {
		return value.DisplayID(display)
	}
	return ""
}

// Snapshot 向系統重新取得目前畫面。擷取器有自己的取樣方式時優先使用，
// 讓靜止畫面與持續擷取的影格保持相同的格式與顏色。
func Snapshot(capturer LiveCapturer, display int) (image.Image, error) {
	if value, ok := capturer.(interface {
		Snapshot(int) (image.Image, error)
	}); ok {
		return value.Snapshot(display)
	}
	return ScreenshotCapturer{}.Capture(display)
}
