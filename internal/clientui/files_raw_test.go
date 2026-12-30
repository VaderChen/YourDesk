package clientui

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yourdesk/internal/agentremote"
)

// filesPeer 讓連線程序的管道立即回覆指定結果，並記錄收到的操作。
func filesPeer(t *testing.T, reply func(agentremote.Request) json.RawMessage) *server {
	pipe := &filesWindowPipe{messages: make(chan []byte, 64)}
	input := newProcessInput(pipe)
	remote := &process{kind: "viewer", fileConnection: true, stage: "connected", terminalInstance: "current", stdin: input, done: make(chan struct{})}
	s := &server{children: map[string]*process{"viewer:one": remote}, token: "http-test-token"}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop); input.Close(); waitProcessInput(t, input.stopped) })
	go func() {
		for {
			select {
			case <-stop:
				return
			case line := <-pipe.messages:
				var request struct{ Agent agentremote.Request }
				_ = json.Unmarshal(line, &request)
				// 經過正式的管道編碼與解析。
				line, _ = agentremote.EncodeResponse(agentremote.Response{ID: request.Agent.ID, Result: reply(request.Agent)})
				out, _ := agentremote.DecodeResponse(line)
				s.mu.Lock()
				ch := remote.agentPending[out.ID]
				s.mu.Unlock()
				if ch != nil {
					ch <- out
				}
			}
		}
	}()
	return s
}

func postFiles(s *server, contentType, accept string, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/files", bytes.NewReader(body))
	r.Header.Set("X-YourDesk-Token", s.token)
	r.Header.Set("Content-Type", contentType)
	r.Header.Set("Accept", accept)
	w := httptest.NewRecorder()
	s.api(w, r)
	return w
}

// 只有要求原始位元組的檔案視窗會收到新格式；其他呼叫者與很小的內容仍是 JSON。
func TestFilesReadRepliesWithRawBytes(t *testing.T) {
	data := make([]byte, downloadMaxBlock)
	for i := range data {
		data[i] = byte(i*13 + i>>8)
	}
	size := len(data)
	s := filesPeer(t, func(agentremote.Request) json.RawMessage {
		raw, _ := json.Marshal(struct {
			Data  []byte `json:"data"`
			Bytes int    `json:"bytes"`
		}{data[:size], size})
		return raw
	})
	request, _ := json.Marshal(map[string]any{"session": "viewer:one", "instance": "current", "action": "read", "params": map[string]any{}})
	w := postFiles(s, "application/json", rawContentType, request)
	info, got, err := splitRaw(w.Body.Bytes())
	if err != nil || w.Header().Get("Content-Type") != rawContentType || !bytes.Equal(got, data) || string(info) != `{"bytes":32768}` {
		t.Fatalf("原始回覆：%d %v %s", w.Code, err, info)
	}
	for _, in := range []struct {
		accept string
		size   int
	}{{"*/*", len(data)}, {rawContentType, 100}} {
		size = in.size
		w = postFiles(s, "application/json", in.accept, request)
		var out struct{ Data []byte }
		if json.Unmarshal(w.Body.Bytes(), &out) != nil || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") || !bytes.Equal(out.Data, data[:size]) {
			t.Fatalf("%+v：應以 JSON 回覆：%.80s", in, w.Body)
		}
	}
}

func TestFilesRejectsBadRawBody(t *testing.T) {
	s := filesPeer(t, func(agentremote.Request) json.RawMessage {
		t.Error("無效要求仍送往連線程序")
		return nil
	})
	request := func(action string, params any) map[string]any {
		return map[string]any{"session": "viewer:one", "instance": "current", "action": action, "params": params}
	}
	good := rawBody(request("writes", uploadParams(0)), []byte{1})
	for name, body := range map[string][]byte{
		"空白": nil, "只有長度": good[:4], "沒有內容": good[:len(good)-1], "長度過大": append([]byte{0xff, 0xff, 0xff, 0xff}, good[4:]...),
		"不是 JSON": rawBody("x", []byte{1}), "其他操作附帶內容": rawBody(request("write", uploadParams(0)), []byte{1}), "未知欄位": rawBody(map[string]any{"session": "viewer:one", "x": 1}, []byte{1}),
		"整體過大": rawBody(request("writes", uploadParams(0)), make([]byte, maxRawUpload)),
	} {
		if w := postFiles(s, rawContentType, "", body); w.Code != 400 {
			t.Errorf("%s：未拒絕：%d %s", name, w.Code, w.Body)
		}
	}
	plain, _ := json.Marshal(request("writes", uploadParams(0)))
	if w := postFiles(s, "application/json", "", plain); w.Code != 400 {
		t.Errorf("上傳區塊沒有內容：未拒絕：%d", w.Code)
	}
}

// 下載端兩種回覆格式的結果必須相同；長度不符時不可寫入。
func TestDownloadReadsRawReplies(t *testing.T) {
	data := make([]byte, 90*downloadBlock+77)
	for i := range data {
		data[i] = byte(i*17 + i>>9)
	}
	short := false
	client := controlledDownloadFixture(t, data, func(w http.ResponseWriter, r *http.Request, in controlledDownloadRequest) bool {
		if in.Action != "read" {
			return false
		}
		if r.Header.Get("Accept") != rawContentType {
			t.Error("沒有要求原始位元組")
		}
		start := int(in.Params.Offset)
		end := min(len(data), start+in.Params.Length)
		block := data[start:end]
		if short {
			block = block[1:]
		}
		result, _ := json.Marshal(map[string]any{"bytes": end - start, "nextOffset": end, "eof": end == len(data)})
		result = append([]byte(`{"data":"`+base64.StdEncoding.EncodeToString(block)+`",`), result[1:]...)
		respondFile(w, r, result)
		return true
	})
	_, done := startControlledDownload(t, client)
	checkControlledBytes(t, awaitControlledResult(t, done), data)
	short = true
	_, done = startControlledDownload(t, client)
	select {
	case out := <-done:
		if out.err == nil {
			t.Fatal("接受了長度不符的區塊")
		}
	case <-t.Context().Done():
	}
}

func TestReadSizedStopsAtLimit(t *testing.T) {
	for _, in := range []struct{ size, length int64 }{{10, 10}, {10, -1}, {100, -1}, {100, 100}} {
		body, err := readSized(io.LimitReader(zeroReader{}, in.size), in.length, 20)
		if err != nil || int64(len(body)) != min(in.size, 21) {
			t.Fatalf("%+v：%d %v", in, len(body), err)
		}
	}
	if _, err := readSized(io.LimitReader(zeroReader{}, 5), 10, 20); err == nil {
		t.Fatal("內容不足卻沒有回報")
	}
}

type zeroReader struct{}

func (zeroReader) Read(b []byte) (int, error) { clear(b); return len(b), nil }
