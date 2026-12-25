//go:build darwin || linux

package clientui

import (
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 真正的瀏覽器引擎與正式頁面 → 正式本機伺服器設定 → 真實 Remote 執行檔 → TLS/P2P → 被控端檔案系統。
// 各段分開測試時看不出兩端參數不一致的問題，因此從使用者選取檔案起整條走過。
func TestFilesPageEndToEnd(t *testing.T) {
	binary := os.Getenv("YOURDESK_TERMINAL_SMOKE_BINARY")
	if binary == "" || os.Getenv("YOURDESK_PLAYWRIGHT_MODULE") == "" {
		t.Skip("需指定 Remote binary 與 Playwright 模組")
	}
	e := newFilesEndToEnd(t, binary, 8*time.Minute) // 舊版被控端逐塊傳送，需要較長時間。
	if err := os.WriteFile(filepath.Join(e.home, "existing.txt"), []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	current := e.connect("first")
	mux := http.NewServeMux()
	mux.HandleFunc("/api/", e.app.api)
	web, _ := fs.Sub(assets, "web")
	mux.Handle("/", http.FileServer(http.FS(web)))
	// 測試控制不經正式伺服器；等待舊版被控端釋放前一條連線會超過它的 15 秒逾時。
	control := http.NewServeMux()
	control.HandleFunc("/test/disconnect", func(http.ResponseWriter, *http.Request) {
		_ = current.cmd.Process.Kill()
		e.wait("舊程序結束", func() bool { e.app.mu.Lock(); defer e.app.mu.Unlock(); return e.app.children["viewer:one"] == nil })
	})
	control.HandleFunc("/test/connect", func(_ http.ResponseWriter, r *http.Request) { current = e.connect(r.URL.Query().Get("instance")) })
	controller := httptest.NewServer(control)
	t.Cleanup(controller.Close)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := newUIServer(listener.Addr().String(), mux)
	e.app.origin = "http://" + listener.Addr().String() // 須在接受要求前設定，與正式啟動順序相同。
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	address := e.app.origin + "/files.html#" + url.Values{"token": {e.app.token}, "session": {"viewer:one"}, "instance": {"first"}, "name": {"Demo"}, "language": {"zh-Hant"}, "hints": {"0"}, "theme": {"dark"}}.Encode()
	if _, _, err := parseFilesAddress(address); err != nil {
		t.Fatal(err)
	}
	expected := os.Getenv("YOURDESK_FILES_EXPECT_ACTION")
	if expected == "" {
		expected = "writes"
	}
	script, _ := filepath.Abs("../../scripts/smoke-files-upload.cjs")
	cmd := exec.CommandContext(e.ctx, "node", script)
	cmd.Env = append(os.Environ(), "FILES_URL="+address, "FILES_CONTROL_URL="+controller.URL, "FILES_REMOTE_HOME="+e.home, "FILES_EXPECT_ACTION="+expected, "HOME="+os.Getenv("YOURDESK_BROWSER_HOME"))
	output, err := cmd.CombinedOutput()
	for line := range strings.Lines(string(output)) {
		t.Log(strings.TrimSpace(line))
	}
	if err != nil {
		t.Fatal(err)
	}
}
