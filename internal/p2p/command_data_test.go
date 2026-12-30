package p2p

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pion/webrtc/v4"
)

type testBlock struct {
	Data []byte `json:"data"`
	Size int    `json:"size"`
}

func (b testBlock) SplitData() (any, []byte) { return map[string]int{"size": b.Size}, b.Data }

func testBytes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i>>8)
	}
	return b
}

// 對端是舊版時須維持 JSON；兩端都支援時不再多佔三分之一流量。呼叫者與只認得 JSON 的處理函式看到的內容都相同。
func TestCommandDataTravelsRaw(t *testing.T) {
	for _, supported := range []bool{true, false} {
		a, b := clipboardTestPeers(t, nil)
		block := testBytes(11 * 1024)
		var direct, legacy atomic.Pointer[[]byte]
		if err := errors.Join(
			b.RegisterCommandData("test.direct", 4, func(_ context.Context, params json.RawMessage, data []byte) (any, error) {
				got := append([]byte(nil), data...)
				if len(data) == 0 {
					var in testBlock
					if err := json.Unmarshal(params, &in); err != nil {
						return nil, err
					}
					got = in.Data
				} else if string(params) != `{"id":7}` {
					return nil, errors.New("參數不符：" + string(params))
				}
				direct.Store(&got)
				return testBlock{Data: got, Size: len(got)}, nil
			}),
			b.RegisterCommandWindow("test.json", 4, func(_ context.Context, params json.RawMessage) (any, error) {
				got := append([]byte(nil), params...)
				legacy.Store(&got)
				return testBlock{Data: testBytes(10), Size: 10}, nil
			})); err != nil {
			t.Fatal(err)
		}
		clipboardEventually(t, func() bool {
			b.commands.mu.Lock()
			defer b.commands.mu.Unlock()
			return a.SupportsCommand("test.json") && b.commands.remote.RawData
		})
		if !supported {
			for _, p := range []*Peer{a, b} { // 等同於對端沒有公告。
				p.commands.mu.Lock()
				p.commands.remote.RawData = false
				p.commands.mu.Unlock()
			}
		}
		params := json.RawMessage(`{"data":"` + base64.StdEncoding.EncodeToString(block) + `","id":7}`)
		before, _ := a.TrafficBytes()
		beforeResult, _ := b.TrafficBytes()
		out, err := a.CallCommandParams(context.Background(), "test.direct", params)
		if err != nil {
			t.Fatal(err)
		}
		after, _ := a.TrafficBytes()
		afterResult, _ := b.TrafficBytes()
		if want := `{"data":"` + base64.StdEncoding.EncodeToString(block) + `","size":11264}`; string(out.Result) != want {
			t.Fatalf("回覆內容不同：%.80s", out.Result)
		}
		if got := direct.Load(); got == nil || !bytes.Equal(*got, block) {
			t.Fatal("處理函式收到的內容不同")
		}
		for name, sent := range map[string]uint64{"參數": after - before, "回覆": afterResult - beforeResult} {
			if raw := sent < 11*1024+300; raw != supported {
				t.Errorf("支援 %v 時%s佔 %d 位元組", supported, name, sent)
			}
		}
		// 較大的區塊只有原始位元組放得下；對端不支援時須明確失敗，不可送出過大的 JSON。
		large := testBytes(MaxCommandData)
		out, err = a.CallCommandParams(context.Background(), "test.direct", json.RawMessage(`{"data":"`+base64.StdEncoding.EncodeToString(large)+`","id":7}`))
		if (err == nil) != supported || supported && string(out.Result) != `{"data":"`+base64.StdEncoding.EncodeToString(large)+`","size":32768}` {
			t.Fatalf("支援 %v 時傳送 %d 位元組：%v", supported, len(large), err)
		}
		b.commands.mu.Lock()
		for id, kept := range b.commands.received {
			if kept != nil && len(kept.data) > 0 {
				t.Errorf("第 %d 筆回覆仍保留 %d 位元組的內容", id, len(kept.data))
			}
		}
		b.commands.mu.Unlock()
		if _, err = a.CallCommandParams(context.Background(), "test.json", params); err != nil {
			t.Fatal(err)
		}
		if got := legacy.Load(); got == nil || string(*got) != string(params) {
			t.Fatal("只認得 JSON 的處理函式收到不同的參數")
		}
	}
}

func TestCommandDataSplitIsLossless(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString(testBytes(2000))
	for name, test := range map[string]struct {
		raw   string
		split bool
	}{
		"其後有欄位":        {`{"data":"` + encoded + `","id":"a,b","wait":true}`, true},
		"只有內容":         {`{"data":"` + encoded + `"}`, true},
		"內容很小":         {`{"data":"AAAA","id":1}`, false},
		"不是 base64":    {`{"data":"` + strings.Repeat("ab-_", 600) + `"}`, false},
		"結尾位元不是零":      {`{"data":"` + strings.Repeat("AAAA", 600) + `AB=="}`, false},
		"含跳脫字元":        {`{"data":"` + strings.Repeat("AAAA", 600) + `\n"}`, false},
		"欄位不在最前面":      {`{"id":1,"data":"` + encoded + `"}`, false},
		"超過附加資料的上限":    {`{"data":"` + base64.StdEncoding.EncodeToString(testBytes(MaxCommandData+3)) + `"}`, false},
		"剛好是附加資料的上限":   {`{"data":"` + base64.StdEncoding.EncodeToString(testBytes(MaxCommandData)) + `"}`, true},
		"沒有參數":         {``, false},
		"冒號後有空白，照原樣傳送": {`{"data": "` + encoded + `"}`, false},
	} {
		rest, data := SplitCommandData(json.RawMessage(test.raw))
		if (data != nil) != test.split {
			t.Errorf("%s：拆開為 %v", name, data != nil)
		}
		if joined, err := joinCommandData(rest, data); err != nil || string(joined) != test.raw {
			t.Errorf("%s：還原後不同 %v", name, err)
		}
	}
}

func TestRawControlRejectsMalformed(t *testing.T) {
	response := Control{Type: "command-response", CommandResponse: &CommandResponse{Version: CommandVersion, ID: 1, Result: json.RawMessage(`{}`)}}
	valid, err := encodeRawControl(response, testBytes(2000))
	if err != nil {
		t.Fatal(err)
	}
	if c, err := receiveControl(valid); err != nil || c.CommandResponse == nil || !bytes.Equal(c.CommandResponse.data, testBytes(2000)) {
		t.Fatal("有效的訊息無法解析", err)
	}
	plain, _ := encodeRawControl(response, nil)
	if want, _ := encodeControl(response); !bytes.Equal(plain, want) {
		t.Fatal("沒有附加資料時格式不同")
	}
	size := func(n uint32) []byte {
		b := bytes.Clone(valid)
		binary.BigEndian.PutUint32(b[1:], n)
		return b
	}
	tooLarge, _ := encodeRawControl(response, make([]byte, MaxCommandData+1))
	move, _ := encodeRawControl(Control{Type: "move"}, testBytes(2000))
	for name, b := range map[string][]byte{"空白": nil, "只有標記": {rawControlMark}, "標頭不完整": valid[:4], "沒有內容": valid[:rawControlHeader], "長度過大": size(math.MaxUint32), "長度等於全部": size(uint32(len(valid) - rawControlHeader)), "長度為零": size(0), "附加過多": tooLarge, "不是指令": move} {
		if _, err := receiveControl(b); err == nil {
			t.Errorf("接受了%s的訊息", name)
		}
	}
	for _, rest := range []string{"", "1", "{", "[]", `"a"`} {
		if joined, err := joinCommandData(json.RawMessage(rest), []byte("abc")); err == nil && !json.Valid(joined) {
			t.Errorf("%q 還原成無效的 JSON：%s", rest, joined)
		}
	}
}

func TestCommandReplaysAreBounded(t *testing.T) {
	a, b := clipboardTestPeers(t, nil)
	var executions atomic.Int32
	release := make(chan struct{})
	if err := errors.Join(b.RegisterCommand("test.count", func(context.Context) (any, error) { return executions.Add(1), nil }),
		b.RegisterCommand("test.hold", func(ctx context.Context) (any, error) { <-release; return nil, nil })); err != nil {
		t.Fatal(err)
	}
	clipboardEventually(t, func() bool { return a.SupportsCommand("test.hold") })
	replies := make(chan CommandResponse, 8)
	a.onMessage(a.control, func(m webrtc.DataChannelMessage) {
		if c, err := receiveControl(m.Data); err == nil && c.CommandResponse != nil {
			replies <- *c.CommandResponse
		}
	})
	budget := int64(5000)
	send := func(id uint64, method string) {
		b.handleCommand(Control{Type: "command-request", CommandRequest: &CommandRequest{Version: CommandVersion, ID: id, Method: method, Expires: 1, TimeoutMS: &budget}})
	}
	call := func(id uint64, method string) CommandResponse {
		send(id, method)
		return <-replies
	}
	kept := func() int { b.commands.mu.Lock(); defer b.commands.mu.Unlock(); return len(b.commands.received) }

	send(1, "test.hold")
	for id := uint64(2); id <= 400; id++ {
		if out := call(id, "test.count"); out.Code != "" || out.ID != id {
			t.Fatalf("%d：%+v", id, out)
		}
	}
	if n := kept(); n > keptCommands+1 {
		t.Errorf("保留了 %d 筆", n)
	}
	if out := call(400, "test.count"); out.Code != "" || string(out.Result) != "399" || executions.Load() != 399 {
		t.Errorf("重複的序號重新執行：%+v %d", out, executions.Load())
	}
	if out := call(200, "test.count"); out.Code != "stale_request" {
		t.Errorf("過期的序號：%+v", out)
	}
	// 執行很久的指令仍可辨識為處理中，完成後不再保留。
	if out := call(1, "test.hold"); out.Code != "in_progress" {
		t.Errorf("執行中的指令：%+v", out)
	}
	close(release)
	if out := <-replies; out.ID != 1 {
		t.Errorf("執行中的指令沒有回覆：%+v", out)
	}
	if n := kept(); n > keptCommands {
		t.Errorf("完成後仍保留 %d 筆", n)
	}
	// 對端可以任意跳過序號；處理時間不可隨之增加。
	if out := call(math.MaxUint64, "test.count"); out.Code != "" {
		t.Errorf("跳過序號：%+v", out)
	}
	if n := kept(); n != 1 {
		t.Errorf("跳過後保留 %d 筆", n)
	}
	if out := call(math.MaxUint64-keptCommands, "test.count"); out.Code != "stale_request" {
		t.Errorf("跳過後的舊序號：%+v", out)
	}
}
