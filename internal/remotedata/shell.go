package remotedata

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	shellOutput = 12 << 10
	// 整個回覆不可超過 16 KiB；換行、引號與控制碼在 JSON 中會變長。
	shellEncoded = 15 << 10
)

// 持續消耗輸出，只保留有限內容，避免管線塞住或回應過大。
type outputBuffer struct {
	mu        sync.Mutex
	data      []byte
	truncated bool
}

func (b *outputBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	remaining := shellOutput - len(b.data)
	if n > remaining {
		b.truncated = true
		p = p[:remaining]
	}
	b.data = append(b.data, p...)
	return n, nil
}
func (b *outputBuffer) result(code int, timedOut bool, shell string) any {
	b.mu.Lock()
	defer b.mu.Unlock()
	output, shortened := fitJSON(outputText(b.data, b.truncated, decodeLegacy), shellEncoded)
	return map[string]any{"output": output, "exitCode": code, "timedOut": timedOut, "truncated": b.truncated || shortened, "shell": shell}
}

// outputText 將輸出轉為 UTF-8。程式各自決定編碼，同一份輸出可能混用，因此逐行判斷：
// 不是 UTF-8 的行才以 legacy 解讀。各種代碼頁的多位元組字元都不含換行。
func outputText(data []byte, truncated bool, legacy func([]byte) string) string {
	var out strings.Builder
	for line := range bytes.SplitAfterSeq(data, []byte{'\n'}) {
		if whole := trimPartialRune(line); truncated && len(whole) < len(line) && utf8.Valid(whole) {
			line = whole // 輸出上限剛好切在字元中間。
		}
		if utf8.Valid(line) {
			out.Write(line)
		} else {
			out.WriteString(strings.ToValidUTF8(legacy(line), "�"))
		}
	}
	return out.String()
}

// trimPartialRune 去掉結尾不完整的 UTF-8 字元。
func trimPartialRune(data []byte) []byte {
	for i := len(data) - 1; i >= max(0, len(data)-utf8.UTFMax); i-- {
		if utf8.RuneStart(data[i]) {
			if !utf8.FullRune(data[i:]) {
				return data[:i]
			}
			break
		}
	}
	return data
}

// fitJSON 縮短文字，使其 JSON 表示不超過 limit。
func fitJSON(text string, limit int) (string, bool) {
	shortened := false
	for {
		encoded, _ := json.Marshal(text)
		if len(encoded) <= limit {
			return text, shortened
		}
		text = string(trimPartialRune([]byte(text[:len(text)*limit/len(encoded)*9/10])))
		shortened = true
	}
}
func checkRegular(f *os.File, err error) (*os.File, error) {
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		if err == nil {
			err = errors.New("只能讀取一般檔案")
		}
		return nil, err
	}
	return f, nil
}
