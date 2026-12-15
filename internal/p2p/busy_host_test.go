package p2p

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestBusyHostControlBurst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &Peer{done: make(chan struct{})}
		defer p.markClosed()
		resume := make(chan struct{})
		var got []Control
		handle := func(c Control) { <-resume; got = append(got, c) }
		first := Control{Type: "button", Down: true, Button: 1}
		p.dispatchControl(first, handle)
		synctest.Wait()
		time.Sleep(60 * time.Millisecond)
		if !p.ControlBusy() {
			t.Fatal("單一輸入停滯未降載")
		}
		want := []Control{first}
		for i := range 300 {
			c := Control{Type: "key", Key: "a", Down: i%2 == 0}
			p.dispatchControl(c, handle)
			want = append(want, c)
		}
		last := first
		last.Down = false
		p.dispatchControl(last, handle)
		want = append(want, last)
		if !p.ControlBusy() {
			t.Fatal("未偵測輸入積壓")
		}
		close(resume)
		synctest.Wait()
		if p.ControlBusy() || len(got) != len(want) {
			t.Fatal("未恢復或遺失輸入", len(got))
		}
		for i, c := range want {
			if got[i].Type != c.Type || got[i].Down != c.Down {
				t.Fatal("按下／放開順序錯誤", i)
			}
		}
	})
}

func TestBusyHostChannelFairness(t *testing.T) {
	p := &Peer{}
	now := time.Now()
	if !p.allowBusyMove(controlHighWater, now) || p.allowBusyMove(controlHighWater, now.Add(time.Millisecond)) || !p.allowBusyMove(controlHighWater, now.Add(time.Second)) || p.allowBusyMove(2*controlHighWater, now.Add(2*time.Second)) {
		t.Fatal("壅塞時滑鼠傳送頻率或上限錯誤")
	}
	if !clipboardWritable(1, 128, 64*1024, controlHighWater, maxScreenBuffer, 0) {
		t.Fatal("剪貼簿確認被畫面與鍵鼠阻塞")
	}
	if clipboardWritable(0, MaxClipboardMessage, 0, 1, maxScreenBuffer, 0) || !clipboardWritable(0, MaxClipboardMessage, 0, 1, maxScreenBuffer, time.Second) || clipboardWritable(0, MaxClipboardMessage, 1, 1, maxScreenBuffer, time.Second) {
		t.Fatal("普通資料應有限速且可繼續傳輸")
	}
}
