//go:build darwin || linux

package clientui

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"yourdesk/internal/commandsession"
	"yourdesk/internal/hostsession"
	"yourdesk/internal/security"
	"yourdesk/internal/signaling"
)

// filesEndToEnd 串接正式 UI API、真實 Remote 執行檔（標準輸入輸出管線）、TLS/P2P 與被控端檔案系統。
type filesEndToEnd struct {
	ctx     context.Context
	app     *server
	home    string
	mode    string // 空白為檔案傳輸，terminal 為命令列。
	wait    func(what string, ready func() bool)
	connect func(instance string) *process
}

// YOURDESK_FILES_HOST_BINARY 可指定以舊版程式碼建置的被控端；它以 HOME 為家目錄，
// 從環境變數讀取監聽位址與密鑰。未指定時使用目前的程式碼。
func newFilesEndToEnd(t *testing.T, binary string, limit time.Duration) *filesEndToEnd {
	t.Helper()
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("YOURDESK_AUTH_LOG_DIR", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	t.Cleanup(cancel)
	app := &server{children: map[string]*process{}, token: "local-e2e-token", viewerClosed: make(chan struct{}, 8), connected: make(chan struct{}, 8)}
	t.Cleanup(func() {
		app.mu.Lock()
		defer app.mu.Unlock()
		for _, p := range app.children {
			_ = p.cmd.Process.Kill()
		}
	})
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	l.Close()
	secretText, _ := security.NewSecret()
	secret, _ := security.DecodeSecret(secretText)
	if host := os.Getenv("YOURDESK_FILES_HOST_BINARY"); host != "" {
		cmd := exec.CommandContext(ctx, host)
		cmd.Env = append(os.Environ(), "YOURDESK_TEST_LISTEN="+address, "YOURDESK_TEST_SECRET="+secretText)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	} else {
		go signaling.ListenDirect(ctx, address, secret, func(c context.Context, s *signaling.Client) {
			_ = hostsession.Stream(c, s, hostsession.Options{Headless: true})
		})
	}
	wait := func(what string, ready func() bool) {
		t.Helper()
		for !ready() {
			if ctx.Err() != nil {
				t.Fatal("逾時：" + what)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	wait("被控端監聽", func() bool {
		conn, err := net.DialTimeout("tcp", address, 50*time.Millisecond)
		if err == nil {
			conn.Close()
		}
		return err == nil
	})
	e := &filesEndToEnd{ctx: ctx, app: app, home: home, wait: wait}
	e.connect = func(instance string) *process {
		t.Helper()
		// 舊版被控端在發現前一條連線已斷之前會回覆忙碌；比照使用者操作再連一次。
		for {
			app.mu.Lock()
			option := "-file-transfer"
			if e.mode == "terminal" {
				option = "-terminal"
			}
			err := app.start("viewer", "one", binary, []string{commandsession.Argument, "-room", address, "-secret-stdin", option})
			if err != nil {
				app.mu.Unlock()
				t.Fatal(err)
			}
			p := app.children["viewer:one"]
			p.fileConnection, p.terminalConnection, p.terminalInstance = e.mode == "", e.mode == "terminal", instance
			err = json.NewEncoder(p.stdin).Encode(map[string]string{"secret": secretText})
			app.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			connected := false
			wait("檢視端連線 "+instance, func() bool {
				app.mu.Lock()
				defer app.mu.Unlock()
				connected = p.stage == "connected"
				return connected || app.children["viewer:one"] != p
			})
			if connected {
				return p
			}
			time.Sleep(time.Second)
		}
	}
	return e
}

// 下載途中強制結束檢視端，重新連線後續傳；再以頁面的上傳核心傳回同一份內容。
func TestFilesRemoteBinaryEndToEnd(t *testing.T) {
	binary := os.Getenv("YOURDESK_TERMINAL_SMOKE_BINARY")
	if binary == "" {
		t.Skip("需指定 Client binary")
	}
	e := newFilesEndToEnd(t, binary, 4*time.Minute) // 平常約 10 秒；忙碌的電腦加上競爭檢查可能超過 1 分鐘。
	ctx, app, home, wait, connect := e.ctx, e.app, e.home, e.wait, e.connect
	data := make([]byte, 48<<20+321)
	for i := range data {
		data[i] = byte(i*13 + i>>12)
	}
	if err := os.WriteFile(filepath.Join(home, "source.bin"), data, 0600); err != nil {
		t.Fatal(err)
	}
	first := connect("first")
	web := httptest.NewServer(http.HandlerFunc(app.api))
	defer web.Close()
	app.origin = web.URL
	client := &fileDownloadClient{endpoint: web.URL + "/api/files", token: app.token, session: "viewer:one", instance: "first", downloads: t.TempDir(),
		client: &http.Client{Transport: &http.Transport{MaxConnsPerHost: downloadWindow + 1, MaxIdleConnsPerHost: downloadWindow + 1}, Timeout: stallResponse}}
	var location struct{ Path string }
	if err := client.call(ctx, "location", map[string]any{}, &location); err != nil {
		t.Fatal(err)
	}
	remote := location.Path + "/source.bin"

	if app.transferAwake.Held() {
		t.Error("尚未傳檔就防止休眠")
	}
	control := newFileDownloadControl(ctx, nil)
	type result struct {
		file preparedFile
		err  error
	}
	done := make(chan result, 1)
	started := time.Now()
	go func() { file, err := client.prepareControlled(control, remote); done <- result{file, err} }()
	wait("下載開始", func() bool { return control.snapshot().Received > 8<<20 })
	if !app.transferAwake.Held() {
		t.Error("下載期間沒有防止休眠")
	}
	if err := first.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	wait("偵測到中斷", func() bool { return control.snapshot().State == "interrupted" })
	interrupted := control.snapshot().Received
	if interrupted <= 8<<20 || interrupted >= int64(len(data)) {
		t.Fatalf("中斷位置：%d", interrupted)
	}
	wait("舊程序結束", func() bool { app.mu.Lock(); defer app.mu.Unlock(); return app.children["viewer:one"] == nil })
	connect("second")
	if _, err := client.rebind(web.URL + "/files.html#token=" + app.token + "&session=viewer%3Aone&instance=second"); err != nil {
		t.Fatal(err)
	}
	if err := control.resume(); err != nil {
		t.Fatal(err)
	}
	out := <-done
	if out.err != nil {
		t.Fatal(out.err)
	}
	t.Logf("下載 %d MiB，於 %d MiB 中斷後續傳，共 %v", len(data)>>20, interrupted>>20, time.Since(started).Round(time.Millisecond))
	if actual, err := os.ReadFile(out.file.Path); err != nil || !bytes.Equal(actual, data) {
		t.Fatal("下載內容不符", err)
	}

	if _, err := exec.LookPath("node"); err != nil {
		t.Log("沒有 node，略過上傳")
		return
	}
	core, _ := filepath.Abs("web/files-core.js")
	script := `const F=require(process.argv[1]),d=require('fs').readFileSync(process.argv[2]),url=process.argv[3];
const call=async(action,params)=>{const r=await fetch(url+'/api/files',{method:'POST',headers:{'Content-Type':'application/json','X-YourDesk-Token':'local-e2e-token',Origin:url},body:JSON.stringify({session:'viewer:one',instance:'second',action,params})});const o=await r.json();if(!r.ok)throw Error(JSON.stringify(o));return o;};
F.upload({path:process.argv[4],size:d.length,file:new Blob([d])},call,()=>{},{}).catch(e=>{console.error(e);process.exit(1);});`
	started = time.Now()
	if output, err := exec.CommandContext(ctx, "node", "-e", script, core, filepath.Join(home, "source.bin"), web.URL, location.Path+"/uploaded.bin").CombinedOutput(); err != nil {
		t.Fatalf("上傳失敗：%v %s", err, output)
	}
	t.Logf("上傳 %d MiB，%v", len(data)>>20, time.Since(started).Round(time.Millisecond))
	if actual, err := os.ReadFile(filepath.Join(home, "uploaded.bin")); err != nil || !bytes.Equal(actual, data) {
		t.Fatal("上傳內容不符", err)
	}
}
