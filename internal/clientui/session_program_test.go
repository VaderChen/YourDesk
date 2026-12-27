//go:build darwin || linux

package clientui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yourdesk/internal/commandsession"
	"yourdesk/internal/security"
)

// 命令列與檔案連線不可啟動遠端畫面的執行檔；它一啟動就會載入繪圖引擎並接上視窗系統。
func TestSessionsUseTheProgramTheyNeed(t *testing.T) {
	secret, err := security.NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, path, body, want string }{
		{"畫面", "viewer", `"id":"one"`, "yourdesk-remote -signal"},
		{"命令列", "viewer", `"id":"one","terminal":true`, "client " + commandsession.Argument},
		{"檔案", "viewer", `"id":"one","files":true`, "client " + commandsession.Argument},
		{"偵測", "viewer", `"id":"one","diagnostics":true`, "yourdesk-remote -signal"},
		{"快速連線畫面", "quick", `"room":"room"`, "yourdesk-remote -signal"},
		{"快速連線命令列", "quick", `"room":"room","terminal":true`, "client " + commandsession.Argument},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			script := "#!/bin/sh\necho \"$(basename \"$0\") $*\" > \"$0.args\"\nmv \"$0.args\" '" + dir + "/started'\nwhile IFS= read -r line; do :; done\n"
			for _, name := range []string{"client", "yourdesk-remote"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
			}
			s := &server{token: "start", children: map[string]*process{}, library: Library{Sites: []Site{{ID: "one", Name: "One", Room: "room", Signal: "wss://signal.test/ws"}}},
				options: Options{Signal: "wss://signal.test/ws"}, executable: filepath.Join(dir, "client"), configPath: filepath.Join(dir, "sites.json"), viewerClosed: make(chan struct{}, 4), connected: make(chan struct{}, 4)}
			request := httptest.NewRequest(http.MethodPost, "/api/"+test.path+"/start", strings.NewReader(`{`+test.body+`,"secret":"`+secret+`"}`))
			request.Header.Set("X-YourDesk-Token", "start")
			response := httptest.NewRecorder()
			s.api(response, request)
			if response.Code != http.StatusOK {
				t.Fatalf("%d %s", response.Code, response.Body)
			}
			defer func() {
				s.mu.Lock()
				defer s.mu.Unlock()
				for _, p := range s.children {
					_ = p.cmd.Process.Kill()
				}
			}()
			var started []byte
			for deadline := time.Now().Add(20 * time.Second); len(started) == 0 && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
				started, _ = os.ReadFile(filepath.Join(dir, "started"))
			}
			if !strings.HasPrefix(string(started), test.want) {
				t.Fatalf("啟動了 %q，應為 %q", started, test.want)
			}
			if strings.Contains(string(started), secret) {
				t.Error("密碼出現在命令列參數")
			}
		})
	}
}
