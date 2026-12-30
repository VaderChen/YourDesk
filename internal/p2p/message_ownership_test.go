package p2p

import (
	"bytes"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// 影格組裝與剪貼簿佇列直接保留收到的訊息，不再複製。網路函式庫若改為重複使用緩衝區，
// 已排隊的內容會被後來的訊息蓋掉；這項前提須隨函式庫更新一併確認。
func TestReceivedMessagesDoNotShareMemory(t *testing.T) {
	a, b := clipboardTestPeers(t, nil)
	clipboardEventually(t, func() bool { return a.ClipboardReady() && b.ClipboardReady() })
	const count = 40
	received := make(chan []byte, count)
	b.mu.RLock()
	dc := b.clipboard
	b.mu.RUnlock()
	dc.OnMessage(func(m webrtc.DataChannelMessage) { received <- m.Data })
	content := func(i int) []byte { return bytes.Repeat([]byte{byte(i + 1)}, 100+i*200) }
	for i := range count {
		if err := a.clipboard.Send(content(i)); err != nil {
			t.Fatal(err)
		}
	}
	var kept [][]byte
	for range count {
		select {
		case m := <-received:
			kept = append(kept, m)
		case <-time.After(5 * time.Second):
			t.Fatal("沒有收到全部訊息")
		}
	}
	for i, m := range kept {
		if !bytes.Equal(m, content(i)) {
			t.Fatalf("第 %d 則訊息被後來的訊息改變", i)
		}
	}
}
