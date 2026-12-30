package filetransfer

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// 對端能直接接收原始位元組時才使用較大的區塊；舊版連線端收到的上限與格式都不可改變。
func TestRawBlocksNeedPeerSupport(t *testing.T) {
	s, home := testSession(t)
	data := make([]byte, 2*maxRawBlock+7)
	for i := range data {
		data[i] = byte(i*13 + i>>9)
	}
	if err := os.WriteFile(filepath.Join(home, "file"), data, 0600); err != nil {
		t.Fatal(err)
	}
	supported := false
	s.rawData = func() bool { return supported }
	for _, supported = range []bool{false, true} {
		block := maxBlock
		if supported {
			block = maxRawBlock
		}
		info, err := call(s, "stat", map[string]any{"path": "file"})
		if err != nil || info.(Entry).Block != block {
			t.Fatalf("支援 %v 時告知 %+v %v", supported, info, err)
		}
		read := map[string]any{"path": "file", "offset": 5, "length": maxRawBlock, "size": len(data), "modified": info.(Entry).Modified}
		out, err := call(s, "read", read)
		if (err == nil) != supported {
			t.Fatalf("支援 %v 時讀取 32 KiB：%v", supported, err)
		}
		if supported {
			rest, raw := out.(readResult).SplitData()
			position, _ := json.Marshal(rest)
			if !bytes.Equal(raw, data[5:5+maxRawBlock]) || string(position) != `{"bytes":32768,"nextOffset":32773,"eof":false}` {
				t.Fatalf("內容或位置不符：%s", position)
			}
		}
		begun, err := call(s, "begin", map[string]any{"path": "up", "size": len(data)})
		if err != nil || begun.(map[string]any)["block"] != block {
			t.Fatalf("支援 %v 時上傳告知 %v %v", supported, begun, err)
		}
		id := begun.(map[string]any)["id"].(string)
		if _, err := call(s, "cancel", map[string]any{"id": id}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRawUpload(t *testing.T) {
	s, home := testSession(t)
	s.rawData = func() bool { return true }
	data := bytes.Repeat([]byte{1, 2, 3, 0, 255}, 9000)
	id := startUpload(t, s, "up", int64(len(data)))
	write := func(offset int, inline string, raw []byte) error {
		params := map[string]any{"id": id, "offset": offset, "wait": true}
		if inline != "" {
			params["data"] = inline
		}
		encoded, _ := json.Marshal(params)
		_, err := s.commandData(context.Background(), "write", encoded, raw)
		return err
	}
	if err := write(0, "", data[:maxRawBlock]); err != nil {
		t.Fatal(err)
	}
	rest := data[maxRawBlock:]
	for name, err := range map[string]error{
		"兩份內容":   write(maxRawBlock, base64.StdEncoding.EncodeToString(rest[:4096]), rest[:4096]),
		"沒有內容":   write(maxRawBlock, "", nil),
		"超過檔案大小": write(maxRawBlock, "", make([]byte, len(rest)+1)),
		"區塊過大":   write(maxRawBlock, "", make([]byte, maxRawBlock+1)),
		"位移重複":   write(0, "", data[:4096]),
	} {
		if err == nil {
			t.Errorf("接受了%s的寫入", name)
		}
	}
	if _, err := s.commandData(context.Background(), "commit", json.RawMessage(`{"id":"`+id+`"}`), []byte{1}); err == nil {
		t.Error("其他操作接受了附加內容")
	}
	// 同一個檔案可以混用兩種格式。
	if err := write(maxRawBlock, base64.StdEncoding.EncodeToString(rest[:4096]), nil); err != nil {
		t.Fatal(err)
	}
	if err := write(maxRawBlock+4096, "", rest[4096:]); err != nil {
		t.Fatal(err)
	}
	mustCall(t, s, "commit", map[string]string{"id": id})
	if got, err := os.ReadFile(filepath.Join(home, "up")); err != nil || !bytes.Equal(got, data) {
		t.Fatal("內容不符", err)
	}
}
