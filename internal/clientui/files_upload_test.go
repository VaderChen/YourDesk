package clientui

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"yourdesk/internal/agentremote"
	"yourdesk/internal/p2p"
)

type uploadedBlock struct {
	ID     string `json:"id"`
	Offset int64  `json:"offset"`
	Data   []byte `json:"data"`
	Wait   bool   `json:"wait"`
}

func uploadParams(offset int64) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"id": "upload", "offset": offset, "block": uploadBlock})
	return raw
}

// rawBody 與 files-core.js 的 requestBody 產生相同格式。
func rawBody(request any, data []byte) []byte {
	info, _ := json.Marshal(request)
	return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(info))), info...), data...)
}

func uploadReply(next int64) agentremote.Response {
	raw, _ := json.Marshal(map[string]int64{"nextOffset": next})
	return agentremote.Response{Result: raw}
}

func TestWriteFileBlocksSplitsAndSendsTogether(t *testing.T) {
	data := make([]byte, 3*uploadBlock+17)
	for i := range data {
		data[i] = byte(i*7 + i/uploadBlock)
	}
	const base = 5 * uploadBlock
	var mu sync.Mutex
	got, all := make([]byte, len(data)), make(chan struct{})
	seen := 0
	out, err := writeFileBlocks(t.Context(), uploadParams(base), data, func(ctx context.Context, raw json.RawMessage) (agentremote.Response, error) {
		var block uploadedBlock
		if err := json.Unmarshal(raw, &block); err != nil || !block.Wait || block.ID != "upload" || len(block.Data) == 0 || len(block.Data) > uploadBlock {
			t.Errorf("區塊格式：%v %+v", err, block)
		}
		mu.Lock()
		copy(got[block.Offset-base:], block.Data)
		if seen++; seen == 4 {
			close(all)
		}
		mu.Unlock()
		select { // 四塊都送出後才回覆，逐塊送出時會逾時。
		case <-all:
		case <-time.After(3 * time.Second):
			t.Error("區塊沒有同時送出")
		}
		return uploadReply(block.Offset + int64(len(block.Data))), nil
	})
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("內容不符：%v", err)
	}
	if want := uploadReply(base + int64(len(data))); !bytes.Equal(out.Result, want.Result) {
		t.Fatalf("回覆位置：%s", out.Result)
	}
}

func TestWriteFileBlocksWaitsForEveryBlockOnFailure(t *testing.T) {
	var mu sync.Mutex
	finished := 0
	out, err := writeFileBlocks(t.Context(), uploadParams(0), make([]byte, 4*uploadBlock), func(_ context.Context, raw json.RawMessage) (agentremote.Response, error) {
		var block uploadedBlock
		_ = json.Unmarshal(raw, &block)
		defer func() { mu.Lock(); finished++; mu.Unlock() }()
		switch block.Offset / uploadBlock {
		case 0:
			return uploadReply(uploadBlock), nil
		case 1: // 較晚失敗，但它才是真正的原因。
			time.Sleep(30 * time.Millisecond)
			return agentremote.Response{Code: agentremote.CodeRequestInterrupted}, errors.New("中斷")
		case 2:
			return agentremote.Response{Code: "failed"}, errors.New("後續區塊")
		default:
			time.Sleep(60 * time.Millisecond)
			return agentremote.Response{Code: "failed"}, errors.New("後續區塊")
		}
	})
	if err == nil || err.Error() != "中斷" || out.Code != agentremote.CodeRequestInterrupted {
		t.Fatalf("應回報最前面的失敗：%v %+v", err, out)
	}
	if finished != 4 {
		t.Fatalf("仍有 %d 塊在途就返回", 4-finished)
	}
}

func TestWriteFileBlocksRejectsBadInput(t *testing.T) {
	never := func(context.Context, json.RawMessage) (agentremote.Response, error) {
		t.Error("無效要求仍送往被控端")
		return agentremote.Response{}, nil
	}
	one := []byte{1}
	for name, in := range map[string]struct {
		params string
		data   []byte
	}{
		"空資料": {`{"id":"a","offset":0,"block":4096}`, nil}, "過大": {`{"id":"a","offset":0,"block":4096}`, make([]byte, uploadBatch*uploadBlock+1)}, "負位移": {`{"id":"a","offset":-1,"block":4096}`, one},
		"未知欄位": {`{"id":"a","offset":0,"block":4096,"path":"x"}`, one}, "內容重複": {`{"id":"a","offset":0,"data":"AQ==","block":4096}`, one}, "缺少參數": {"", one},
		"沒有區塊大小": {`{"id":"a","offset":0}`, one}, "區塊過大": {`{"id":"a","offset":0,"block":32769}`, one},
	} {
		if _, err := writeFileBlocks(t.Context(), json.RawMessage(in.params), in.data, never); err == nil {
			t.Errorf("%s：未拒絕", name)
		}
	}
	if _, err := writeFileBlocks(t.Context(), uploadParams(0), []byte{1, 2}, func(context.Context, json.RawMessage) (agentremote.Response, error) {
		return uploadReply(1), nil
	}); err == nil {
		t.Error("接受了不符的寫入位置")
	}
}

// 經過正式的驗證與私有管道；被控端只會看到既有的 xfer.write，舊版不需認得新名稱。
func TestFilesWritesReachHostAsSingleBlocks(t *testing.T) {
	pipe := &filesWindowPipe{messages: make(chan []byte, 8)}
	input := newProcessInput(pipe)
	t.Cleanup(func() { input.Close(); waitProcessInput(t, input.stopped) })
	remote := &process{kind: "viewer", fileConnection: true, stage: "connected", terminalInstance: "current", stdin: input, done: make(chan struct{})}
	s := &server{children: map[string]*process{"viewer:one": remote}, token: "http-test-token", origin: "http://127.0.0.1:1234"}
	data := make([]byte, uploadBatch*uploadBlock)
	for i := range data {
		data[i] = byte(i*5 + i/uploadBlock)
	}
	payload := rawBody(map[string]any{"session": "viewer:one", "instance": "current", "action": "writes", "params": uploadParams(0)}, data)
	r := httptest.NewRequest("POST", "/api/files", bytes.NewReader(payload))
	r.Header.Set("Content-Type", rawContentType)
	r.Header.Set("X-YourDesk-Token", s.token)
	r.Header.Set("Origin", s.origin)
	w, done := httptest.NewRecorder(), make(chan struct{})
	go func() { defer close(done); s.api(w, r) }()
	for range uploadBatch {
		var request struct{ Agent agentremote.Request }
		select {
		case data := <-pipe.messages:
			if err := json.Unmarshal(data, &request); err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("區塊沒有送往檢視端程序")
		}
		if request.Agent.Action != "xfer.write" {
			t.Fatalf("操作名稱：%s", request.Agent.Action)
		}
		var block uploadedBlock
		if err := json.Unmarshal(request.Agent.Params, &block); err != nil || !bytes.Equal(block.Data, data[block.Offset:][:uploadBlock]) {
			t.Fatalf("區塊內容不符：%v", err)
		}
		reply := uploadReply(block.Offset + int64(len(block.Data)))
		reply.ID = request.Agent.ID
		s.mu.Lock()
		remote.agentPending[request.Agent.ID] <- reply
		s.mu.Unlock()
	}
	waitProcessInput(t, done)
	if w.Code != 200 || !bytes.Equal(bytes.TrimSpace(w.Body.Bytes()), uploadReply(uploadBatch*uploadBlock).Result) {
		t.Fatalf("回覆：%d %s", w.Code, w.Body.String())
	}
}

// 被控端允許較大的區塊時，每塊的參數仍須放得進程序之間的單行上限（60,000 位元組）。
func TestWriteFileBlocksSplitsAtOfferedSize(t *testing.T) {
	data := make([]byte, uploadBatch*downloadMaxBlock-7)
	for i := range data {
		data[i] = byte(i*7 + i/uploadBlock)
	}
	raw, _ := json.Marshal(map[string]any{"id": "0123456789abcdef0123456789abcdef", "offset": 0, "block": downloadMaxBlock})
	var mu sync.Mutex
	got, blocks := make([]byte, len(data)), 0
	_, err := writeFileBlocks(t.Context(), raw, data, func(_ context.Context, raw json.RawMessage) (agentremote.Response, error) {
		var block uploadedBlock
		if err := json.Unmarshal(raw, &block); err != nil || len(raw) > 50000 || len(block.Data) > downloadMaxBlock {
			t.Errorf("區塊過大：參數 %d、內容 %d、%v", len(raw), len(block.Data), err)
		}
		// data 須在最前面，管道與網路才能直接取用內容；順序不同時結果仍正確，只會變慢。
		if _, data := p2p.SplitCommandData(raw); !bytes.Equal(data, block.Data) {
			t.Error("區塊內容無法直接取用")
		}
		mu.Lock()
		defer mu.Unlock()
		copy(got[block.Offset:], block.Data)
		blocks++
		return uploadReply(block.Offset + int64(len(block.Data))), nil
	})
	if err != nil || blocks != uploadBatch || !bytes.Equal(got, data) {
		t.Fatalf("分為 %d 塊：%v", blocks, err)
	}
}
