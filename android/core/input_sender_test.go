package core

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"yourdeskandroid/core/internal/p2p"
)

func TestAndroidInputRemainsResponsiveDuringBlockedSend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		entered, release := make(chan struct{}), make(chan struct{})
		var sent []p2p.Control
		s := newInputSender(ctx, func(c p2p.Control) error {
			if len(sent) == 0 {
				close(entered)
				<-release
			}
			sent = append(sent, c)
			return nil
		}, func() bool { return false })
		if err := s.enqueue(p2p.Control{Type: "button", Button: 1, Down: true}); err != nil {
			t.Fatal(err)
		}
		<-entered
		for range 5000 {
			if err := s.enqueue(p2p.Control{Type: "move", X: .2}); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.enqueue(p2p.Control{Type: "key", Key: "shift", Down: true}); err != nil {
			t.Fatal(err)
		}
		if err := s.enqueue(p2p.Control{Type: "raw-key-reset"}); err != nil {
			t.Fatal(err)
		}
		if err := s.enqueue(p2p.Control{Type: "move", X: .9}); err != nil {
			t.Fatal(err)
		}
		if s.count != 2 {
			t.Fatal("取消後仍保留過期輸入", s.count)
		}
		close(release)
		synctest.Wait()
		if len(sent) != 4 || sent[0].Type != "button" || !sent[0].Down || sent[1].Type != "button" || sent[1].Down || sent[2].Type != "raw-key-reset" || sent[3].X != .9 {
			t.Fatal("重設未先釋放已傳送按鈕，或重播已取消輸入", sent)
		}
		cancel()
		synctest.Wait()
		if err := s.enqueue(p2p.Control{Type: "move"}); err == nil {
			t.Fatal("斷線後仍接受輸入")
		}
	})
}

// 壅塞時只保留最新位置；點擊立即依序送出，持續移動仍定期更新，最後位置不遺失。
func TestAndroidMovesWaitForCongestedChannel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		type record struct {
			c  p2p.Control
			at time.Duration
		}
		var congested atomic.Bool
		var sent []record
		start := time.Now()
		s := newInputSender(ctx, func(c p2p.Control) error { sent = append(sent, record{c, time.Since(start)}); return nil }, congested.Load)
		congested.Store(true)
		for i := range 50 { // 連續移動 500 毫秒。
			if err := s.enqueue(p2p.Control{Type: "move", X: float64(i)}); err != nil {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
		}
		synctest.Wait()
		if len(sent) < 4 || len(sent) > 6 {
			t.Fatalf("壅塞時應約每 100 毫秒更新一次位置，實際 %d 次", len(sent))
		}
		count, clicked := len(sent), time.Since(start)
		if err := s.enqueue(p2p.Control{Type: "move", X: 100}); err != nil {
			t.Fatal(err)
		}
		if err := s.enqueue(p2p.Control{Type: "button", Button: 1, Down: true, X: 100}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := sent[count:]; len(got) < 2 || got[len(got)-2].c.X != 100 || got[len(got)-1].c.Type != "button" || got[len(got)-1].at != clicked {
			t.Fatalf("點擊未立即依序送出：%v", got)
		}
		count = len(sent)
		if err := s.enqueue(p2p.Control{Type: "move", X: 200}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if len(sent) != count {
			t.Fatal("壅塞時移動未暫緩")
		}
		congested.Store(false)
		time.Sleep(moveHoldCheck)
		synctest.Wait()
		if len(sent) != count+1 || sent[count].c.X != 200 {
			t.Fatal("恢復後未送出最後位置")
		}
	})
}

func TestAndroidVideoQueueAcceptsBurstButNotSlowDecoding(t *testing.T) {
	v := NewViewer()
	for seq := uint64(1); seq <= 3; seq++ {
		v.enqueueFrame(p2p.Frame{Sequence: seq, Codec: 2, Keyframe: seq == 1, JPEG: []byte{1}})
	}
	if v.frameCount != 3 || v.ConsumeFrameRecoveryRequest() {
		t.Fatal("成批抵達的相依幀被誤判為解碼過慢")
	}
	v.frames[v.frameHead].at = time.Now().Add(-maxVideoQueueDelay - time.Second)
	v.enqueueFrame(p2p.Frame{Sequence: 4, Codec: 2, JPEG: []byte{1}})
	if v.frameCount != 0 || !v.ConsumeFrameRecoveryRequest() {
		t.Fatal("解碼過慢仍累積相依幀")
	}
	// 即使時間未到，影片張數仍有上限。
	for seq := uint64(1); seq <= maxVideoBurstFrames+1; seq++ {
		v.enqueueFrame(p2p.Frame{Sequence: seq, Codec: 2, Keyframe: seq == 1, JPEG: []byte{1}})
	}
	if v.frameCount != 0 || !v.ConsumeFrameRecoveryRequest() {
		t.Fatal("影片佇列沒有張數上限")
	}
	v.enqueueFrame(p2p.Frame{Sequence: 4, Codec: 2, JPEG: []byte{1}})
	if v.frameCount != 0 {
		t.Fatal("缺少參考影格後仍接受 P frame")
	}
	v.enqueueFrame(p2p.Frame{Sequence: 5, Codec: 2, Keyframe: true, JPEG: []byte{1}})
	if f := v.popFrame(); f == nil || f.Sequence != 5 {
		t.Fatal("新的 IDR 未恢復串流")
	}
	// JPEG 區塊數量沿用原來的上限，不將同張桌面的多個 patch 當成影片積壓。
	v = NewViewer()
	for seq := uint64(1); seq <= 20; seq++ {
		v.enqueueFrame(p2p.Frame{Sequence: seq, Keyframe: seq == 1, JPEG: []byte{1}})
	}
	if v.frameCount != 20 {
		t.Fatal("誤刪 JPEG 區塊")
	}
}
