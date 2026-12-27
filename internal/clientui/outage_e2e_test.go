//go:build darwin || linux

package clientui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"yourdesk/internal/hostsession"
	"yourdesk/internal/security"
	"yourdesk/internal/signaling"
)

const outageHostPID = "YOURDESK_TEST_HOST_PID_FILE"

// 不是測試：由 pausableHost 以另一個程序執行，才能單獨暫停被控端。
func TestOutageHostProcess(t *testing.T) {
	pidFile, address := os.Getenv(outageHostPID), os.Getenv("YOURDESK_TEST_LISTEN")
	if pidFile == "" || address == "" {
		t.Skip("僅供其他測試啟動")
	}
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	secret, err := security.DecodeSecret(os.Getenv("YOURDESK_TEST_SECRET"))
	if err != nil {
		t.Fatal(err)
	}
	_ = signaling.ListenDirect(context.Background(), address, secret, func(c context.Context, s *signaling.Client) {
		_ = hostsession.Stream(c, s, hostsession.Options{Headless: true})
	})
}

// pausableHost 讓 newFilesEndToEnd 使用獨立的被控端程序。暫停該程序時完全不收送封包，
// 對檢視端而言與網路中斷相同，不需要變更系統的網路設定。
func pausableHost(t *testing.T) (outage func(time.Duration)) {
	t.Helper()
	dir := t.TempDir()
	helper, pidFile := filepath.Join(dir, "host.sh"), filepath.Join(dir, "pid")
	// macOS 經由系統 Shell 啟動時會移除函式庫路徑，須重新指定。
	script := fmt.Sprintf("#!/bin/sh\nexport DYLD_LIBRARY_PATH='%s'\nexec '%s' -test.run '^TestOutageHostProcess$'\n", os.Getenv("DYLD_LIBRARY_PATH"), os.Args[0])
	if err := os.WriteFile(helper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(outageHostPID, pidFile)
	t.Setenv("YOURDESK_FILES_HOST_BINARY", helper)
	return func(length time.Duration) {
		t.Helper()
		data, err := os.ReadFile(pidFile)
		pid, _ := strconv.Atoi(string(data))
		if err != nil || pid <= 1 || pid == os.Getpid() {
			t.Fatal("無法取得被控端程序", err)
		}
		if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
			t.Fatal(err)
		}
		time.Sleep(length)
		if err := syscall.Kill(pid, syscall.SIGCONT); err != nil {
			t.Fatal(err)
		}
	}
}

// 改走另一條網路約需 12 秒；期間傳輸只能停頓，不可要求使用者手動繼續。
const testOutage = 12 * time.Second

func outageServer(t *testing.T, app *server) string {
	t.Helper()
	web := httptest.NewUnstartedServer(nil)
	web.Config = newUIServer(web.Listener.Addr().String(), http.HandlerFunc(app.api)) // 正式的期限設定也要納入。
	web.Start()
	t.Cleanup(web.Close)
	app.origin = web.URL
	return web.URL
}

func TestFilesContinueAfterOutage(t *testing.T) {
	binary := os.Getenv("YOURDESK_TERMINAL_SMOKE_BINARY")
	if binary == "" || testing.Short() {
		t.Skip("需指定 Client binary")
	}
	outage := pausableHost(t)
	e := newFilesEndToEnd(t, binary, 100*time.Second)
	data := make([]byte, 24<<20+321)
	for i := range data {
		data[i] = byte(i*13 + i>>12)
	}
	if err := os.WriteFile(filepath.Join(e.home, "source.bin"), data, 0600); err != nil {
		t.Fatal(err)
	}
	e.connect("first")
	address := outageServer(t, e.app)
	client := &fileDownloadClient{endpoint: address + "/api/files", token: e.app.token, session: "viewer:one", instance: "first", downloads: t.TempDir(),
		client: &http.Client{Transport: &http.Transport{MaxConnsPerHost: downloadWindow + 1, MaxIdleConnsPerHost: downloadWindow + 1}, Timeout: stallResponse}}
	var location struct{ Path string }
	if err := client.call(e.ctx, "location", map[string]any{}, &location); err != nil {
		t.Fatal(err)
	}

	control := newFileDownloadControl(e.ctx, nil)
	defer control.stop()
	type result struct {
		file preparedFile
		err  error
	}
	downloaded := make(chan result, 1)
	go func() {
		file, err := client.prepareControlled(control, location.Path+"/source.bin")
		downloaded <- result{file, err}
	}()
	e.wait("下載開始", func() bool { return control.snapshot().Received > 4<<20 })
	// 啟動上傳需要一點時間，本機的下載可能在這之前就已完成；先暫停，到中斷之前才繼續。
	if _, err := control.pause(); err != nil {
		t.Fatal("下載在中斷前已結束", err)
	}
	uploaded := make(chan error, 1)
	if _, err := exec.LookPath("node"); err == nil {
		core, _ := filepath.Abs("web/files-core.js")
		started := filepath.Join(t.TempDir(), "started")
		script := `const F=require(process.argv[1]),fs=require('fs'),d=fs.readFileSync(process.argv[2]),url=process.argv[3];
const call=async(action,params)=>{const r=await fetch(url+'/api/files',{method:'POST',headers:{'Content-Type':'application/json','X-YourDesk-Token':'local-e2e-token',Origin:url},body:JSON.stringify({session:'viewer:one',instance:'first',action,params})});const o=await r.json();if(!r.ok)throw Error(JSON.stringify(o));return o;};
let said=false;F.upload({path:process.argv[4],size:d.length,file:new Blob([d])},call,sent=>{if(!said&&sent>0){said=true;fs.writeFileSync(process.argv[5],'');}},{}).catch(e=>{console.error(e);process.exit(1);});`
		cmd := exec.CommandContext(e.ctx, "node", "-e", script, core, filepath.Join(e.home, "source.bin"), address, location.Path+"/uploaded.bin", started)
		go func() {
			if output, err := cmd.CombinedOutput(); err != nil {
				uploaded <- fmt.Errorf("%w：%s", err, output)
				return
			}
			got, err := os.ReadFile(filepath.Join(e.home, "uploaded.bin"))
			if err == nil && !bytes.Equal(got, data) {
				err = fmt.Errorf("內容不符")
			}
			uploaded <- err
		}()
		e.wait("上傳開始", func() bool { _, err := os.Stat(started); return err == nil || len(uploaded) > 0 })
	} else {
		uploaded <- nil
	}
	stalled := func() bool {
		var status struct{ Connected, Stalled bool }
		if err := client.call(e.ctx, "status", map[string]any{}, &status); err != nil || !status.Connected {
			t.Errorf("中斷期間的狀態：%+v %v", status, err)
		}
		return status.Stalled
	}
	if stalled() {
		t.Fatal("傳輸正常時顯示網路中斷")
	}
	noticed := make(chan bool, 1)
	time.AfterFunc(testOutage-2*time.Second, func() { noticed <- stalled() })
	if err := control.resume(); err != nil {
		t.Fatal(err)
	}
	outage(testOutage)
	back := time.Now()
	if !<-noticed {
		t.Error("中斷期間沒有提示")
	}
	e.wait("下載完成", func() bool {
		if s := control.snapshot(); s.State == "interrupted" {
			t.Fatalf("下載停在 %d MiB，需要手動繼續", s.Received>>20)
		}
		return len(downloaded) > 0
	})
	out := <-downloaded
	if out.err != nil {
		t.Fatal(out.err)
	}
	if got, err := os.ReadFile(out.file.Path); err != nil || !bytes.Equal(got, data) {
		t.Fatal("下載內容不符", err)
	}
	if err := <-uploaded; err != nil {
		t.Fatal("上傳失敗：", err)
	}
	if stalled() {
		t.Error("恢復後仍提示網路中斷")
	}
	t.Logf("恢復後 %v 完成下載與上傳", time.Since(back).Round(time.Millisecond))
}

func TestTerminalContinuesAfterOutage(t *testing.T) {
	binary := os.Getenv("YOURDESK_TERMINAL_SMOKE_BINARY")
	if binary == "" || testing.Short() {
		t.Skip("需指定 Client binary")
	}
	outage := pausableHost(t)
	e := newFilesEndToEnd(t, binary, 100*time.Second)
	e.mode = "terminal"
	e.connect("first")
	address := outageServer(t, e.app)
	call := func(action string, params any, out any) error {
		body, _ := json.Marshal(map[string]any{"session": "viewer:one", "instance": "first", "action": action, "params": params})
		req, _ := http.NewRequestWithContext(e.ctx, http.MethodPost, address+"/api/terminal", bytes.NewReader(body))
		req.Header.Set("X-YourDesk-Token", e.app.token)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			var failure struct{ Error string }
			_ = json.NewDecoder(res.Body).Decode(&failure)
			return fmt.Errorf("%s：%s", action, failure.Error)
		}
		if out == nil {
			return nil
		}
		return json.NewDecoder(res.Body).Decode(out)
	}
	if err := call("open", map[string]int{"columns": 80, "rows": 24}, nil); err != nil {
		t.Fatal(err)
	}
	screen, failed := make(chan string, 256), make(chan error, 1)
	go func() { // 與命令列視窗相同，持續等待輸出。
		for ack := uint64(0); e.ctx.Err() == nil; {
			var out struct {
				Data     string
				Sequence uint64
				Ended    bool
			}
			if err := call("read", map[string]any{"ack": ack, "wait": 2000, "limit": 11264}, &out); err != nil {
				failed <- err
				return
			}
			if out.Sequence > ack {
				data, _ := base64.StdEncoding.DecodeString(out.Data)
				ack = out.Sequence
				screen <- string(data)
			}
		}
	}()
	expect := func(text string) {
		t.Helper()
		for seen := ""; !strings.Contains(seen, text); {
			select {
			case part := <-screen:
				seen += part
			case err := <-failed:
				t.Fatal("讀取中止：", err)
			case <-e.ctx.Done():
				t.Fatalf("逾時，等待 %q，目前為 %q", text, seen)
			}
		}
	}
	typed := func(sequence int, line string) error {
		return call("write", map[string]any{"data": base64.StdEncoding.EncodeToString([]byte(line)), "sequence": sequence}, nil)
	}
	if err := typed(1, "echo before-$((40+2))\n"); err != nil {
		t.Fatal(err)
	}
	expect("before-42")
	written := make(chan error, 1)
	go func() { time.Sleep(time.Second); written <- typed(2, "echo after-$((40+3))\n") }() // 中斷期間輸入。
	outage(testOutage)
	back := time.Now()
	if err := <-written; err != nil {
		t.Fatal("中斷期間的輸入失敗：", err)
	}
	expect("after-43")
	t.Logf("恢復後 %v 看到結果", time.Since(back).Round(time.Millisecond))
}
