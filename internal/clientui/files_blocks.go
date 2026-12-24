package clientui

import (
	"context"
	"encoding/base64"
	"errors"
	"sync"
	"time"
)

const (
	downloadBlock  = 4096
	downloadWindow = 16 // 與被控端公告的額度相同；較小的額度由轉送程序排隊。
)

// blockWindow 依回覆時間調整同時要求的區塊數。回覆時間明顯高於最低值表示資料已在途中排隊，
// 再增加不會更快，只會拖慢同一條網路上的影像與輸入。首次排隊前每塊加一以快速用滿頻寬，
// 之後每輪加一；縮小前已送出的區塊仍會偏慢，每輪最多縮小一次。
type blockWindow struct {
	size      int
	base      time.Duration
	queued    bool // 已遇過排隊，改為每輪增加。
	hold      int  // 縮小前送出、尚未回覆的區塊數。
	confirmed int
}

func (w *blockWindow) observe(elapsed time.Duration) {
	w.hold = max(0, w.hold-1)
	if w.base == 0 || elapsed < w.base {
		w.base = elapsed
	} else if w.size == 1 && w.hold == 0 {
		// 單獨送出的區塊沒有自己造成的排隊；仍然偏慢表示路徑已改變，否則會一直停在一塊。
		// 逐步上調，避免把影像暫時佔用頻寬當成新的基準。
		w.base = min(elapsed, w.base+w.base/4+time.Millisecond)
	}
	if elapsed > w.base+w.base/2+60*time.Millisecond {
		if w.hold == 0 {
			w.hold = w.size
			w.size = max(1, w.size/2)
			w.queued, w.confirmed = true, 0
		}
		return
	}
	if w.confirmed++; !w.queued || w.confirmed >= w.size {
		w.size, w.confirmed = min(downloadWindow, w.size+1), 0
	}
}

type downloadedBlock struct {
	Data       string `json:"data"`
	Bytes      int    `json:"bytes"`
	NextOffset int64  `json:"nextOffset"`
	EOF        bool   `json:"eof"`

	offset, length int64
	elapsed        time.Duration
	err            error
}

// readBlocks 從 offset 起讀到檔尾。區塊同時要求，但驗證與交付維持檔案順序；
// 任何一塊失敗就放棄後面的區塊，已交付的位置仍是續傳的唯一依據。
func (c *fileDownloadClient) readBlocks(ctx context.Context, control *fileDownloadControl, epoch uint64, path string, meta fileDownloadMetadata, offset int64, accept func([]byte) error) error {
	current := func() bool { return true }
	if control != nil {
		request, finish, err := control.request(epoch)
		if err != nil {
			return err
		}
		defer finish()
		ctx, current = request, func() bool { return control.current(epoch) }
	}
	ctx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer workers.Wait()
	defer cancel()
	request := func(offset int64) <-chan downloadedBlock {
		done := make(chan downloadedBlock, 1)
		workers.Add(1)
		go func() {
			defer workers.Done()
			block := downloadedBlock{offset: offset, length: min(downloadBlock, meta.Size-offset)}
			started := time.Now()
			block.err = c.call(ctx, "read", map[string]any{"path": path, "offset": offset, "length": block.length, "modified": meta.Modified, "size": meta.Size}, &block)
			block.elapsed = time.Since(started)
			done <- block
		}()
		return done
	}
	window := blockWindow{size: 2}
	var pending []<-chan downloadedBlock
	var decoded []byte
	for next := offset; next < meta.Size || len(pending) > 0; {
		for len(pending) < window.size && next < meta.Size {
			pending = append(pending, request(next))
			next += min(downloadBlock, meta.Size-next)
		}
		block := <-pending[0]
		pending = pending[1:]
		if !current() {
			return errFileDownloadSuspended
		}
		if block.err != nil {
			return block.err
		}
		var err error
		decoded, err = base64.StdEncoding.AppendDecode(decoded[:0], []byte(block.Data))
		end := block.offset + block.length
		if err != nil || int64(len(decoded)) != block.length || block.Bytes != len(decoded) || block.NextOffset != end || block.EOF != (end == meta.Size) {
			return errors.New("遠端檔案區塊不完整或已變更")
		}
		if err := accept(decoded); err != nil {
			return err
		}
		window.observe(block.elapsed)
	}
	return nil
}
