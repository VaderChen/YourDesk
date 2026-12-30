package clientui

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"yourdesk/internal/p2p"
)

// 檔案內容在頁面、檔案視窗與本機伺服器之間直接附在 JSON 之後，不轉成 base64；
// 否則同一塊內容會在本機重複編碼、逐字掃描與複製數次。格式：
//
//	JSON 長度（4 位元組，高位在前）、JSON、原始位元組
//
// 上傳由 files-core.js 的 requestBody 產生；下載由檔案視窗以 Accept 要求。只存在於本機。
const (
	rawContentType = "application/octet-stream"
	rawInfoSize    = 4
	maxRawInfo     = 16 << 10
	maxRawUpload   = rawInfoSize + maxRawInfo + uploadBatch*downloadMaxBlock
)

var errRawBody = errors.New("檔案傳輸內容格式無效")

func splitRaw(body []byte) (info json.RawMessage, data []byte, err error) {
	if len(body) < rawInfoSize {
		return nil, nil, errRawBody
	}
	size, body := binary.BigEndian.Uint32(body), body[rawInfoSize:]
	if size > maxRawInfo || int(size) >= len(body) {
		return nil, nil, errRawBody
	}
	return json.RawMessage(body[:size]), body[size:], nil
}

// readSized 依宣告的長度一次配置；長度不明時才逐步放大。超過 limit 時傳回的長度會大於 limit。
func readSized(r io.Reader, length, limit int64) ([]byte, error) {
	if length < 0 || length > limit {
		return io.ReadAll(io.LimitReader(r, limit+1))
	}
	body := make([]byte, length)
	_, err := io.ReadFull(r, body)
	return body, err
}

// decodeFiles 解析檔案操作；data 是附在後面的檔案內容，只有上傳區塊才有。
func decodeFiles(w http.ResponseWriter, r *http.Request, value any) (data []byte, err error) {
	if r.Header.Get("Content-Type") != rawContentType {
		return nil, decode(w, r, value)
	}
	body, err := readSized(r.Body, r.ContentLength, maxRawUpload)
	if err != nil {
		return nil, err
	}
	if len(body) > maxRawUpload {
		return nil, errRawBody
	}
	info, data, err := splitRaw(body)
	if err != nil {
		return nil, err
	}
	return data, decodeStrict(bytes.NewReader(info), value)
}

// respondFile 在對方接受時以原始位元組回覆檔案內容；內容很小或對方不接受時維持 JSON。
func respondFile(w http.ResponseWriter, r *http.Request, result json.RawMessage) {
	if r.Header.Get("Accept") == rawContentType {
		if info, data := p2p.SplitCommandData(result); len(data) > 0 && len(info) <= maxRawInfo && json.Valid(info) {
			body := make([]byte, 0, rawInfoSize+len(info)+len(data))
			body = binary.BigEndian.AppendUint32(body, uint32(len(info)))
			body = append(append(body, info...), data...)
			w.Header().Set("Content-Type", rawContentType)
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			_, _ = w.Write(body)
			return
		}
	}
	respond(w, 200, result)
}
