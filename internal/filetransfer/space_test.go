package filetransfer

import (
	"encoding/base64"
	"errors"
	"os"
	"testing"
	"time"

	"yourdesk/internal/agentremote"
	"yourdesk/internal/p2p"
)

func withAvailableSpace(t *testing.T, free uint64, known bool) {
	t.Helper()
	old := availableSpace
	availableSpace = func(*os.Root, uint64) (uint64, bool) { return free, known }
	t.Cleanup(func() { availableSpace = old })
}

func TestUploadChecksSpaceBeforeStarting(t *testing.T) {
	s, home := testSession(t)
	begin := func(name string, size int64) error {
		_, err := call(s, "begin", map[string]any{"path": name, "size": size})
		return err
	}
	withAvailableSpace(t, 1000, true)
	err := begin("large", 1001)
	var coded *p2p.CommandError
	if !errors.As(err, &coded) || coded.Code != agentremote.CodeNoSpace {
		t.Fatalf("應立即說明空間不足：%v", err)
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 || len(s.uploads) != 0 || s.reserved != 0 {
		t.Fatalf("留下 %d 個項目、%d 個上傳、%d 位元組額度", len(entries), len(s.uploads), s.reserved)
	}
	for name, size := range map[string]int64{"exact": 1000, "empty": 0} {
		if err := begin(name, size); err != nil {
			t.Errorf("%s：%v", name, err)
		}
	}
	// 無法得知剩餘空間的磁碟仍照常傳送。
	withAvailableSpace(t, 0, false)
	if err := begin("unknown", 1<<20); err != nil {
		t.Error(err)
	}
}

func TestAvailableSpaceOfTemporaryDirectory(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	free, known := queryAvailableSpace(root, 1)
	if !known || free < 1<<20 {
		t.Fatalf("剩餘空間為 %d，known=%v", free, known)
	}
	if err := EnsureSpace(root, 1<<62); !errors.Is(err, ErrNoSpace) || EnsureSpace(root, 1) != nil {
		t.Fatal("剩餘空間判斷不正確", err)
	}
	// 每個小檔案都會查詢；空間足夠時不得包含較慢的可釋放空間查詢。
	fastest := time.Hour
	for range 50 {
		started := time.Now()
		queryAvailableSpace(root, 1)
		fastest = min(fastest, time.Since(started))
	}
	if fastest > time.Millisecond {
		t.Fatalf("每次查詢至少需要 %v", fastest)
	}
}

// YOURDESK_SMALL_DISK 指定剩餘空間小於 40 MiB 的可寫入磁碟（掛載的映像檔或 tmpfs）。
func TestUploadToSmallDisk(t *testing.T) {
	disk := os.Getenv("YOURDESK_SMALL_DISK")
	if disk == "" {
		t.Skip("需指定小容量的測試磁碟")
	}
	home, err := os.MkdirTemp(disk, "upload-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	s, err := newSession(home, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	const size = 40 << 20
	if _, err := call(s, "begin", map[string]any{"path": "large", "size": size}); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("開始前沒有發現空間不足：%v", err)
	}
	// 傳送期間空間才被其他程式用完。
	withAvailableSpace(t, 0, false)
	id := startUpload(t, s, "large", size)
	data := base64.StdEncoding.EncodeToString(make([]byte, maxBlock))
	for offset := 0; err == nil && offset < size; offset += maxBlock {
		_, err = call(s, "write", map[string]any{"id": id, "offset": offset, "data": data})
	}
	if entries, _ := os.ReadDir(home); !errors.Is(err, ErrNoSpace) || len(entries) != 0 || s.reserved != 0 {
		t.Fatalf("%v，留下 %d 個項目、%d 位元組額度", err, len(entries), s.reserved)
	}
}
