package security

import (
	"os"
	"path/filepath"
	"testing"
)

// 密碼檔損壞時原密碼已無法取回；換發新密碼並提醒，而不是從此無法啟動。
func TestDamagedLocalSecretIsReplaced(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, home)
	}
	path, err := localSecretPath()
	if err != nil || !filepath.IsAbs(path) || len(path) <= len(home) || path[:len(home)] != home {
		t.Fatalf("測試未使用暫存目錄：%q %v", path, err)
	}
	first, change, err := LocalSecret("")
	if err != nil || !change {
		t.Fatal(change, err)
	}
	if again, _, err := LocalSecret(""); err != nil || again != first {
		t.Fatal("每次讀取的密碼不同", err)
	}
	if err = SaveLocalSecret(first, false); err != nil {
		t.Fatal(err)
	}
	if kept, change, err := LocalSecret(""); err != nil || change || kept != first {
		t.Fatal("已設定的密碼被更換", change, err)
	}
	for _, content := range []string{"", `{"secret":`, `{"secret":"","version":2}`} {
		if err = os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		secret, change, err := LocalSecret("")
		if err != nil || !change || secret == first {
			t.Fatalf("%q：%v %v", content, change, err)
		}
		if again, _, err := LocalSecret(""); err != nil || again != secret {
			t.Fatalf("%q：新密碼沒有保存：%v", content, err)
		}
	}
}
