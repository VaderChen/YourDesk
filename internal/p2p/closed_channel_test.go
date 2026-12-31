package p2p

import (
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/webrtc/v4"
)

// 對端在資料尚未確認時關閉剪貼簿通道後，傳輸層不再扣除該通道的未確認量。
// 不可因此一直當成有資料在途，否則閒置時會不斷補送，並限制影像與聲音。
func TestClosedClipboardLeavesNothingOutstanding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var packets atomic.Int64
		var closing sync.Once
		host, _ := channelPeers(t, 20*time.Millisecond, 0, func(_ int, fromHost bool) bool {
			if fromHost {
				packets.Add(1)
			}
			return false
		}, func(dc *webrtc.DataChannel) {
			if dc.Label() == ClipboardChannel {
				dc.OnMessage(func(webrtc.DataChannelMessage) { closing.Do(func() { _ = dc.Close() }) })
			}
		})
		addAudio(t, host) // 補送經由聲音通道。
		clipboard, err := host.pc.CreateDataChannel(ClipboardChannel, nil)
		if err != nil {
			t.Fatal(err)
		}
		host.mu.Lock()
		host.clipboard = clipboard
		host.mu.Unlock()
		for clipboard.ReadyState() != webrtc.DataChannelStateOpen {
			time.Sleep(time.Millisecond)
		}
		for range 40 {
			if err := host.sendData(clipboard, make([]byte, 16<<10)); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(5 * time.Second)
		if state := clipboard.ReadyState(); state != webrtc.DataChannelStateClosed {
			t.Fatal("通道未關閉", state)
		}
		if clipboard.BufferedAmount() == 0 {
			t.Fatal("測試未留下未確認的資料")
		}
		if n := host.pasting(); n != 0 {
			t.Error("仍視為正在貼上", n)
		}
		if n := host.reliableBuffered(); n != 0 {
			t.Error("仍視為有資料未確認", n)
		}
		before := packets.Load()
		time.Sleep(10 * time.Second)
		if n := packets.Load() - before; n > 20 {
			t.Error("閒置 10 秒仍送出", n, "個封包")
		}
		host.stall.mu.Lock()
		defer host.stall.mu.Unlock()
		if host.stall.armed {
			t.Error("閒置時仍在計時")
		}
	})
}
