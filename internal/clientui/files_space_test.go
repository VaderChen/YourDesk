package clientui

import (
	"errors"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"yourdesk/internal/filetransfer"
)

func TestDownloadChecksSpaceBeforeReading(t *testing.T) {
	old := ensureDownloadSpace
	t.Cleanup(func() { ensureDownloadSpace = old })
	var asked int64
	ensureDownloadSpace = func(_ *os.Root, size int64) error { asked = size; return filetransfer.ErrNoSpace }
	var reads atomic.Int32
	data := make([]byte, 100<<10)
	client := controlledDownloadFixture(t, data, func(_ http.ResponseWriter, _ *http.Request, request controlledDownloadRequest) bool {
		if request.Action == "read" {
			reads.Add(1)
		}
		return false
	})
	_, err := client.prepare(t.Context(), "fixture.txt", nil)
	if entries, _ := os.ReadDir(client.downloads); !errors.Is(err, filetransfer.ErrNoSpace) || asked != int64(len(data)) || reads.Load() != 0 || len(entries) != 0 {
		t.Fatalf("%v，查詢 %d，讀取 %d 次，留下 %d 個檔案", err, asked, reads.Load(), len(entries))
	}
}

// 下載期間空間才用完；見 filetransfer.TestUploadToSmallDisk。
func TestDownloadToSmallDisk(t *testing.T) {
	disk := os.Getenv("YOURDESK_SMALL_DISK")
	if disk == "" {
		t.Skip("需指定小容量的測試磁碟")
	}
	client := controlledDownloadFixture(t, []byte(strings.Repeat("0123456789abcdef", 40<<16)), nil)
	var err error
	if client.downloads, err = os.MkdirTemp(disk, "download-"); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(client.downloads)
	if _, err = client.prepare(t.Context(), "fixture.txt", nil); !errors.Is(err, filetransfer.ErrNoSpace) {
		t.Fatalf("開始前沒有發現空間不足：%v", err)
	}
	old := ensureDownloadSpace
	t.Cleanup(func() { ensureDownloadSpace = old })
	ensureDownloadSpace = func(*os.Root, int64) error { return nil }
	_, err = client.prepare(t.Context(), "fixture.txt", nil)
	if entries, _ := os.ReadDir(client.downloads); !errors.Is(err, filetransfer.ErrNoSpace) || len(entries) != 0 {
		t.Fatalf("%v，留下 %d 個檔案", err, len(entries))
	}
}
