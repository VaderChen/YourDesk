package p2p

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
)

// 檔案內容原以 base64 放在指令 JSON 的 data 欄位，多佔三分之一的流量，兩端還要各自掃描數次。
// 兩端都公告 rawData 時，改在 JSON 之後直接附上原始位元組：
//
//	標記（1 位元組）、JSON 長度（4 位元組）、JSON、原始位元組
//
// 標記不會是 JSON 的開頭，舊格式仍可同時使用。接收端的處理函式與呼叫者若只認得 JSON，收到的內容與舊格式完全相同。
const (
	rawControlMark   = 1
	rawControlHeader = 5
	// 較小的內容節省有限，維持單純的 JSON。
	minCommandData = 1024
	// MaxCommandData 不受 JSON 的 16 KiB 上限限制；加上指令本身仍小於單則訊息的 64 KiB 上限。
	MaxCommandData = 32 * 1024
)

const dataPrefix = `{"data":"`

var errRawControl = errors.New("控制訊息格式無效")

// DataResult 由附有大量位元組的回覆實作。rest 是不含 data 欄位的內容；
// 對端不支援原始位元組時改為直接編碼整個值，須以 []byte 的 data 欄位表示同一份資料。
type DataResult interface {
	SplitData() (rest any, data []byte)
}

// AcceptsRawData 回報對端是否接受附在指令之後的原始位元組；不接受時，內容編碼後須在 JSON 的上限內。
func (p *Peer) AcceptsRawData() bool {
	p.commandsInit()
	p.commands.mu.Lock()
	defer p.commands.mu.Unlock()
	return p.commands.remote.Version == CommandVersion && p.commands.remote.RawData
}

// encodeRawControl 的 data 為空時即為一般的控制訊息。
func encodeRawControl(c Control, data []byte) ([]byte, error) {
	head, err := encodeControl(c)
	if err != nil || len(data) == 0 {
		return head, err
	}
	out := make([]byte, rawControlHeader, rawControlHeader+len(head)+len(data))
	out[0] = rawControlMark
	binary.BigEndian.PutUint32(out[1:], uint32(len(head)))
	return append(append(out, head...), data...), nil
}

// decodeRawControl 傳回的資料沿用 b 的記憶體。
func decodeRawControl(b []byte, c *Control) ([]byte, error) {
	if len(b) == 0 || b[0] != rawControlMark {
		return nil, decodeControl(b, c)
	}
	if len(b) < rawControlHeader {
		return nil, errRawControl
	}
	size, body := binary.BigEndian.Uint32(b[1:]), b[rawControlHeader:]
	if uint64(size) >= uint64(len(body)) || len(body)-int(size) > MaxCommandData {
		return nil, errRawControl
	}
	if err := decodeControl(body[:size], c); err != nil {
		return nil, err
	}
	if c.CommandRequest == nil && c.CommandResponse == nil {
		return nil, errRawControl
	}
	return body[size:], nil
}

// receiveControl 解析收到的控制訊息，附加的位元組隨指令傳遞。
func receiveControl(b []byte) (c Control, err error) {
	data, err := decodeRawControl(b, &c)
	if c.CommandRequest != nil {
		c.CommandRequest.data = data
	} else if c.CommandResponse != nil {
		c.CommandResponse.data = data
	}
	return c, err
}

// SplitCommandData 取出 JSON 物件開頭的 data 欄位；不是可完整還原的 base64，或內容很小時原樣傳回。
// 只檢查取出的內容；傳回的其餘 JSON 有效時，raw 也必定有效。
func SplitCommandData(raw json.RawMessage) (json.RawMessage, []byte) {
	if !bytes.HasPrefix(raw, []byte(dataPrefix)) {
		return raw, nil
	}
	text := raw[len(dataPrefix):]
	end := bytes.IndexByte(text, '"')
	if end < 0 || base64.StdEncoding.DecodedLen(end) < minCommandData || end > base64.StdEncoding.EncodedLen(MaxCommandData) {
		return raw, nil
	}
	data := make([]byte, base64.StdEncoding.DecodedLen(end))
	n, err := base64.StdEncoding.Strict().Decode(data, text[:end])
	if err != nil {
		return raw, nil
	}
	switch rest := text[end+1:]; {
	case len(rest) > 1 && rest[0] == ',' && rest[1] == '"':
		out := make(json.RawMessage, 0, len(rest))
		return append(append(out, '{'), rest[1:]...), data[:n]
	case string(rest) == "}":
		return json.RawMessage("{}"), data[:n]
	}
	return raw, nil
}

// joinCommandData 還原成 data 欄位在最前面的 JSON 物件。
func joinCommandData(rest json.RawMessage, data []byte) (json.RawMessage, error) {
	if len(data) == 0 {
		return rest, nil
	}
	if rest = bytes.TrimSpace(rest); len(rest) < 2 || rest[0] != '{' {
		return nil, errRawControl
	}
	body := bytes.TrimLeft(rest[1:], " \t\r\n")
	out := make([]byte, 0, len(dataPrefix)+base64.StdEncoding.EncodedLen(len(data))+2+len(body))
	out = base64.StdEncoding.AppendEncode(append(out, dataPrefix...), data)
	out = append(out, '"')
	if body[0] != '}' {
		out = append(out, ',')
	}
	return append(out, body...), nil
}
