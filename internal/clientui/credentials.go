package clientui

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"path/filepath"

	"yourdesk/internal/settingsfile"
)

// 密碼獨立保存於本機私有設定檔，不回傳給 HTML 或寫入站台匯出資料。
func credentialID(signal, room string) string {
	sum := sha256.Sum256([]byte(signal + "\x00" + room))
	return hex.EncodeToString(sum[:])
}
func (s *server) credentials() (map[string]string, error) {
	values, kept, err := settingsfile.Load(filepath.Join(filepath.Dir(s.configPath), "credentials.json"), func() map[string]string { return map[string]string{} }, nil)
	if kept != "" {
		slog.Error("已記住的連線密碼無法讀取，須重新輸入", "kept", kept)
	}
	if values == nil { // 內容為 null。
		values = map[string]string{}
	}
	return values, err
}
func (s *server) remembered(signal, room string) string {
	values, err := s.credentials()
	if err != nil {
		return ""
	}
	return values[credentialID(signal, room)]
}
func (s *server) remember(p *process) error {
	if p.kind == "host" || p.credentialKey == "" {
		return nil
	}
	values, err := s.credentials()
	if err != nil {
		return err
	}
	if p.remember && p.pendingSecret != "" {
		values[p.credentialKey] = p.pendingSecret
	} else {
		delete(values, p.credentialKey)
	}
	p.pendingSecret = ""
	return settingsfile.Save(filepath.Join(filepath.Dir(s.configPath), "credentials.json"), values)
}
