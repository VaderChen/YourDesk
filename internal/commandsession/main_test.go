package commandsession

import (
	"io"
	"os"
	"strings"
	"testing"
)

// 參數不完整時須以失敗結束並告知主介面，不可停在等待密碼。
func TestMainRejectsIncompleteArguments(t *testing.T) {
	for _, test := range []struct {
		args string
		code int
	}{
		{"-secret-stdin -terminal", 1},
		{"-room lab", 1},
		{"-room lab -terminal -file-transfer", 1},
		{"-room lab -terminal -unknown", 2},
	} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		previous := os.Stdout
		os.Stdout = w
		code := Main(strings.Fields(test.args))
		os.Stdout = previous
		w.Close()
		output, _ := io.ReadAll(r)
		r.Close()
		if code != test.code {
			t.Errorf("%s：結束代碼 %d，應為 %d", test.args, code, test.code)
		}
		if code == 1 && !strings.Contains(string(output), `"event":"error"`) {
			t.Errorf("%s：沒有告知主介面：%q", test.args, output)
		}
	}
}
