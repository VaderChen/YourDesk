package remotedata

import "testing"

func TestDecodeCodePage(t *testing.T) {
	if got := decodeCodePage(950, []byte("\xc0\xc9\xae\xd7.txt\r\n")); got != "檔案.txt\r\n" {
		t.Errorf("%q", got)
	}
	if got := decodeCodePage(932, []byte("\x93\xfa\x96\x7b")); got != "日本" {
		t.Errorf("%q", got)
	}
}
