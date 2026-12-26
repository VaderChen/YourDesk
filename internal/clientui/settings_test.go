package clientui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 從桌面開啟時看不到錯誤輸出，任何一個設定檔損壞都不可使程式無法啟動。
func TestDamagedSettingsStartWithDefaults(t *testing.T) {
	site := `{"groups":[],"sites":[{"id":"a","name":"A","room":"r","signal":"wss://example.test/ws"}]}`
	for _, tc := range []struct {
		name, sites, preferences string
		notices, siteCount       int
	}{
		{"正常", site, `{"language":"ja","theme":"dark","bitrateLimitMbps":999}`, 0, 1},
		{"站台中斷", site[:40], `{"language":"ja"}`, 1, 0},
		{"站台內容無效", `{"sites":[{"id":""}]}`, `{"language":"ja"}`, 1, 0},
		{"偏好為空檔", site, "", 1, 1},
		{"偏好來自較新版本", site, `{"language":"xx","mcpWhitelist":["10.0.0.1"]}`, 1, 1},
		{"兩者皆損壞", "", "{", 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			s := &server{configPath: filepath.Join(dir, "sites.json")}
			for name, content := range map[string]string{"sites.json": tc.sites, "preferences.json": tc.preferences} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.loadSettings(); err != nil {
				t.Fatal(err)
			}
			if len(s.startupNotices) != tc.notices || len(s.library.Sites) != tc.siteCount || s.library.Groups == nil {
				t.Fatalf("提示 %v，站台 %d", s.startupNotices, len(s.library.Sites))
			}
			for _, notice := range s.startupNotices {
				_, kept, _ := strings.Cut(notice, "原檔保留為 ")
				data, err := os.ReadFile(kept)
				if err != nil || (string(data) != tc.sites && string(data) != tc.preferences) {
					t.Fatalf("原檔沒有保留在提示的位置：%q %v", notice, err)
				}
			}
			if err := s.preferences.validate(); err != nil || s.preferences.BitrateLimitMbps != 12 || s.preferences.MCPWhitelist[0] != "127.0.0.1" || !s.preferences.MCPWhitelistEnabled {
				t.Fatalf("偏好設定無效：%+v %v", s.preferences, err)
			}
		})
	}
}

func TestDamagedCredentialsCanBeSavedAgain(t *testing.T) {
	dir := t.TempDir()
	s := &server{configPath: filepath.Join(dir, "sites.json")}
	path := filepath.Join(dir, "credentials.json")
	if err := os.WriteFile(path, []byte(`{"a":`), 0600); err != nil {
		t.Fatal(err)
	}
	p := &process{credentialKey: credentialID("wss://example.test/ws", "r"), pendingSecret: "test-only", remember: true}
	if err := s.remember(p); err != nil {
		t.Fatal(err)
	}
	if got := s.remembered("wss://example.test/ws", "r"); got != "test-only" {
		t.Fatalf("重新輸入的密碼沒有保存：%q", got)
	}
}
