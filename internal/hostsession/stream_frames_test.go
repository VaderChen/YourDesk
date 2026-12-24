package hostsession

import (
	"context"
	"image"
	"testing"
	"testing/synctest"
	"time"
)

func TestFrameBacklogSkipsBeforeEncodingOnlyWhenLagging(t *testing.T) {
	var b frameBacklog
	now := time.Unix(100, 0)
	if b.lagging(now) {
		t.Fatal("沒有工作仍略過擷取")
	}
	b.add(now)
	if b.lagging(now.Add(time.Minute)) {
		t.Fatal("只有一張在途時須保留下一張，否則管線無法並行")
	}
	b.add(now.Add(50 * time.Millisecond))
	if b.lagging(now.Add(pipelineLag)) {
		t.Fatal("正常處理時間被誤判為落後")
	}
	if !b.lagging(now.Add(pipelineLag + time.Millisecond)) {
		t.Fatal("下游跟不上仍繼續擷取")
	}
	b.done()
	if b.lagging(now.Add(time.Minute)) {
		t.Fatal("最舊一張完成後未恢復擷取")
	}
	b.done()
	b.done() // 多餘的完成通知不可影響後續計數。
	b.add(now)
	if len(b.captured) != 1 {
		t.Fatal("計數錯誤", len(b.captured))
	}
}

type plainEncoder struct{}

func (plainEncoder) Encode(image.Image, int) ([]byte, error) { return nil, nil }
func (plainEncoder) Close() error                            { return nil }

type keyframeEncoder struct {
	plainEncoder
	accept bool
	calls  int
}

func (e *keyframeEncoder) RequestKeyframe() bool { e.calls++; return e.accept }

func TestRequestKeyframeFallsBackToRebuild(t *testing.T) {
	if requestKeyframe(plainEncoder{}) {
		t.Fatal("不支援的編碼器須重建")
	}
	for _, accept := range []bool{true, false} {
		e := &keyframeEncoder{accept: accept}
		if requestKeyframe(e) != accept || e.calls != 1 {
			t.Fatal("未依編碼器回覆決定是否重建", accept)
		}
	}
}

// 慢速網路上一張影格可能傳數秒；視野命令不可等到期限逾時。
func TestViewChangeInterruptsSendingFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := newAgentVideo()
		sending, release := v.beginSend(t.Context())
		sent := make(chan error, 1)
		go func() {
			defer release()
			select {
			case <-sending.Done():
				sent <- sending.Err()
			case <-time.After(time.Minute):
				sent <- nil
			}
		}()
		start := time.Now()
		v.lockForChange()
		if time.Since(start) != 0 || <-sent != context.Canceled {
			t.Fatal("視野變更等待整張影格送完")
		}
		v.gate.Unlock()
		// 變更完成後的影格不受影響。
		next, release := v.beginSend(t.Context())
		defer release()
		if next.Err() != nil {
			t.Fatal("變更完成後仍中止傳送")
		}
	})
}
