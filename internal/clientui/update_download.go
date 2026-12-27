package clientui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"yourdesk/internal/settingsfile"
)

var (
	errUpdateStore      = errors.New("無法儲存下載檔案。")
	errUpdateIncomplete = errors.New("下載檔案不完整，請重試。")
	errUpdateRejected   = errors.New("下載失敗，請稍後重試。")
)

// 部分系統的計時包含睡眠時間；喚醒後仍至少重試這麼多次，等待網路恢復。
const updateAttempts = 8

// releaseDownload 在連線中斷或停頓後，從已收到的位置接續；內容最後仍以完整的雜湊驗證。
type releaseDownload struct {
	asset    releaseAsset
	client   *http.Client
	progress func(int64)
	stall    time.Duration // 多久沒有收到資料就重新連線。
	patience time.Duration // 多久沒有新進展就放棄；另須連續失敗 updateAttempts 次。
	pause    time.Duration // 重新連線前的初始等待，連續失敗時加倍。

	file     *os.File
	hash     hash.Hash
	received int64
	most     int64 // 曾到達的最遠位置；從頭重新下載不算進展。
	advanced time.Time
	reported time.Time
}

func downloadRelease(ctx context.Context, asset releaseAsset, progress func(int64)) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("無法建立下載檔案。")
	}
	dir := filepath.Join(home, "Downloads", "YourDesk")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("無法建立下載檔案。")
	}
	file, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return "", fmt.Errorf("無法建立下載檔案。")
	}
	defer os.Remove(file.Name())
	defer file.Close()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Hour)
	defer cancel()
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		host := req.URL.Hostname()
		trusted := host == "github.com" || strings.HasSuffix(host, ".githubusercontent.com")
		if len(via) >= 10 || req.URL.Scheme != "https" || !trusted {
			return fmt.Errorf("無效的下載轉址。")
		}
		return nil
	}}
	d := &releaseDownload{asset: asset, client: client, progress: progress, stall: 30 * time.Second, patience: 3 * time.Minute, pause: time.Second, file: file}
	if err = d.run(ctx); err != nil {
		return "", err
	}
	if asset.Digest != "" && (!strings.HasPrefix(asset.Digest, "sha256:") || !strings.EqualFold(strings.TrimPrefix(asset.Digest, "sha256:"), hex.EncodeToString(d.hash.Sum(nil)))) {
		return "", fmt.Errorf("下載檔案驗證失敗，請重試。")
	}
	if err = file.Sync(); err != nil {
		return "", errUpdateStore
	}
	if err = file.Close(); err != nil {
		return "", errUpdateStore
	}
	path := filepath.Join(dir, asset.Name)
	// 防毒軟體常在下載完成時立即掃描；不等待就會丟棄整份下載。
	if err = settingsfile.Replace(file.Name(), path, 10*time.Second); err != nil {
		return "", errUpdateStore
	}
	return path, nil
}

func (d *releaseDownload) run(ctx context.Context) error {
	d.hash, d.advanced = sha256.New(), time.Now()
	defer func() {
		if d.progress != nil {
			d.progress(d.received)
		}
	}()
	pause, failed := d.pause, 0
	for {
		before := d.most
		err := d.receive(ctx)
		if d.received == d.asset.Size {
			return nil
		}
		if err == nil {
			err = errUpdateIncomplete
		}
		for _, final := range []error{errUpdateStore, errUpdateRejected} {
			if errors.Is(err, final) {
				return final
			}
		}
		// 還沒收到任何內容就失敗時立即告知，不讓使用者等待。
		if ctx.Err() != nil || d.most == 0 {
			return errUpdateRejected
		}
		if d.most > before {
			pause, failed = d.pause, 0
		}
		if failed++; failed >= updateAttempts && time.Since(d.advanced) >= d.patience {
			return errUpdateIncomplete
		}
		slog.Info("更新下載中斷，稍後從中斷位置接續", "已下載", d.received, "總量", d.asset.Size, "error", err)
		// 更換網路後，舊連線可能仍留在連線池中；不可再用它重試。
		d.client.CloseIdleConnections()
		select {
		case <-ctx.Done():
			return errUpdateRejected
		case <-time.After(pause):
		}
		pause = min(2*pause, 10*d.pause)
	}
}

// receive 完成一次要求；中途失敗時，已寫入的內容與雜湊維持一致，可由 received 接續。
func (d *releaseDownload) receive(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	watchdog := time.AfterFunc(d.stall, cancel)
	defer watchdog.Stop()
	req, err := http.NewRequestWithContext(ctx, "GET", d.asset.URL, nil)
	if err != nil {
		return errUpdateRejected
	}
	req.Header.Set("User-Agent", "YourDesk")
	req.Header.Set("Accept-Encoding", "identity") // 位置必須對應檔案本身的位元組。
	if d.received > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", d.received))
	}
	response, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	switch {
	case d.received > 0 && response.StatusCode == http.StatusPartialContent:
		if !strings.HasPrefix(response.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", d.received)) {
			return errUpdateRejected
		}
	case response.StatusCode == http.StatusOK:
		// 首次要求，或伺服器不支援接續而送來完整內容。
		if _, err = d.file.Seek(0, io.SeekStart); err != nil {
			return errUpdateStore
		}
		d.hash.Reset()
		d.received = 0
	case response.StatusCode >= 500 || response.StatusCode == http.StatusTooManyRequests:
		return fmt.Errorf("伺服器回覆 %d", response.StatusCode)
	default:
		return errUpdateRejected
	}
	buffer := make([]byte, 64<<10)
	for {
		n, readErr := response.Body.Read(buffer)
		if n > 0 {
			watchdog.Reset(d.stall)
			if d.received+int64(n) > d.asset.Size {
				return errUpdateRejected
			}
			if _, err = d.file.Write(buffer[:n]); err != nil {
				return errUpdateStore
			}
			d.hash.Write(buffer[:n])
			d.received += int64(n)
			if d.received > d.most {
				d.most, d.advanced = d.received, time.Now()
			}
			// 僅更新記憶體中的下載量，避免每一片資料都寫入設定檔。
			if d.progress != nil && time.Since(d.reported) >= 100*time.Millisecond {
				d.progress(d.received)
				d.reported = time.Now()
			}
			if d.received == d.asset.Size {
				return nil // 不等待連線結束；此時中斷也已收齊。
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}
