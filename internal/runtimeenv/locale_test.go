package runtimeenv

import (
	"slices"
	"testing"
)

func TestUTF8OnlyFillsMissingLocale(t *testing.T) {
	const mac, oldMac, linux = "/usr/share/locale/C.UTF-8", "/usr/share/locale/en_US.UTF-8", "/usr/lib/locale/C.utf8"
	for _, test := range []struct {
		name, system string
		env          []string
		installed    []string
		added        string
	}{
		{"從 Finder 啟動", "darwin", []string{"HOME=/h"}, []string{mac, oldMac}, "LC_CTYPE=C.UTF-8"},
		{"較舊的 macOS", "darwin", []string{"HOME=/h"}, []string{oldMac}, "LC_CTYPE=en_US.UTF-8"},
		{"設定為空", "darwin", []string{"LANG=", "LC_ALL="}, []string{mac}, "LC_CTYPE=C.UTF-8"},
		{"系統服務", "linux", nil, []string{linux}, "LC_CTYPE=C.UTF-8"},
		{"沒有安裝語系", "linux", []string{"HOME=/h"}, nil, ""},
		{"已有 LANG", "darwin", []string{"LANG=zh_TW.UTF-8"}, []string{mac}, ""},
		{"已有 LC_CTYPE", "linux", []string{"LC_CTYPE=ja_JP.UTF-8"}, []string{linux}, ""},
		{"刻意使用 C", "linux", []string{"LC_ALL=C"}, []string{linux}, ""},
		{"Windows", "windows", []string{"PATH=x"}, []string{mac, linux}, ""},
	} {
		want := slices.Clone(test.env)
		if test.added != "" {
			want = append(want, test.added)
		}
		got := withUTF8(test.system, test.env, func(path string) bool { return slices.Contains(test.installed, path) })
		if !slices.Equal(got, want) {
			t.Errorf("%s：%q，應為 %q", test.name, got, want)
		}
	}
}
