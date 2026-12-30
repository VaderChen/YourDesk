package remoteaudio

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

// timerDelay 模擬計時器實際較晚觸發；沒有這段誤差時，測不出一次取得數批的情況。
const timerDelay = 1200 * time.Microsecond

// batchCapture 依固定批次提供聲音；stall 期間的聲音延到結束時才一起出現。
type batchCapture struct {
	start       time.Time
	batch       int // 每批的取樣框數。
	from, until time.Duration
	taken       int
	polls       int
	newest      time.Duration // 最近一批實際出現的時間。
}

func (c *batchCapture) hardware() bool { return false }
func (c *batchCapture) close()         {}
func (c *batchCapture) process([]byte) ([]byte, error) {
	c.polls++
	time.Sleep(timerDelay)
	now, size := time.Since(c.start), 0
	for {
		at := time.Duration((c.taken+1)*c.batch) * time.Second / SampleRate
		if at >= c.from && at < c.until {
			at = c.until
		}
		if at > now {
			break
		}
		c.taken++
		c.newest = at
		size += c.batch * Channels * 2
	}
	pcm := make([]byte, size)
	for i := range pcm {
		pcm[i] = 1
	}
	return pcm, nil
}

// 檢查次數應接近聲音的批次，且湊滿一包後立即送出；開始時或途中積壓數批後，不得一直晚取。
func TestSourceChecksWhenSoundIsDue(t *testing.T) {
	for _, codec := range []string{"opus", "pcm"} { // 每包 960 與 1024 個取樣框。
		for i := range 6 {
			batch, stall := []int{480, 960, 1024}[i%3], time.Duration(i/3)*5*time.Second
			synctest.Test(t, func(t *testing.T) {
				capture := &batchCapture{batch: batch, from: stall, until: stall + 45*time.Millisecond}
				source := &Source{open: func(mode, _, _, _ int) (device, error) {
					if mode == 3 {
						capture.start = time.Now()
						return capture, nil
					}
					return &captureTestDevice{processFunc: func(pcm []byte) ([]byte, error) { return pcm[:1:1], nil }}, nil
				}}
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan struct{})
				sent, late := 0, 0
				go func() {
					defer close(done)
					source.Run(ctx, func([]byte) error {
						sent++
						if time.Since(capture.start)-capture.newest > captureStep+timerDelay {
							late++
						}
						return nil
					})
				}()
				const seconds = 20
				for range seconds {
					if _, err := source.Configure(Settings{Enabled: true, Codec: codec, Profile: "standard", Generation: 1}); err != nil {
						t.Fatal(err)
					}
					time.Sleep(time.Second)
				}
				cancel()
				<-done
				if want := seconds * 1000 / 22; sent < want {
					t.Errorf("%s，每批 %d，%v 時積壓：只送出 %d 包", codec, batch, stall, sent)
				}
				if capture.polls > seconds*120 {
					t.Errorf("%s，每批 %d，%v 時積壓：每秒檢查 %d 次", codec, batch, stall, capture.polls/seconds)
				}
				if late > 6 {
					t.Errorf("%s，每批 %d，%v 時積壓：%d 包中有 %d 包晚取", codec, batch, stall, sent, late)
				}
			})
		}
	}
}
