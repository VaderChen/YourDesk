package clientui

import (
	"log/slog"
	"path/filepath"

	"yourdesk/internal/settingsfile"
)

// loadSettings 讀取站台與偏好設定。內容損壞時以預設值啟動並告知原檔位置；
// 從桌面開啟時看不到錯誤輸出，直接結束會使程式像是沒有反應。
func (s *server) loadSettings() error {
	var kept string
	var err error
	s.library, kept, err = settingsfile.Load(s.configPath, func() Library { return Library{Groups: []Group{}, Sites: []Site{}} },
		func(library *Library) error { return validate(*library) })
	if err != nil {
		return err
	}
	if kept != "" {
		slog.Error("站台設定無法讀取，以空白站台啟動", "kept", kept)
		s.startupNotices = append(s.startupNotices, "站台設定無法讀取，已從空白開始；原檔保留為 "+kept)
	}
	s.preferences, kept, err = settingsfile.Load(filepath.Join(filepath.Dir(s.configPath), "preferences.json"), s.defaultPreferences,
		func(preferences *Preferences) error {
			if preferences.BitrateLimitMbps < 1 || preferences.BitrateLimitMbps > 64 {
				preferences.BitrateLimitMbps = 12
			}
			if preferences.SourceFPSLimit < 5 || preferences.SourceFPSLimit > 60 {
				preferences.SourceFPSLimit = 20
			}
			return preferences.validate()
		})
	if err != nil {
		return err
	}
	if kept != "" {
		slog.Error("偏好設定無法讀取，改用預設值", "kept", kept)
		s.startupNotices = append(s.startupNotices, "偏好設定無法讀取，已改用預設值；原檔保留為 "+kept)
	}
	return nil
}

func (s *server) defaultPreferences() Preferences {
	return Preferences{SelectedGroup: "*", MCPWhitelistEnabled: true, MCPWhitelist: []string{"127.0.0.1"}, BitrateLimitMbps: 12, SourceFPSLimit: 20, KeyframeInterval: 10, Language: "auto", Theme: "default", DirectListen: s.options.DirectListen != ""}
}
