package applaunch

import (
	"os"
	"slices"
	"testing"
)

func TestDesktopLaunchOpensInterface(t *testing.T) {
	t.Setenv(Variable, "1")
	got := Resolve([]string{"yourdesk-client", "-signal", "wss://example.test/ws"})
	want := []string{"yourdesk-client", "-ui", "-signal", "wss://desktop.mars-cloud.com:8080/ws", "-signal", "wss://example.test/ws"}
	if !slices.Equal(got, want) {
		t.Fatalf("args=%q", got)
	}
	// 主介面以同一個執行檔啟動 Host 與子視窗；標記留著會讓它們再開一個主介面。
	if value, found := os.LookupEnv(Variable); found {
		t.Fatalf("子程序仍會繼承啟動標記：%q", value)
	}
	child := []string{"yourdesk-client", "--files-window"}
	if got := Resolve(child); !slices.Equal(got, child) {
		t.Fatalf("子程序參數被改寫：%q", got)
	}
}

func TestCommandLineLaunchKeepsArguments(t *testing.T) {
	t.Setenv(Variable, "")
	for _, args := range [][]string{{"yourdesk-client"}, {"yourdesk-client", "-room", "lab"}, {}} {
		if got := Resolve(args); !slices.Equal(got, args) {
			t.Fatalf("args=%q", got)
		}
	}
}
