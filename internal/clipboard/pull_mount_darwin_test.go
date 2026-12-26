//go:build darwin && cgo

package clipboard

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type failingContent struct {
	io.ReadSeeker
	left int64
}

func (f *failingContent) Read(p []byte) (int, error) {
	if f.left <= 0 {
		return 0, errors.New("遠端連線中斷")
	}
	n, err := f.ReadSeeker.Read(p[:min(int64(len(p)), f.left)])
	f.left -= int64(n)
	return n, err
}

// 連線結束得比卸載早，macOS 就會把殘缺內容當成完整檔案。
func TestDAVReleasesBeforeEndingFailedTransfer(t *testing.T) {
	released, received := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveDAVFile(w, r, "file", time.Now(), &failingContent{io.NewSectionReader(zeroes{}, 0, 1<<20), 300_000}, func() {
			select {
			case <-received:
				t.Error("連線在卸載之前結束")
			case <-time.After(100 * time.Millisecond):
			}
			close(released)
		})
	}))
	defer server.Close()
	response, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	n, err := io.Copy(io.Discard, response.Body)
	close(received)
	if err == nil || n > 300_000 {
		t.Fatalf("殘缺內容沒有回報錯誤：%d %v", n, err)
	}
	<-released
}

type zeroes struct{}

func (zeroes) ReadAt(p []byte, _ int64) (int, error) { clear(p); return len(p), nil }

func TestReleaseOffersWaitsForEveryMount(t *testing.T) {
	var released atomic.Int32
	pullMounts.Lock()
	for _, name := range []string{"/test/a", "/test/b"} {
		pullMounts.roots[name] = sync.OnceFunc(func() {
			time.Sleep(50 * time.Millisecond)
			released.Add(1)
			pullMounts.Lock()
			delete(pullMounts.roots, name)
			pullMounts.Unlock()
		})
	}
	pullMounts.Unlock()
	// 結束流程先在背景開始卸載，最後再呼叫一次；後者須等先前開始的卸載完成。
	go ReleaseOffers()
	time.Sleep(10 * time.Millisecond)
	ReleaseOffers()
	if released.Load() != 2 || isPullPath("/test/a/file") {
		t.Fatalf("程式結束前只釋放了 %d 份", released.Load())
	}
	ReleaseOffers()
}

// 由 macOS 真正掛載並複製，不使用剪貼簿。可能觸發網路卷宗授權，因此須明確啟用。
func TestMountedCopyNeverTruncatesSilently(t *testing.T) {
	if os.Getenv("YOURDESK_CLIPBOARD_MOUNT") != "1" {
		t.Skip("set YOURDESK_CLIPBOARD_MOUNT=1")
	}
	data := make([]byte, 24<<20+7)
	random := rand.NewChaCha8([32]byte{1})
	_, _ = random.Read(data)
	source := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"完整", "讀取失敗", "工作階段結束"} {
		for round := range 5 {
			ctx, cancel := context.WithCancel(context.Background())
			s := New()
			s.clipCtx = ctx
			file, err := os.Open(source)
			if err != nil {
				t.Fatal(err)
			}
			left := int64(len(data)) + 1
			if scenario == "讀取失敗" {
				left = int64(1+round*4) << 20
			}
			offer := &pullOffer{id: pullID(), s: s, entries: []pullEntry{{Name: "file.bin", Size: int64(len(data))}}}
			mount, release, err := mountOffer(offer, func(int) io.ReadSeeker {
				return &failingContent{io.NewSectionReader(slowFile{ctx, file}, 0, int64(len(data))), left}
			})
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "工作階段結束" {
				time.AfterFunc(time.Duration(20+round*30)*time.Millisecond, func() { cancel(); ReleaseOffers() })
			}
			target := filepath.Join(t.TempDir(), "copy")
			started := time.Now()
			copied := exec.Command("/bin/cp", filepath.Join(mount, "file.bin"), target).Run() == nil
			elapsed := time.Since(started)
			same := exec.Command("/usr/bin/cmp", "-s", source, target).Run() == nil
			if copied && !same {
				t.Errorf("%s 第 %d 次：複製回報成功，但檔案殘缺", scenario, round)
			}
			if scenario == "完整" && !copied {
				t.Errorf("完整內容複製失敗")
			}
			if scenario != "完整" && copied {
				t.Logf("%s 第 %d 次：複製在中斷前已完成", scenario, round)
			}
			if elapsed > 15*time.Second {
				t.Errorf("%s 第 %d 次：複製卡住 %v", scenario, round, elapsed)
			}
			releasing := time.Now()
			release()
			cancel()
			file.Close()
			t.Logf("%s 第 %d 次：複製 %v，釋放 %v", scenario, round, elapsed.Round(time.Millisecond), time.Since(releasing).Round(time.Millisecond))
			if _, err := os.Lstat(mount); !os.IsNotExist(err) {
				t.Errorf("%s 第 %d 次：掛載點沒有移除：%v", scenario, round, err)
			}
		}
	}
}

// 整份下載落後於讀取進度時，macOS 會以範圍要求提前讀取，最後一段超出檔尾；檔案不可因此變長，內容也不應傳兩次。
func TestMountedCopyKeepsExactLength(t *testing.T) {
	if os.Getenv("YOURDESK_CLIPBOARD_MOUNT") != "1" {
		t.Skip("set YOURDESK_CLIPBOARD_MOUNT=1")
	}
	data := make([]byte, 5<<20+7)
	_, _ = rand.NewChaCha8([32]byte{2}).Read(data)
	s := New()
	s.clipCtx = t.Context()
	var delivered atomic.Int64
	mount, release, err := mountOffer(&pullOffer{id: pullID(), s: s, entries: []pullEntry{{Name: "file.bin", Size: int64(len(data))}}}, func(int) io.ReadSeeker {
		return io.NewSectionReader(&laggingDownload{data: data, delivered: &delivered}, 0, int64(len(data)))
	})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	target := filepath.Join(t.TempDir(), "copy")
	if output, err := exec.Command("/bin/cp", filepath.Join(mount, "file.bin"), target).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, output)
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("內容不符：長度 %d，應為 %d：%v", len(got), len(data), err)
	}
	if n := delivered.Load(); n != int64(len(data)) {
		t.Fatalf("檔案 %d 位元組，實際傳送 %d", len(data), n)
	}
}

// 由檔頭開始的是整份下載，約 4 MB/s；其他位置開始的要求沒有延遲。
type laggingDownload struct {
	data      []byte
	delivered *atomic.Int64
	whole     bool
}

func (l *laggingDownload) ReadAt(p []byte, offset int64) (int, error) {
	if l.whole = l.whole || offset == 0; l.whole {
		time.Sleep(time.Duration(len(p)) * time.Second / (4 << 20))
	}
	n := copy(p, l.data[offset:])
	l.delivered.Add(int64(n))
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// 約 60 MB/s，讓中斷發生在複製途中；工作階段結束後讀取失敗。
type slowFile struct {
	ctx  context.Context
	file *os.File
}

func (s slowFile) ReadAt(p []byte, offset int64) (int, error) {
	time.Sleep(time.Duration(len(p)) * time.Second / (60 << 20))
	if s.ctx.Err() != nil {
		return 0, s.ctx.Err()
	}
	return s.file.ReadAt(p, offset)
}

func mountTestFile(t *testing.T) (string, func()) {
	t.Helper()
	s := New()
	s.clipCtx = context.Background()
	mount, release, err := mountOffer(&pullOffer{id: pullID(), s: s, entries: []pullEntry{{Name: "file.bin", Size: 5}}}, func(int) io.ReadSeeker { return strings.NewReader("hello") })
	if err != nil {
		t.Fatal(err)
	}
	return mount, release
}

func TestMountHelper(t *testing.T) {
	if os.Getenv("YOURDESK_TEST_MOUNT") == "" {
		t.Skip("只供 TestOrphanedMountIsRemoved 啟動")
	}
	mount, _ := mountTestFile(t)
	os.Stdout.WriteString("ready " + mount + "\n")
	time.Sleep(time.Minute)
}

func TestOrphanedMountIsRemoved(t *testing.T) {
	if os.Getenv("YOURDESK_CLIPBOARD_MOUNT") != "1" {
		t.Skip("set YOURDESK_CLIPBOARD_MOUNT=1")
	}
	active, release := mountTestFile(t)
	defer release()
	cmd, orphan := startHelper(t, "TestMountHelper", "YOURDESK_TEST_MOUNT=1")
	removeOrphanedMounts()
	if !mountListed(orphan) || !mountListed(active) {
		t.Fatal("清除了仍有程式服務的掛載")
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if !mountListed(orphan) {
		t.Fatal("強制終止後掛載已自行消失，無法驗證清除")
	}
	started := time.Now()
	removeOrphanedMounts()
	if mountListed(orphan) {
		t.Fatal("無人服務的掛載沒有清除")
	}
	if _, err := os.Lstat(orphan); !os.IsNotExist(err) {
		t.Fatal("掛載點目錄沒有移除", err)
	}
	t.Logf("清除耗時 %v", time.Since(started).Round(time.Millisecond))
	if data, err := os.ReadFile(filepath.Join(active, "file.bin")); err != nil || string(data) != "hello" {
		t.Fatalf("使用中的掛載受到影響：%q %v", data, err)
	}
}
