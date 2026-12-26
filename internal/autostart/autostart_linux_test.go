package autostart

import (
	"os"
	"path/filepath"
	"testing"
)

func TestServiceStatusFollowsLinkedConfigDirectory(t *testing.T) {
	for _, linked := range []bool{false, true} {
		actual := t.TempDir()
		config := actual
		if linked {
			config = filepath.Join(t.TempDir(), "config")
			if err := os.Symlink(actual, config); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("XDG_CONFIG_HOME", config)
		if on, err := enabled(false); err != nil || on {
			t.Fatalf("尚未設定卻回報 %v、%v", on, err)
		}
		_, unit, err := paths()
		if err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(filepath.Dir(unit), "default.target.wants", unitName)
		if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(unit, []byte("[Unit]\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(unit, link); err != nil {
			t.Fatal(err)
		}
		if on, err := enabled(false); err != nil || !on {
			t.Fatalf("設定目錄為連結=%v 時回報 %v、%v", linked, on, err)
		}
	}
}
