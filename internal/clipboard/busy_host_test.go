package clipboard

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
	"yourdesk/internal/p2p"
)

func TestStalledPasteReleasesInputWithoutLatePaste(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		job := &pasteTransferJob{done: make(chan struct{})}
		s := &Sync{ctx: ctx, peer: &p2p.Peer{}, keys: newInputQueue(), held: make(map[string]p2p.Control), pasteTransfer: job}
		out := make(chan p2p.Control, 8)
		go s.keyboardWithSender(ctx, func(c p2p.Control) error { out <- c; return nil })
		s.Poll(true)
		for _, c := range []p2p.Control{{Type: "key", Key: "v", Down: true}, {Type: "key", Key: "v"}, {Type: "key", Key: "control"}, {Type: "move", X: .8}, {Type: "button", Button: 1}} {
			if err := s.SendControl(c); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		for range 3 {
			s.sendProgress.Add(1)
			time.Sleep(pasteIdleTimeout)
			synctest.Wait()
			if len(out) != 0 {
				t.Fatal("傳輸仍有進度時越過貼上")
			}
		}
		time.Sleep(pasteIdleTimeout)
		synctest.Wait()
		close(job.done)
		synctest.Wait()
		var got []p2p.Control
		for len(out) > 0 {
			got = append(got, <-out)
		}
		if len(got) != 3 || got[0].Key != "control" || got[1].X != .8 || got[2].Button != 1 {
			t.Fatal("後續輸入受阻或補送過期貼上", got)
		}
	})
}
func TestMissingClipboardAck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ack := make(chan error, 1)
		start := time.Now()
		unchanged := func() error { return nil }
		if waitClipboardAck(context.Background(), ack, "text", unchanged) == nil || time.Since(start) > time.Minute {
			t.Fatal("確認遺失後未釋放傳輸")
		}
		time.AfterFunc(time.Minute, func() { ack <- nil })
		if err := waitClipboardAck(context.Background(), ack, "image", unchanged); err != nil {
			t.Fatal(err)
		}
	})
}
