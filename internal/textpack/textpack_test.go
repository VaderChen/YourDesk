package textpack

import (
	"bytes"
	"compress/flate"
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func logText(size int) []byte {
	var b strings.Builder
	random := rand.New(rand.NewSource(1))
	for i := 0; b.Len() < size; i++ {
		fmt.Fprintf(&b, "\x1b[32mok\x1b[0m  package/%d/%x  %d.%03ds\r\n", i, random.Uint32(), i%9, random.Intn(1000))
	}
	return []byte(b.String()[:size])
}

func TestPack(t *testing.T) {
	random := make([]byte, Limit)
	rand.New(rand.NewSource(2)).Read(random)
	const size = 11 << 10
	text := logText(256 << 10)
	for _, tc := range []struct {
		name  string
		data  []byte
		least int // 至少要涵蓋這麼多；0 表示應直接傳送原文。
	}{
		{"empty", nil, 0},
		{"keystroke", []byte("a"), 0},
		{"one packet", text[:worthwhile], 0},
		{"screen", text[:4000], 4000},
		{"log", text, 25 << 10},
		{"repeated", bytes.Repeat([]byte("y\r\n"), 100000), Limit},
		{"random", random, 0},
		{"short random", random[:5000], 0},
		{"random then text", append(bytes.Clone(random[:4<<10]), text...), 14 << 10},
	} {
		n, packed := Pack(tc.data, size)
		if n < tc.least || tc.least == 0 && (n != 0 || packed != nil) {
			t.Errorf("%s: covered %d bytes, want at least %d", tc.name, n, tc.least)
		}
		if n == 0 {
			continue
		}
		if len(packed) > size || len(packed) >= n || n > Limit {
			t.Errorf("%s: %d bytes packed into %d", tc.name, n, len(packed))
		}
		if data, err := Unpack(packed); err != nil || !bytes.Equal(data, tc.data[:n]) {
			t.Errorf("%s: not restored: %v", tc.name, err)
		}
	}
}

func TestUnpackRejectsInvalidData(t *testing.T) {
	_, packed := Pack(logText(8000), 11<<10)
	for name, data := range map[string][]byte{"truncated": packed[:len(packed)/2], "garbage": []byte("not deflate"), "empty": {}} {
		if _, err := Unpack(data); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// 很小的資料可能還原成極大的內容。
	var bomb bytes.Buffer
	w, _ := flate.NewWriter(&bomb, flate.BestCompression)
	_, _ = w.Write(make([]byte, 16<<20))
	_ = w.Close()
	if data, err := Unpack(bomb.Bytes()); err == nil {
		t.Errorf("%d bytes expanded to %d", bomb.Len(), len(data))
	}
}

func TestUnpackResult(t *testing.T) {
	text := logText(8000)
	_, packed := Pack(text, 11<<10)
	wire, _ := json.Marshal(map[string]any{"data": nil, "packed": packed, "sequence": 7, "ended": true, "waited": true})
	restored, err := UnpackResult(wire)
	var out struct {
		Data          []byte
		Packed        []byte
		Sequence      int
		Ended, Waited bool
	}
	if err != nil || json.Unmarshal(restored, &out) != nil || !bytes.Equal(out.Data, text) || out.Packed != nil || out.Sequence != 7 || !out.Ended || !out.Waited {
		t.Fatalf("%v %+v", err, out)
	}
	for _, unchanged := range []string{`{"data":"YQ==","sequence":1}`, `{"data":null}`, `{"ok":true}`, `null`, ``} {
		if got, err := UnpackResult(json.RawMessage(unchanged)); err != nil || string(got) != unchanged {
			t.Errorf("%q became %q: %v", unchanged, got, err)
		}
	}
	for _, invalid := range []string{`{"packed":5}`, `{"packed":"%%"}`, `{"packed":"AAAA"}`} {
		if got, err := UnpackResult(json.RawMessage(invalid)); err == nil {
			t.Errorf("%s became %s", invalid, got)
		}
	}
}
