package remotedata

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// 以對照表代替系統代碼頁：繁體中文 Windows（CP950）的「檔案」。
func big5(line []byte) string {
	return strings.NewReplacer("\xc0\xc9", "檔", "\xae\xd7", "案", "\xa4", "?").Replace(string(line))
}

func TestOutputText(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		truncated  bool
		want       string
	}{
		{"empty", "", false, ""},
		{"UTF-8", "檔案\r\nnext", false, "檔案\r\nnext"},
		{"code page", "a \xc0\xc9\xae\xd7\r\nplain\r\n", false, "a 檔案\r\nplain\r\n"},
		{"both", "檔\n\xc0\xc9\n案", false, "檔\n檔\n案"},
		{"UTF-8 cut short", "檔案"[:5], true, "檔"},
		{"UTF-8 cut after another line", "\xc0\xc9\nabc\xe6", true, "檔\nabc"},
		{"code page cut short", "\xc0\xc9\xa4", true, "檔?"},
		{"complete output is not shortened", "abc\xe6", false, "abc�"},
		{"unknown bytes", "\xff\xfe!", false, "�!"},
	} {
		if got := outputText([]byte(tc.data), tc.truncated, big5); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// 回覆不可超過 P2P 指令的 16 KiB 上限，否則整份輸出都會遺失。
func TestShellOutputFitsReply(t *testing.T) {
	for name, tc := range map[string]struct {
		data      string
		truncated bool
		least     int
	}{
		"short":    {"ok\n", false, 3},
		"text":     {strings.Repeat("檔案 README.md 1234\r\n", 400), false, 400 * 23},
		"too long": {strings.Repeat("檔案 README.md 1234\r\n", 4000), true, 11 << 10},
		"escapes":  {strings.Repeat("\x1b[1m<&>\"\x00", 1200), true, 2500},
		"binary":   {strings.Repeat("\xff\xfe\x00\x01", 5000), true, 1500},
	} {
		var out outputBuffer
		if n, err := out.Write([]byte(tc.data)); n != len(tc.data) || err != nil {
			t.Fatal(n, err)
		}
		reply, err := json.Marshal(out.result(0, false, "/bin/sh"))
		var got struct {
			Output    string
			Truncated bool
		}
		if err != nil || len(reply) > 16384 || json.Unmarshal(reply, &got) != nil {
			t.Fatalf("%s: %d bytes, %v", name, len(reply), err)
		}
		if got.Truncated != tc.truncated || len(got.Output) < tc.least || !utf8.ValidString(got.Output) {
			t.Errorf("%s: %d bytes kept, truncated %v", name, len(got.Output), got.Truncated)
		}
	}
}

// 最長的路徑加上一次讀取的上限，仍須在回覆上限內。
func TestReadFitsReply(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	content := bytes.Repeat([]byte{0xff}, 3*readLimit)
	name := "檔案.bin"
	if err := os.WriteFile(filepath.Join(home, name), content, 0600); err != nil {
		t.Fatal(err)
	}
	var data []byte
	for offset, calls := int64(0), 0; ; calls++ {
		result, err := read(t.Context(), home, Read{Path: name, Offset: offset})
		if err != nil || calls > 3 {
			t.Fatal(calls, err)
		}
		reply, _ := json.Marshal(result)
		if len(reply)+2048 > 16384 {
			t.Fatalf("reply of %d bytes leaves no room for a long path", len(reply))
		}
		var out struct {
			Data       []byte
			NextOffset int64
			EOF        bool
		}
		if err := json.Unmarshal(reply, &out); err != nil {
			t.Fatal(err)
		}
		data, offset = append(data, out.Data...), out.NextOffset
		if out.EOF {
			break
		}
	}
	if !bytes.Equal(data, content) {
		t.Fatalf("%d of %d bytes", len(data), len(content))
	}
	if _, err := read(t.Context(), home, Read{Path: name, Length: readLimit + 1}); err == nil {
		t.Error("an oversized read was accepted")
	}
}
