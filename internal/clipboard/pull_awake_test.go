package clipboard

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"yourdesk/internal/awake"
	"yourdesk/internal/p2p"
)

func TestOnlyClipboardContentPreventsSleep(t *testing.T) {
	original := transferAwake
	t.Cleanup(func() { transferAwake = original })

	transferAwake = new(awake.Lease)
	o, _ := smallOffer(t, []int{10, -1, pullReadSize + 5})
	out := make([]byte, pullReadSize)
	_, _ = o.read(1, 0, out)  // 目錄沒有內容。
	_, _ = o.read(0, 10, out) // 已到結尾。
	if transferAwake.Held() {
		t.Fatal("沒有傳輸內容就防止休眠")
	}
	if n, err := o.read(2, 0, out); err != nil || n != pullReadSize || !transferAwake.Held() {
		t.Fatalf("讀取對端內容：%d %v，防止休眠 %v", n, err, transferAwake.Held())
	}

	// 被讀取的一端只有在要求有效時才算傳輸；沒有連線，內容不會真正送出。
	source := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(source, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s := New()
	s.peer = &p2p.Peer{}
	s.pull.snapshots = map[string]*pullSnapshot{"offer": {id: "offer", file: file, entries: []pullEntry{{Name: "a", Size: 5}}}}
	for offer, want := range map[string]bool{"missing": false, "offer": true} {
		transferAwake = new(awake.Lease)
		s.servePull(ctx, packet{Type: "pull-read", ID: pullID(), Offer: offer, Length: 5})
		if transferAwake.Held() != want {
			t.Errorf("對端讀取 %s 時防止休眠為 %v", offer, !want)
		}
	}
}
