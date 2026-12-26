package hostsession

import (
	"testing"
	"time"

	"yourdesk/internal/video"
)

func TestInterruptedEncoderIsRetried(t *testing.T) {
	hevc := codecAttempt{video.CodecHardwareHEVC, 1920, 1080}
	other := codecAttempt{video.CodecHardwareHEVC, 3840, 2160}
	now := time.Now()
	f := codecFailures{}

	f.failed(other, now)
	if !f.unavailable(other, now.Add(24*time.Hour)) {
		t.Fatal("從未成功的格式不應重試")
	}
	if f.unavailable(hevc, now) {
		t.Fatal("一種尺寸失敗影響了其他尺寸")
	}

	f.succeeded(hevc)
	f.failed(hevc, now)
	if f.unavailable(hevc, now) {
		t.Fatal("原本正常的編碼器應立即重建")
	}
	for _, delay := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 10 * time.Minute, 10 * time.Minute} {
		f.failed(hevc, now)
		if !f.unavailable(hevc, now.Add(delay-time.Millisecond)) || f.unavailable(hevc, now.Add(delay)) {
			t.Fatalf("重試間隔應為 %v", delay)
		}
		now = now.Add(delay)
		f.succeeded(hevc) // 短暫恢復不縮短間隔，避免時好時壞時反覆切換格式。
	}
	now = now.Add(codecRetryReset)
	f.failed(hevc, now)
	if f.unavailable(hevc, now) {
		t.Fatal("長時間正常後再次中斷，應立即重建")
	}
}
