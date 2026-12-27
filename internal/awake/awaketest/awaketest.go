// Package awaketest 供測試查詢本程序目前向 macOS 提出的防休眠要求。
package awaketest

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Requests 傳回名稱含 reason 的要求種類，以空白分隔；沒有時為空字串。
func Requests(t testing.TB, reason string) string {
	t.Helper()
	out, err := exec.Command("/usr/bin/pmset", "-g", "assertions").Output()
	if err != nil {
		t.Skip("無法查詢電源要求：", err)
	}
	var found []string
	for line := range strings.Lines(string(out)) {
		if !strings.Contains(line, fmt.Sprintf("pid %d(", os.Getpid())) || !strings.Contains(line, reason) {
			continue
		}
		for _, kind := range []string{"PreventUserIdleDisplaySleep", "PreventUserIdleSystemSleep", "UserIsActive"} {
			if strings.Contains(line, kind) {
				found = append(found, kind)
			}
		}
	}
	return strings.Join(found, " ")
}
