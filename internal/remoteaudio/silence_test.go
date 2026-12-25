package remoteaudio

import (
	"bytes"
	"context"
	"testing"
	"testing/synctest"
	"time"
)

// pacedCapture 依時間提供 20 ms 的 PCM；level 回傳該段的內容，0 代表完全無聲。
type pacedCapture struct {
	start  time.Time
	frames int
	level  func(time.Duration) byte
	gaps   bool // 模擬 Windows：無聲時不提供資料。
	polls  int
}

func (c *pacedCapture) hardware() bool { return false }
func (c *pacedCapture) close()         {}
func (c *pacedCapture) process([]byte) ([]byte, error) {
	c.polls++
	var out []byte
	for at := time.Duration(c.frames) * 20 * time.Millisecond; time.Since(c.start) >= at+20*time.Millisecond; at += 20 * time.Millisecond {
		c.frames++
		if v := c.level(at); v != 0 || !c.gaps {
			out = append(out, bytes.Repeat([]byte{v}, OpusFrameSamples*Channels*2)...)
		}
	}
	return out, nil
}

func captureSession(t *testing.T, capture *pacedCapture, length time.Duration, sent func(time.Duration, Packet)) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	source := &Source{open: func(mode, _, _, _ int) (device, error) {
		if mode == 3 {
			capture.start = time.Now()
			return capture, nil
		}
		return &captureTestDevice{processFunc: func(pcm []byte) ([]byte, error) { return pcm[:1:1], nil }}, nil
	}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		source.Run(ctx, func(wire []byte) error {
			packet, err := Parse(wire)
			if err != nil {
				t.Error(err)
			}
			if !t.Failed() { // 只回報第一個錯誤。
				sent(time.Since(capture.start), packet)
			}
			return nil
		})
	}()
	settings := Settings{Enabled: true, Codec: "opus", Profile: "standard", Generation: 1}
	for end := time.Now().Add(length); time.Now().Before(end); time.Sleep(time.Second) {
		if _, err := source.Configure(settings); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	<-done
}

// 遠端沒有聲音時不應一直編碼與傳送；聲音恢復後，第一段就要送出，且序號連續。
func TestSourceStopsSendingDuringLongSilence(t *testing.T) {
	for _, gaps := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			const soundAt, soundEnd = 20 * time.Second, 21 * time.Second
			capture := &pacedCapture{gaps: gaps, level: func(at time.Duration) byte {
				if at >= soundAt && at < soundEnd {
					return byte(1 + (at-soundAt)/(20*time.Millisecond))
				}
				return 0
			}}
			var sequence uint64
			var heard []byte
			captureSession(t, capture, 40*time.Second, func(at time.Duration, p Packet) {
				if sequence++; p.Sequence != sequence {
					t.Errorf("序號不連續：%d", p.Sequence)
				}
				if p.Data[0] != 0 {
					if heard = append(heard, p.Data[0]); len(heard) == 1 && at > soundAt+20*time.Millisecond+silentPoll {
						t.Errorf("聲音恢復後 %v 才送出", at-soundAt)
					}
					return
				}
				if at > silenceHold+50*time.Millisecond && at < soundAt || at > soundEnd+silenceHold+50*time.Millisecond {
					t.Errorf("無聲 %v 時仍在傳送", at)
				}
			})
			if len(heard) != 50 {
				t.Fatalf("聲音共 50 段，只送出 %d 段", len(heard))
			}
			for i, v := range heard {
				if v != byte(i+1) {
					t.Fatalf("第 %d 段聲音遺失或順序錯誤", i)
				}
			}
			// 有聲音及其後 3 秒每 5 ms 檢查，其餘每 20 ms。
			if limit := 7*200 + 33*50 + 100; capture.polls > limit {
				t.Fatalf("無聲期間沒有放慢檢查：%d 次", capture.polls)
			}
		})
	}
}

// 說話或歌曲間的停頓不可造成播放裝置反覆關閉與開啟。
func TestSourceKeepsSendingThroughShortPauses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		capture := &pacedCapture{level: func(at time.Duration) byte {
			if at%(3*time.Second) < 200*time.Millisecond {
				return 1
			}
			return 0
		}}
		var last time.Duration
		captureSession(t, capture, 20*time.Second, func(at time.Duration, _ Packet) {
			if at-last > 60*time.Millisecond {
				t.Errorf("停頓期間中斷傳送 %v", at-last)
			}
			last = at
		})
	})
}

// 每條桌面連線都會執行接收端；聲音預設關閉，此時不應頻繁喚醒。
func TestReceiverStaysIdleWhileAudioIsOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		checks := 0
		done := make(chan struct{})
		go func() {
			defer close(done)
			RunReceiver(ctx, make(chan []byte), func() Settings { checks++; return Settings{} }, func(string) {})
		}()
		time.Sleep(10*time.Second + time.Millisecond)
		cancel()
		<-done
		if checks > 41 {
			t.Fatalf("聲音關閉時 10 秒檢查了 %d 次", checks)
		}
	})
}
