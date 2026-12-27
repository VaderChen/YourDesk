// Package textpack 壓縮命令列輸出。每次往返的回覆大小有上限，壓縮後一次可以送達數倍的文字。
package textpack

import (
	"bytes"
	"compress/flate"
	"encoding/json"
	"errors"
	"io"
	"sync"
)

const (
	// Limit 是單次回覆還原後的上限。
	Limit = 64 << 10
	// 一個封包就能送完的輸出不需要壓縮；逐鍵輸入的回應都屬於這一類。
	worthwhile = 1 << 10
)

// 壓縮器約佔 1 MB，連續輸出時重複使用，閒置後由系統回收。
var writers = sync.Pool{New: func() any { w, _ := flate.NewWriter(nil, flate.DefaultCompression); return w }}

// Pack 壓縮 data 開頭的部分，使結果不超過 size，並傳回涵蓋的長度。
// 沒有好處時傳回 0，由呼叫端直接傳送原文。
func Pack(data []byte, size int) (int, []byte) {
	n := min(len(data), Limit)
	// 開頭與後段的壓縮率可能不同，依實際結果縮短後再試。
	for range 4 {
		if n <= worthwhile {
			return 0, nil
		}
		var out bytes.Buffer
		w := writers.Get().(*flate.Writer)
		w.Reset(&out)
		_, _ = w.Write(data[:n])
		_ = w.Close()
		writers.Put(w)
		if out.Len() <= size {
			if out.Len() >= n {
				return 0, nil
			}
			return n, out.Bytes()
		}
		if n = n * size / out.Len() * 9 / 10; n <= size {
			return 0, nil // 直接傳送原文可以送得更多。
		}
	}
	return 0, nil
}

// Unpack 還原 Pack 的結果；超過 Limit 視為無效，避免異常資料佔用大量記憶體。
func Unpack(packed []byte) ([]byte, error) {
	r := flate.NewReader(bytes.NewReader(packed))
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, Limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > Limit {
		return nil, errors.New("終端機輸出過大")
	}
	return data, nil
}

// UnpackResult 將讀取結果的 packed 欄位還原為 data；沒有壓縮時原樣傳回，使用者不需要知道有沒有壓縮。
func UnpackResult(result json.RawMessage) (json.RawMessage, error) {
	var in map[string]json.RawMessage
	if json.Unmarshal(result, &in) != nil || in["packed"] == nil {
		return result, nil
	}
	var packed, data []byte
	err := json.Unmarshal(in["packed"], &packed)
	if err == nil {
		data, err = Unpack(packed)
	}
	if err != nil {
		return nil, errors.New("終端機輸出無法解讀，請重新連線。")
	}
	delete(in, "packed")
	if in["data"], err = json.Marshal(data); err != nil {
		return nil, err
	}
	return json.Marshal(in)
}
