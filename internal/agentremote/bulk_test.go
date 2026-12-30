package agentremote

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func bulkParams(size int, rest string) json.RawMessage {
	return json.RawMessage(`{"data":"` + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xfb, 7}, size/2)) + `"` + rest + `}`)
}

// 無論是否跳過大段文字，兩端看到的內容都必須與一般 JSON 完全相同。
func TestBulkLinesMatchPlainJSON(t *testing.T) {
	visible := true
	for name, raw := range map[string]json.RawMessage{
		"沒有內容": nil, "空物件": json.RawMessage(`{}`), "小區塊": bulkParams(600, `,"id":"a"`), "大區塊": bulkParams(32768, `,"id":"a","offset":7,"wait":true`),
		"只有內容": bulkParams(4096, ""), "巢狀欄位": bulkParams(4096, `,"list":[{"data":"x"},"}"],"文字":"換\n行"`), "欄位不在最前面": json.RawMessage(`{"id":1,"data":"` + strings.Repeat("A", 4096) + `"}`),
		"含跳脫字元": json.RawMessage(`{"data":"` + strings.Repeat("A", 2000) + `\",\"id\":\"b","id":"a"}`), "內容為陣列": json.RawMessage(`["` + strings.Repeat("A", 4096) + `"]`),
		"空白與換行": json.RawMessage(`{"data":"` + strings.Repeat("A", 4096) + "\",\n\"id\": \"a\"}"),
	} {
		request := Request{Params: raw, ID: "0123", Action: "xfer.write", Text: "文字", Expires: 9}
		line, err := EncodeRequest(request)
		if err != nil || !json.Valid(line) || bytes.IndexByte(line, '\n') >= 0 {
			t.Fatalf("%s：操作不是有效的一行 JSON：%v %.80s", name, err, line)
		}
		var want struct{ Agent *Request }
		if err := json.Unmarshal(line, &want); err != nil || want.Agent == nil {
			t.Fatal(name, err)
		}
		if got, ok := DecodeRequest(line); ok && !reflect.DeepEqual(got, want.Agent) {
			t.Fatalf("%s：操作不同：%.200v", name, got)
		} else if strings.HasPrefix(name, "大") && !ok {
			t.Fatalf("%s：沒有使用快速解析", name)
		}
		if want.Agent.Action != request.Action || want.Agent.Text != request.Text || want.Agent.Expires != request.Expires || !sameJSON(want.Agent.Params, raw) {
			t.Fatalf("%s：操作內容改變：%.200s", name, line)
		}

		response := Response{Result: raw, ID: "0123", Visible: &visible, Width: 3, Display: 1}
		if line, err = EncodeResponse(response); err != nil || !json.Valid(line) || bytes.IndexByte(line, '\n') >= 0 {
			t.Fatalf("%s：結果不是有效的一行 JSON：%v %.80s", name, err, line)
		}
		var plain Response
		if err := json.Unmarshal(line, &plain); err != nil {
			t.Fatal(name, err)
		}
		if got, err := DecodeResponse(line); err != nil || !reflect.DeepEqual(got, plain) || !sameJSON(got.Result, raw) || got.Width != 3 || got.Visible == nil {
			t.Fatalf("%s：結果不同：%v %.200v", name, err, got)
		}
	}
}

func sameJSON(a, b json.RawMessage) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

// 遠端回覆的空白可以含換行；原樣寫入管道會讓後半段被當成另一則訊息。
func TestBulkResultCannotAddLines(t *testing.T) {
	result := json.RawMessage(`{"data":"` + strings.Repeat("A", 4096) + "\",\"x\":\nYOURDESK_UI_EVENT {}}")
	if line, err := EncodeResponse(Response{Result: result}); err == nil && bytes.IndexByte(line, '\n') >= 0 {
		t.Fatalf("結果包含換行：%.80s", line)
	}
}

func FuzzDecodeResponse(f *testing.F) {
	for _, raw := range []json.RawMessage{bulkParams(4096, `,"id":"a"`), bulkParams(2048, "")} {
		line, _ := EncodeResponse(Response{Result: raw, ID: "1"})
		f.Add(line)
	}
	f.Add([]byte(`{"result":{"data":"` + strings.Repeat("A", 2048) + `",}}`))
	f.Fuzz(func(t *testing.T, line []byte) {
		var plain Response
		want := json.Unmarshal(line, &plain)
		got, err := DecodeResponse(line)
		if want == nil && (err != nil || !sameJSON(got.Result, plain.Result) || got.ID != plain.ID || got.Error != plain.Error) {
			t.Fatalf("與一般解析不同：%v %.200s", err, line)
		}
	})
}
