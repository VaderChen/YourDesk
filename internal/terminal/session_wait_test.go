package terminal

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// 等待輸出的讀取須在輸出抵達時立即返回，且不取走輸出、不阻擋其他操作。
func TestWaitOutputReturnsWhenOutputArrives(t *testing.T) {
	s := testOutputSession()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	wait := func(ctx context.Context, ack uint64, limit time.Duration) <-chan time.Duration {
		done, started := make(chan time.Duration, 1), time.Now()
		go func() { s.waitOutput(ctx, ack, limit); done <- time.Since(started) }()
		return done
	}
	waiting := func() {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(time.Millisecond) {
			s.mu.Lock()
			ready := s.arrived != nil
			s.mu.Unlock()
			if ready {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("讀取沒有進入等待")
			}
		}
	}
	finish := func(name string, done <-chan time.Duration) {
		t.Helper()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal(name + "：讀取沒有返回")
		}
	}
	// 逾時後的重試可能與前一個讀取同時等待，兩者都須返回。
	first, second := wait(ctx, 0, 8*time.Second), wait(ctx, 0, 8*time.Second)
	waiting()
	s.mu.Lock()
	s.appendOutput([]byte("ok"))
	s.wakeReaders()
	s.mu.Unlock()
	finish("輸出", first)
	finish("同時等待", second)
	out, err := s.readOutput(0, maxOutputChunk, false)
	if err != nil || string(out.Data) != "ok" || out.Sequence != 1 {
		t.Fatalf("輸出遺失：%+v %v", out, err)
	}
	finish("未確認的輸出", wait(ctx, 0, 8*time.Second))
	if elapsed := <-wait(ctx, 1, 30*time.Millisecond); elapsed < 25*time.Millisecond {
		t.Fatalf("沒有輸出卻只等待 %s", elapsed)
	}
	// 連線端的期限須留一半給回覆。
	short, stop := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer stop()
	if <-wait(short, 1, 8*time.Second); short.Err() != nil {
		t.Fatal("等到期限用盡才返回")
	}
	ended := wait(ctx, 1, 8*time.Second)
	waiting()
	s.mu.Lock()
	s.ended = true
	s.wakeReaders()
	s.mu.Unlock()
	finish("命令列結束", ended)
}

// 回覆超過 P2P 指令上限會被整筆拒絕。
func TestLargestOutputFitsCommandResponse(t *testing.T) {
	s := testOutputSession()
	s.appendOutput(make([]byte, 64<<10))
	s.sequence, s.failure = 1<<63, "命令列無法繼續執行，請確認遠端 Shell 狀態。"
	out, err := s.readOutput(1<<63, maxOutputChunk, false)
	out.Waited = true
	raw, _ := json.Marshal(out)
	if err != nil || len(out.Data) != maxOutputChunk || len(raw) > 16384 {
		t.Fatalf("單次輸出 %d bytes，回覆 %d bytes：%v", len(out.Data), len(raw), err)
	}
}
