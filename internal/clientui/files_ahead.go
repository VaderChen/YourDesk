package clientui

import (
	"context"
	"errors"
)

const (
	// 頁面依序下載許多小檔案時，提前讀取接下來的檔案；總量不超過單一下載原本可同時要求的 64 KiB。
	aheadFiles = 3
	aheadSize  = 16 * 1024
)

// aheadFile 是提前讀取的完整小檔案；done 關閉後才可讀取其他欄位。
type aheadFile struct {
	done chan struct{}
	meta fileDownloadMetadata
	data []byte
	err  error
}

// readAhead 在背景讀取接下來的小檔案；除了即將下載的 current，不在清單中的舊內容一併捨棄。
// 任何失敗都不回報，輪到該檔案時再依一般流程下載。
func (c *fileDownloadClient) readAhead(ctx context.Context, current string, following []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	next := make(map[string]*aheadFile, aheadFiles+1)
	if file := c.ahead[current]; file != nil {
		next[current] = file
	}
	for _, path := range following[:min(len(following), aheadFiles)] {
		if file := c.ahead[path]; file != nil {
			next[path] = file
			continue
		}
		file := &aheadFile{done: make(chan struct{})}
		next[path] = file
		go func() {
			defer close(file.done)
			if file.err = c.call(ctx, "stat", map[string]any{"path": path}, &file.meta); file.err != nil {
				return
			}
			if file.meta.Directory || file.meta.Size < 0 || file.meta.Size > aheadSize {
				file.err = errors.New("不提前讀取此項目")
				return
			}
			file.err = c.readBlocks(ctx, nil, 0, path, file.meta, 0, func(data []byte) error {
				file.data = append(file.data, data...)
				return nil
			})
		}()
	}
	c.ahead = next
}

// takeAhead 取出已讀完的內容。呼叫端須在此之後再查詢一次來源，版本相同才可使用。
func (c *fileDownloadClient) takeAhead(ctx context.Context, path string) *aheadFile {
	c.mu.Lock()
	file := c.ahead[path]
	delete(c.ahead, path)
	c.mu.Unlock()
	if file == nil {
		return nil
	}
	select {
	case <-file.done:
	case <-ctx.Done():
		return nil
	}
	if file.err != nil {
		return nil
	}
	return file
}
