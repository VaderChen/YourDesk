package clientui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"yourdesk/internal/settingsfile"
)

func updateFixture(size int) ([]byte, releaseAsset) {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i*31 + i>>9)
	}
	return data, releaseAsset{Name: "YourDesk-test-macos-arm64.dmg", URL: "https://github.com/VaderChen/YourDesk/releases/download/test/YourDesk-test-macos-arm64.dmg", Size: int64(size), Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(data))}
}

// 將更新程式對外的連線全部導向測試伺服器；程式碼仍使用正式網址。
func redirectUpdates(t *testing.T, handler http.HandlerFunc, dial func(ctx context.Context, address string) (net.Conn, error)) {
	t.Helper()
	s := httptest.NewUnstartedServer(handler)
	s.EnableHTTP2 = true
	s.StartTLS()
	address := s.Listener.Addr().String()
	if dial == nil {
		dial = func(ctx context.Context, address string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", address)
		}
	}
	old := http.DefaultTransport
	transport := &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx, address) }}
	http.DefaultTransport = transport
	t.Cleanup(func() {
		http.DefaultTransport = old
		transport.CloseIdleConnections()
		s.CloseClientConnections()
		s.Close()
	})
}

func runUpdateDownload(t *testing.T, asset releaseAsset, stall, patience time.Duration) (*releaseDownload, []byte, error) {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	d := &releaseDownload{asset: asset, client: &http.Client{}, stall: stall, patience: patience, pause: time.Millisecond, file: file}
	err = d.run(t.Context())
	data, readErr := os.ReadFile(file.Name())
	if readErr != nil {
		t.Fatal(readErr)
	}
	return d, data, err
}

// 每次只送一段就中斷；須從已收到的位置接續，不重複也不遺漏。
func TestUpdateDownloadResumesAfterDrops(t *testing.T) {
	data, asset := updateFixture(3<<20 + 17)
	for _, ranges := range []bool{true, false} {
		var mu sync.Mutex
		var offsets []int
		redirectUpdates(t, func(w http.ResponseWriter, r *http.Request) {
			offset := 0
			if ranges && r.Header.Get("Range") != "" {
				_, _ = fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &offset)
			}
			mu.Lock()
			offsets = append(offsets, offset)
			// 不支援接續的伺服器每次多送一些，最後一次才完整。
			end := min(len(data), offset+800<<10)
			if !ranges {
				end = min(len(data), len(offsets)*(1<<20+100))
			}
			mu.Unlock()
			w.Header().Set("Content-Length", fmt.Sprint(len(data)-offset))
			if offset > 0 {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, len(data)-1, len(data)))
				w.WriteHeader(http.StatusPartialContent)
			}
			_, _ = w.Write(data[offset:end])
			if end < len(data) {
				w.(http.Flusher).Flush()
				panic(http.ErrAbortHandler)
			}
		}, nil)
		d, got, err := runUpdateDownload(t, asset, 10*time.Second, time.Minute)
		if err != nil || !bytes.Equal(got, data) || !strings.HasSuffix(asset.Digest, fmt.Sprintf("%x", d.hash.Sum(nil))) {
			t.Fatalf("接續=%v：%v，內容 %d/%d", ranges, err, len(got), len(data))
		}
		mu.Lock()
		if len(offsets) < 3 || (offsets[len(offsets)-1] > 0) != ranges {
			t.Fatalf("接續=%v，要求位置 %v", ranges, offsets)
		}
		for i := 1; i < len(offsets) && ranges; i++ {
			if offsets[i] <= offsets[i-1] {
				t.Fatalf("沒有從中斷位置接續：%v", offsets)
			}
		}
		mu.Unlock()
	}
}

type frozenConn struct {
	net.Conn
	frozen *atomic.Bool
	closed chan struct{}
	once   sync.Once
}

func (c *frozenConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.frozen.Load() {
		<-c.closed // 如同更換網路：沒有資料，也沒有任何錯誤。
		return 0, net.ErrClosed
	}
	return n, err
}
func (c *frozenConn) Write(p []byte) (int, error) {
	if c.frozen.Load() {
		return len(p), nil
	}
	return c.Conn.Write(p)
}
func (c *frozenConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

// 更換網路後，原本的連線不再有回應也不會報錯；須改用新的連線接續。
func TestUpdateDownloadLeavesFrozenConnection(t *testing.T) {
	data, asset := updateFixture(2<<20 + 5)
	var frozen atomic.Bool
	var dials, requests atomic.Int32
	redirectUpdates(t, func(w http.ResponseWriter, r *http.Request) {
		switch requests.Add(1) {
		case 1:
			w.Header().Set("Content-Length", fmt.Sprint(len(data)))
			_, _ = w.Write(data[:300<<10])
			w.(http.Flusher).Flush()
			time.Sleep(50 * time.Millisecond)
			frozen.Store(true)
			<-r.Context().Done()
			return
		case 2: // 重新連線後，伺服器收下要求卻沒有任何回應。
			<-r.Context().Done()
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}, func(ctx context.Context, address string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
		if err != nil {
			return nil, err
		}
		if dials.Add(1) > 1 {
			return conn, nil
		}
		return &frozenConn{Conn: conn, frozen: &frozen, closed: make(chan struct{})}, nil
	})
	started := time.Now()
	_, got, err := runUpdateDownload(t, asset, 300*time.Millisecond, 30*time.Second)
	if err != nil || !bytes.Equal(got, data) || dials.Load() < 2 {
		t.Fatalf("%v，內容 %d/%d，連線 %d 次，%v", err, len(got), len(data), dials.Load(), time.Since(started))
	}
}

// 內容已收齊而連線沒有正常結束：不得再要求檔案以外的範圍。
func TestUpdateDownloadFinishesWithLastByte(t *testing.T) {
	data, asset := updateFixture(300 << 10)
	var requests atomic.Int32
	redirectUpdates(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write(data)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}, nil)
	started := time.Now()
	_, got, err := runUpdateDownload(t, asset, 20*time.Second, time.Minute)
	if err != nil || !bytes.Equal(got, data) || requests.Load() != 1 || time.Since(started) > 10*time.Second {
		t.Fatalf("%v，內容 %d/%d，要求 %d 次，%v", err, len(got), len(data), requests.Load(), time.Since(started))
	}
}

func TestUpdateDownloadStopsWhenItCannotContinue(t *testing.T) {
	data, asset := updateFixture(1 << 20)
	var requests atomic.Int32
	partial := func(w http.ResponseWriter) {
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		_, _ = w.Write(data[:100<<10])
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}
	for name, test := range map[string]struct {
		later func(w http.ResponseWriter)
		want  error
		least int32
		most  int32
	}{
		"一開始就失敗":  {nil, errUpdateRejected, 1, 1},
		"檔案已移除":   {func(w http.ResponseWriter) { w.WriteHeader(404) }, errUpdateRejected, 2, 2},
		"位置不符":    {func(w http.ResponseWriter) { w.Header().Set("Content-Range", "bytes 5-9/10"); w.WriteHeader(206) }, errUpdateRejected, 2, 2},
		"一直沒有新進展": {partial, errUpdateIncomplete, updateAttempts, 100},
		"伺服器持續忙碌": {func(w http.ResponseWriter) { w.WriteHeader(503) }, errUpdateIncomplete, updateAttempts, 100},
	} {
		requests.Store(0)
		redirectUpdates(t, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case test.later == nil:
				w.WriteHeader(503)
			case requests.Load() == 0:
				requests.Add(1)
				partial(w)
				return
			default:
				requests.Add(1)
				test.later(w)
				return
			}
			requests.Add(1)
		}, nil)
		_, _, err := runUpdateDownload(t, asset, 5*time.Second, 30*time.Millisecond)
		if got := requests.Load(); !errors.Is(err, test.want) || got < test.least || got > test.most {
			t.Errorf("%s：%v，要求 %d 次", name, err, got)
		}
	}
}

func TestUpdateDownloadKeepsOnlyVerifiedPackage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	data, asset := updateFixture(200 << 10)
	redirectUpdates(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(data) }, nil)
	dir := filepath.Join(home, "Downloads", "YourDesk")
	names := func() (list []string) {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			list = append(list, entry.Name())
		}
		return
	}
	bad := asset
	bad.Digest = "sha256:" + strings.Repeat("0", 64)
	if _, err := downloadRelease(t.Context(), bad, nil); err == nil || len(names()) != 0 {
		t.Fatalf("內容不符仍留下檔案：%v，%v", err, names())
	}
	var last atomic.Int64
	path, err := downloadRelease(t.Context(), asset, last.Store)
	if err != nil || last.Load() != asset.Size || verifyDownloadedRelease(path, asset) != nil || len(names()) != 1 {
		t.Fatalf("%v，進度 %d，%v", err, last.Load(), names())
	}
}

// 開機時網路未就緒：不得視為已檢查而再等 12 小時。
func TestUpdateCheckRetriesSoonAfterFailure(t *testing.T) {
	t.Setenv("YOURDESK_TEST_UPDATE", "")
	t.Setenv("YOURDESK_TEST_UPDATE_NOTES", "")
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	online := false
	http.DefaultTransport = updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		if !online {
			return nil, errors.New("offline")
		}
		body, _ := json.Marshal(githubRelease{Tag: "1.26.0101-build-0001"})
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body))}, nil
	})
	dir := t.TempDir()
	u := newUpdateManager(t.Context(), dir)
	for _, want := range []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute} {
		u.retryAt = time.Time{}
		if !u.checkDue() {
			t.Fatal("失敗後應再次檢查")
		}
		u.check(t.Context(), false)
		if wait := time.Until(u.retryAt); u.checkDue() || wait > want || wait < want-time.Minute {
			t.Fatalf("下次檢查在 %v 後，應為 %v", wait, want)
		}
	}
	u.failures = 1000
	if u.check(t.Context(), false); time.Until(u.retryAt) > updateInterval || time.Until(u.retryAt) < updateInterval-time.Minute {
		t.Fatalf("連續失敗的等待時間不正確：%v", time.Until(u.retryAt))
	}
	if !newUpdateManager(t.Context(), dir).checkDue() {
		t.Fatal("重新啟動後應立即再試")
	}
	u.failures, u.retryAt = 0, time.Time{}
	for range 9 { // 離線時反覆手動檢查，不可延後網路恢復後的自動檢查。
		u.check(t.Context(), true)
	}
	if !u.checkDue() {
		t.Fatal("手動檢查失敗延後了自動檢查", u.retryAt)
	}
	online = true
	u.check(t.Context(), false)
	if u.checkDue() || !u.retryAt.IsZero() || u.failures != 0 || newUpdateManager(t.Context(), dir).checkDue() {
		t.Fatal("成功後應等待下一個週期")
	}
}

func TestInstalledUpdatePackageIsRemoved(t *testing.T) {
	if !automaticUpdateSupported(runtime.GOOS, "a.dmg") && !automaticUpdateSupported(runtime.GOOS, "a-portable.zip") {
		t.Skip("此系統不支援自動更新")
	}
	t.Setenv("YOURDESK_TEST_UPDATE", "")
	t.Setenv("YOURDESK_TEST_UPDATE_NOTES", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	folder := filepath.Join(home, "Downloads", "YourDesk")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	name := "YourDesk-new-macos-arm64.dmg"
	if runtime.GOOS == "windows" {
		name = "YourDesk-new-windows-x64-portable.zip"
	}
	path, other := filepath.Join(folder, name), filepath.Join(folder, "old-"+name)
	exists := func(name string) bool { _, err := os.Lstat(name); return err == nil }
	for _, test := range []struct {
		what, version string
		size          int64
		removed       bool
	}{
		{"已安裝", currentVersion(), 7, true},
		{"尚未安裝", "1.99.1231 build 2359", 7, false},
		{"內容已不是原本的套件", currentVersion(), 8, false},
	} {
		dir := t.TempDir()
		for _, file := range []string{path, other} {
			if err := os.WriteFile(file, []byte("package"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		asset := releaseAsset{Name: name, URL: "https://github.com/VaderChen/YourDesk/releases/download/test/" + name, Size: test.size}
		if err := settingsfile.Save(filepath.Join(dir, "updates.json"), updateStatus{Available: true, Version: test.version, Asset: asset, DownloadPath: path}); err != nil {
			t.Fatal(err)
		}
		u := newUpdateManager(t.Context(), dir)
		if !exists(path) {
			t.Fatal("啟動時不得立即清除；更新工具可能仍要還原")
		}
		u.mu.Lock()
		u.state.Opening = true
		u.mu.Unlock()
		u.removeInstalledPackage()
		if !exists(path) {
			t.Fatal("使用中的套件遭清除")
		}
		u.mu.Lock()
		u.state.Opening = false
		u.mu.Unlock()
		u.removeInstalledPackage()
		if exists(path) == test.removed || !exists(other) {
			t.Fatalf("%s：套件存在=%v，其他檔案存在=%v", test.what, exists(path), exists(other))
		}
		if again := newUpdateManager(t.Context(), dir).snapshot(); (again.DownloadPath == "") != test.removed {
			t.Fatalf("%s：保存的路徑為 %q", test.what, again.DownloadPath)
		}
	}
}
