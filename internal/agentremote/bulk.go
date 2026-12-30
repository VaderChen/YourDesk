package agentremote

import (
	"bytes"
	"encoding/json"
)

// 傳檔時每個區塊都是一行，內容以 base64 放在 params 或 result 開頭的 data 欄位。完整的 JSON 處理會逐字
// 掃描數次，佔去兩個程序傳檔時的大部分運算；欄位在最前面時跳過這段文字，只處理其餘欄位。
// 行的格式不變，不符合條件的內容一律走完整的編碼與解析。
const (
	bulkField    = `{"data":"`
	requestHead  = `{"agent":{"params":`
	responseHead = `{"result":`
	minBulk      = 1024
)

// bulkSize 是 raw 開頭整個 data 欄位的長度，含左大括號；內容不大或含跳脫字元時為 0。
func bulkSize(raw []byte) int {
	text, found := bytes.CutPrefix(raw, []byte(bulkField))
	if !found {
		return 0
	}
	end := bytes.IndexByte(text, '"')
	if end < minBulk || bytes.IndexByte(text[:end], '\\') >= 0 {
		return 0
	}
	return len(bulkField) + end + 1
}

// splice 把 raw 原樣放在其餘欄位之前。raw 已通過 JSON 解析，但空白中的換行會把一行拆成兩行，
// 使對方另外解讀後半段，因此含換行時改用完整編碼。
func splice(head string, raw json.RawMessage, rest any) ([]byte, bool) {
	if bulkSize(raw) == 0 || bytes.IndexByte(raw, '\n') >= 0 {
		return nil, false
	}
	fields, err := json.Marshal(rest)
	if err != nil {
		return nil, false
	}
	line := make([]byte, 0, len(head)+len(raw)+len(fields)+2) // 另留給操作的右大括號與換行。
	line = append(append(append(line, head...), raw...), ',')
	return append(line, fields[1:]...), true
}

// EncodeRequest 產生主介面交給連線程序的一行操作，不含換行。
func EncodeRequest(r Request) ([]byte, error) {
	short := r
	short.Params = nil
	if line, ok := splice(requestHead, r.Params, short); ok {
		return append(line, '}'), nil
	}
	return json.Marshal(map[string]Request{"agent": r})
}

// EncodeResponse 產生連線程序送回的一行結果，不含前綴與換行。
func EncodeResponse(r Response) ([]byte, error) {
	short := r
	short.Result = nil
	if line, ok := splice(responseHead, r.Result, short); ok {
		return line, nil
	}
	return json.Marshal(r)
}

// unsplice 解析去掉大段文字後的其餘內容，再由 restore 把原文放回。原文只確認沒有跳脫字元，
// 使用內容的一方仍須自行驗證 base64。
func unsplice(line []byte, head string, value any) (restore func(json.RawMessage) json.RawMessage, ok bool) {
	body, found := bytes.CutPrefix(line, []byte(head))
	n := bulkSize(body)
	if !found || n == 0 || n >= len(body) {
		return nil, false
	}
	rest := body[n:]
	switch {
	case len(rest) > 1 && rest[0] == ',' && rest[1] == '"':
		rest = rest[1:]
	case rest[0] != '}':
		return nil, false
	}
	short := make([]byte, 0, len(head)+1+len(rest))
	short = append(append(append(short, head...), '{'), rest...)
	if json.Unmarshal(short, value) != nil {
		return nil, false
	}
	return func(small json.RawMessage) json.RawMessage {
		full := append(make(json.RawMessage, 0, n+len(small)), body[:n]...)
		if small = small[1:]; small[0] != '}' {
			full = append(full, ',')
		}
		return append(full, small...)
	}, true
}

// DecodeRequest 解析帶有檔案內容的操作；其他訊息傳回 false，由呼叫端完整解析。
func DecodeRequest(line []byte) (*Request, bool) {
	var envelope struct {
		Agent *Request `json:"agent"`
	}
	restore, ok := unsplice(line, requestHead, &envelope)
	if !ok || envelope.Agent == nil || len(envelope.Agent.Params) < 2 {
		return nil, false
	}
	envelope.Agent.Params = restore(envelope.Agent.Params)
	return envelope.Agent, true
}

// DecodeResponse 解析連線程序送回的一行結果。
func DecodeResponse(line []byte) (Response, error) {
	var out Response
	if restore, ok := unsplice(line, responseHead, &out); ok && len(out.Result) >= 2 {
		out.Result = restore(out.Result)
		return out, nil
	}
	out = Response{}
	err := json.Unmarshal(line, &out)
	return out, err
}
