package runtimeenv

import (
	"os"
	"runtime"
	"strings"
)

// WithUTF8 為沒有任何語系設定的環境補上 UTF-8 字元編碼，供遠端命令列與指令使用。
// 從 Finder、登入項目或系統服務啟動時通常沒有語系設定，Shell 會將中文輸入當成控制指令，
// ls 也會以問號顯示檔名。只設定字元編碼，不改變訊息語言與排序；已有設定時完全沿用。
func WithUTF8(env []string) []string {
	return withUTF8(runtime.GOOS, env, func(path string) bool {
		_, err := os.Stat(path)
		return err == nil
	})
}

func withUTF8(system string, env []string, exists func(string) bool) []string {
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		if value != "" && (name == "LC_ALL" || name == "LC_CTYPE" || name == "LANG") {
			return env
		}
	}
	// 指定不存在的語系會使部分程式顯示警告，因此先確認已安裝。
	var installed [][2]string
	switch system {
	case "darwin": // 較舊的 macOS 沒有 C.UTF-8。
		installed = [][2]string{{"/usr/share/locale/C.UTF-8", "C.UTF-8"}, {"/usr/share/locale/en_US.UTF-8", "en_US.UTF-8"}}
	case "linux":
		installed = [][2]string{{"/usr/lib/locale/C.utf8", "C.UTF-8"}, {"/usr/lib/locale/C.UTF-8", "C.UTF-8"}, {"/usr/lib/locale/en_US.utf8", "en_US.UTF-8"}}
	}
	for _, locale := range installed {
		if exists(locale[0]) {
			return append(env[:len(env):len(env)], "LC_CTYPE="+locale[1])
		}
	}
	return env
}
