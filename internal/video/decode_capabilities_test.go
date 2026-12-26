package video

import (
	"testing"
	"time"
)

// 觀看端一確認可解碼的格式就要能立即公告；通知時清單必須已可讀取。
func TestReceiverCodecsAreListedOnceReady(t *testing.T) {
	ReceiverCodecs()
	ReceiverHardwareCodecs(nil) // 即使策略已足夠，仍會啟動一次背景探測。
	select {
	case <-DecodeCapabilitiesReady():
	case <-time.After(30 * time.Second):
		t.Fatal("解碼能力探測沒有完成")
	}
	want := 0
	for _, cap := range CachedDecodeCapabilities() {
		if cap.Decode {
			want++
		}
	}
	if got := len(ReceiverCodecs()); got != want {
		t.Fatalf("探測完成後公告 %d 種格式，應為 %d", got, want)
	}
}
