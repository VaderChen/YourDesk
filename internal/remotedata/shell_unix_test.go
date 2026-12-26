//go:build !windows

package remotedata

import (
	"encoding/json"
	"strings"
	"testing"
)

// 沒有語系設定時，處理文字的指令須以字元而非位元組計算，工作目錄也須一致。
func TestShellUsesUTF8AndDirectory(t *testing.T) {
	for _, name := range []string{"LANG", "LC_ALL", "LC_CTYPE"} {
		t.Setenv(name, "")
	}
	directory := t.TempDir()
	result, err := runShell(t.Context(), Shell{Command: `printf 中文 | wc -m | tr -d ' '; echo "$PWD"`, Directory: directory})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(result)
	if !strings.Contains(string(data), `2\n`+directory+`\n`) {
		t.Fatalf("%s", data)
	}
}
