package clientui

import (
	"context"
	"errors"
	"sync"
	"time"

	"yourdesk/internal/p2p"
)

const (
	downloadBlock  = 4096
	downloadWindow = 16 // 與被控端公告的額度相同；較小的額度由轉送程序排隊。
	// 與被控端可告知的最大上限相同；舊版被控端最多 11 KiB。
	downloadMaxBlock = p2p.MaxCommandData
	// 一塊編碼後加上其他欄位的大小；其他操作的回覆都在 16 KiB 以內。
	downloadMaxReply = downloadMaxBlock/3*4 + 4096
	// 放大區塊時，自己造成的排隊延遲目標；同一條網路上的影像與輸入會一起延遲。
	downloadExtraDelay = 10 * time.Millisecond
)

// blockWindow 依回覆時間調整在途資料量，以 4 KiB 為單位。回覆時間明顯高於最低值表示資料已在途中排隊，
// 再增加不會更快，只會拖慢同一條網路上的影像與輸入。首次排隊前每塊加一以快速用滿頻寬，
// 之後每輪加一；縮小前已送出的區塊仍會偏慢，每輪最多縮小一次。
//
// 已用滿 16 塊而對端允許較大的區塊時，改為放大每一塊。這時的資料量足以在較慢的網路上持續排隊，
// 因此條件較嚴：整輪最快的一塊也比最低值慢，就視為排隊而縮小。
type blockWindow struct {
	size      int
	limit     int // 對端允許的在途量；不超過 downloadWindow 時區塊維持 4 KiB。
	base      time.Duration
	fastest   time.Duration // 放大區塊期間，本輪最短的回覆時間。
	queued    bool          // 已遇過排隊，改為每輪增加。
	hold      int           // 縮小前送出、尚未回覆的區塊數。
	confirmed int
}

func newBlockWindow(block int64) blockWindow {
	return blockWindow{size: 2, limit: int(max(downloadBlock, min(downloadMaxBlock, block)) * downloadWindow / downloadBlock)}
}

// requests 是可同時要求的區塊數，length 是每塊的大小。
func (w *blockWindow) requests() int { return min(downloadWindow, w.size) }
func (w *blockWindow) length() int64 {
	return max(downloadBlock, int64(w.size)*downloadBlock/downloadWindow) &^ 1023
}

func (w *blockWindow) shrink(least int) {
	w.hold = w.requests()
	w.size = max(least, w.size/2)
	w.queued, w.confirmed, w.fastest = true, 0, 0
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
			w.shrink(1)
		}
		return
	}
	if w.size < downloadWindow {
		if w.confirmed++; !w.queued || w.confirmed >= w.size {
			w.size, w.confirmed = w.size+1, 0
		}
		return
	}
	if w.hold > 0 || w.limit <= downloadWindow {
		return
	}
	if w.fastest == 0 || elapsed < w.fastest {
		w.fastest = elapsed
	}
	if w.confirmed++; w.confirmed < downloadWindow {
		return
	}
	if w.fastest <= w.base+downloadExtraDelay {
		grow := 1
		if !w.queued {
			grow = 4
		}
		w.size, w.confirmed, w.fastest = min(w.limit, w.size+grow), 0, 0
	} else {
		w.shrink(downloadWindow)
	}
}

type downloadedBlock struct {
	Data       string `json:"data"`
	Bytes      int    `json:"bytes"`
	NextOffset int64  `json:"nextOffset"`
	EOF        bool   `json:"eof"`

	content        []byte // 還原後的檔案內容。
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
	request := func(offset, length int64) <-chan downloadedBlock {
		done := make(chan downloadedBlock, 1)
		workers.Add(1)
		go func() {
			defer workers.Done()
			block := downloadedBlock{offset: offset, length: length}
			started := time.Now()
			block.err = c.readBlock(ctx, map[string]any{"path": path, "offset": offset, "length": block.length, "modified": meta.Modified, "size": meta.Size}, &block)
			block.elapsed = time.Since(started)
			done <- block
		}()
		return done
	}
	window := newBlockWindow(meta.Block)
	var pending []<-chan downloadedBlock
	for next := offset; next < meta.Size || len(pending) > 0; {
		for len(pending) < window.requests() && next < meta.Size {
			length := min(window.length(), meta.Size-next)
			pending = append(pending, request(next, length))
			next += length
		}
		block := <-pending[0]
		pending = pending[1:]
		if !current() {
			return errFileDownloadSuspended
		}
		if block.err != nil {
			return block.err
		}
		end := block.offset + block.length
		if int64(len(block.content)) != block.length || block.Bytes != len(block.content) || block.NextOffset != end || block.EOF != (end == meta.Size) {
			return errors.New("遠端檔案區塊不完整或已變更")
		}
		if err := accept(block.content); err != nil {
			return err
		}
		window.observe(block.elapsed)
	}
	return nil
}
