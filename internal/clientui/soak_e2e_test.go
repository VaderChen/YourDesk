//go:build darwin || linux

package clientui

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 隨機讓被控端停住，期間持續操作；任何需要手動處理的失敗都算錯誤。
// 指定 YOURDESK_SOAK_SECONDS 才執行，YOURDESK_SOAK_SEED 可重現同一組操作。

type soak struct {
	*filesEndToEnd
	random *rand.Rand
	seed   uint64
	until  time.Time
	server string
	stalls <-chan struct{}
}

func newSoak(t *testing.T, mode string, longest int) *soak {
	t.Helper()
	binary := os.Getenv("YOURDESK_TERMINAL_SMOKE_BINARY")
	seconds, _ := strconv.Atoi(os.Getenv("YOURDESK_SOAK_SECONDS"))
	if binary == "" || seconds < 1 {
		t.Skip("需指定 Client binary 與 YOURDESK_SOAK_SECONDS")
	}
	seed, err := strconv.ParseUint(os.Getenv("YOURDESK_SOAK_SEED"), 10, 31)
	if err != nil {
		seed = uint64(rand.Uint32N(1 << 31))
	}
	outage := pausableHost(t)
	length := time.Duration(seconds) * time.Second
	s := &soak{filesEndToEnd: newFilesEndToEnd(t, binary, length+2*time.Minute), random: rand.New(rand.NewPCG(seed, 1)), seed: seed}
	s.mode = mode
	s.connect("first")
	s.server, s.until = outageServer(t, s.app), time.Now().Add(length)
	stalls := make(chan struct{})
	s.stalls = stalls
	go func() {
		defer close(stalls)
		random := rand.New(rand.NewPCG(seed, 2))
		for time.Now().Before(s.until) {
			time.Sleep(time.Duration(random.IntN(3000)) * time.Millisecond)
			limit := 300
			if random.IntN(3) == 0 {
				limit = longest
			}
			outage(time.Duration(random.IntN(limit)) * time.Millisecond)
		}
	}()
	t.Cleanup(func() { <-stalls })
	return s
}

// 上傳沿用介面的程式與規則：大檔案單獨傳送，小檔案最多同時 4 個，合計不超過被控端同時處理的 16 塊。
// 超過時，等候前一塊的寫入會佔滿名額，前一塊反而無法執行。
const soakUploads = `
const [core, url, home, remote, until, seed] = process.argv.slice(1), F = require(core), fs = require('fs');
let state = +seed, count = 0, done = 0, paused = 0, cancelled = 0;
const random = () => { state = (state * 1103515245 + 12345) % 2147483648; return state / 2147483648; };
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
const call = async (action, params) => {
  const {type,body} = F.requestBody({session:'viewer:one',instance:'first',action,params});
  const reply = await fetch(url + '/api/files', {method:'POST', headers:{'Content-Type':type,'X-YourDesk-Token':'local-e2e-token',Origin:url}, body});
  const out = await reply.json(); if (!reply.ok) throw Error(action + ' ' + JSON.stringify(out)); return out;
};
async function send(kinds) {
  const data = fs.readFileSync(home + '/f' + Math.floor(random() * kinds) + '.bin'), name = 'u' + count++ + '.bin';
  const item = {path:remote + '/up/' + name, size:data.length, file:new Blob([data])}, target = home + '/up/' + name;
  for (;;) {
    const control = {}, kind = random() < .5 ? 'paused' : random() < .3 ? 'cancelled' : '';
    const timer = kind && setTimeout(() => { control[kind] = true; }, random() * 250);
    try {
      await F.upload(item, call, () => {}, control); done++;
      if (!fs.readFileSync(target).equals(data)) console.log('BAD 內容不符 ' + name);
      break;
    } catch (error) {
      if (error.code === 'paused') { paused++; await sleep(random() * 60); continue; }
      if (error.code !== 'cancelled') { console.log('BAD ' + name + ' ' + error.message); process.exit(1); }
      try {
        const out = await F.cancelUpload(item, call); cancelled++;
        if (fs.existsSync(target) !== out.complete) console.log('BAD 取消後的檔案狀態不符 ' + name);
      } catch (failure) { console.log('BAD 取消失敗 ' + failure.message); }
      break;
    } finally { clearTimeout(timer); }
  }
}
(async () => {
  while (Date.now() < +until) {
    if (random() < .5) await send(11);
    else await Promise.all(Array.from({length:4}, async () => { for (let i = 0; i < 5; i++) await send(6); }));
  }
})().then(() => console.log('上傳完成 ' + done + '、暫停 ' + paused + '、取消 ' + cancelled));`

func TestTransfersSurviveRandomStalls(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("需要 Node.js")
	}
	s := newSoak(t, "", 6000)
	r := s.random
	sizes := []int{0, 1, 4095, 4096, 4097, 11264, 40000, 300001, 1 << 20, 3<<20 + 17, 9 << 20} // 前 6 種為小檔案。
	contents := map[string][]byte{}
	for i, n := range sizes {
		data := make([]byte, n)
		for j := range data {
			data[j] = byte(j*(7+i) + j>>9)
		}
		name := fmt.Sprintf("f%d.bin", i)
		contents[name] = data
		if err := os.WriteFile(filepath.Join(s.home, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	uploads, downloads := filepath.Join(s.home, "up"), t.TempDir()
	if err := os.Mkdir(uploads, 0700); err != nil {
		t.Fatal(err)
	}
	client := &fileDownloadClient{endpoint: s.server + "/api/files", token: s.app.token, session: "viewer:one", instance: "first", downloads: downloads,
		client: &http.Client{Transport: &http.Transport{MaxConnsPerHost: downloadWindow + 1, MaxIdleConnsPerHost: downloadWindow + 1}, Timeout: stallResponse}}
	var location struct{ Path string }
	if err := client.call(s.ctx, "location", map[string]any{}, &location); err != nil {
		t.Fatal(err)
	}
	core, _ := filepath.Abs("web/files-core.js")
	cmd := exec.CommandContext(s.ctx, "node", "-e", soakUploads, core, s.server, s.home, location.Path, strconv.FormatInt(s.until.UnixMilli(), 10), strconv.FormatUint(s.seed, 10))
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	uploaded := make(chan struct{})
	go func() {
		defer close(uploaded)
		for lines := bufio.NewScanner(output); lines.Scan(); {
			if strings.HasPrefix(lines.Text(), "BAD") {
				t.Error("上傳：", lines.Text())
			} else {
				t.Log(lines.Text())
			}
		}
	}()

	completed, paused, cancelled := 0, 0, 0
	for time.Now().Before(s.until) && !t.Failed() {
		name := fmt.Sprintf("f%d.bin", r.IntN(len(sizes)))
		control, done, stopped := newFileDownloadControl(s.ctx, nil), make(chan error, 1), false
		go func() {
			_, err := client.prepareControlled(control, location.Path+"/"+name)
			done <- err
		}()
		var failure error
		for running := true; running; {
			select {
			case failure = <-done:
				running = false
				continue
			case <-time.After(time.Duration(r.IntN(120)) * time.Millisecond):
			}
			if p := control.snapshot(); p.State == "interrupted" {
				t.Errorf("下載 %s 停在 %d／%d，需要手動繼續", name, p.Received, p.Total)
				control.stop()
				stopped = true
				continue
			}
			switch r.IntN(32) {
			case 0:
				if !stopped {
					cancelled++
				}
				stopped = true
				control.stop()
			case 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12:
				if _, err := control.pause(); err == nil {
					paused++
				}
				time.Sleep(time.Duration(r.IntN(30)) * time.Millisecond)
				_ = control.resume()
			}
		}
		target := filepath.Join(downloads, name)
		data, err := os.ReadFile(target)
		if failure == nil {
			completed++
			if err != nil || !bytes.Equal(data, contents[name]) {
				t.Errorf("下載 %s 內容不符 %v", name, err)
			}
		} else if !stopped || err == nil {
			t.Errorf("下載 %s：%v；檔案存在 %v", name, failure, err == nil)
		}
		_ = os.Remove(target)
	}
	<-s.stalls
	<-uploaded
	_ = cmd.Wait()
	for _, dir := range []string{downloads, uploads} {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".yourdesk") {
				t.Errorf("殘留暫存檔 %s", entry.Name())
			}
		}
	}
	t.Logf("種子 %d：下載完成 %d、暫停 %d、取消 %d", s.seed, completed, paused, cancelled)
}

func TestTerminalSurvivesRandomStalls(t *testing.T) {
	s := newSoak(t, "terminal", 8000)
	r := s.random
	call := func(action string, params, out any) error {
		body, _ := json.Marshal(map[string]any{"session": "viewer:one", "instance": "first", "action": action, "params": params})
		req, _ := http.NewRequestWithContext(s.ctx, http.MethodPost, s.server+"/api/terminal", bytes.NewReader(body))
		req.Header.Set("X-YourDesk-Token", s.app.token)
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
	if err := call("open", map[string]int{"columns": 200, "rows": 24}, nil); err != nil {
		t.Fatal(err)
	}
	var received atomic.Int64
	var finished atomic.Bool
	reader := make(chan struct{})
	t.Cleanup(func() { finished.Store(true); <-reader }) // 先停止讀取，再關閉伺服器。
	// 每行輸出為 @R序號@，必須依序各出現一次；含有 $ 的是輸入的回顯。
	go func() {
		defer close(reader)
		pending := ""
		for ack := uint64(0); !finished.Load(); {
			var out struct {
				Data     []byte
				Sequence uint64
			}
			if err := call("read", map[string]any{"ack": ack, "wait": 2000, "limit": 11264}, &out); err != nil {
				t.Error("視窗會停用：", err)
				return
			}
			if out.Sequence <= ack {
				continue
			}
			ack = out.Sequence
			pending += string(out.Data)
			lines := strings.Split(pending, "\n")
			pending = lines[len(lines)-1]
			for _, line := range lines[:len(lines)-1] {
				if at := strings.Index(line, "@R"); at >= 0 && !strings.Contains(line, "$") {
					if got := strings.TrimRight(line[at:], "\r"); got != fmt.Sprintf("@R%d@", received.Load()) {
						t.Errorf("順序不符：%q，應為 %d", got, received.Load())
					}
					received.Add(1)
				}
			}
		}
	}()
	typed := 0
	for time.Now().Before(s.until) && !t.Failed() {
		if r.IntN(10) == 0 {
			if err := call("resize", map[string]int{"columns": 150 + r.IntN(100), "rows": 20 + r.IntN(30)}, nil); err != nil {
				t.Fatal("視窗會停用：", err)
			}
		}
		line := base64.StdEncoding.EncodeToString(fmt.Appendf(nil, "echo @R$((%d+0))@\n", typed))
		typed++
		if err := call("write", map[string]any{"data": line, "sequence": typed}, nil); err != nil {
			t.Fatal("視窗會停用：", err)
		}
		time.Sleep(time.Duration(r.IntN(150)) * time.Millisecond)
	}
	<-s.stalls
	for deadline := time.Now().Add(30 * time.Second); received.Load() < int64(typed) && time.Now().Before(deadline) && !t.Failed(); {
		time.Sleep(50 * time.Millisecond)
	}
	if received.Load() != int64(typed) {
		t.Errorf("輸入 %d 行，收到 %d 行", typed, received.Load())
	}
	t.Logf("種子 %d：輸入 %d 行，全部依序收到", s.seed, received.Load())
}
