//go:build darwin && cgo

package clipboard

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"yourdesk/internal/authlog"

	"golang.org/x/sys/unix"
)

func nativePullSupported() bool { _, err := os.Stat("/sbin/mount_webdav"); return err == nil }

type davReader struct {
	offer    *pullOffer
	index    int
	position int64
	ahead    *aheadReader
}

// Finder 所需的小段完成即可交付，不先等待整個 256 KiB 預讀區塊。
// 預設維持單一同步請求與既有傳輸背壓；確認網路有餘裕後才由 aheadReader 提前要求下一塊。
func (r *davReader) Read(p []byte) (int, error) {
	if r.ahead == nil || r.ahead.position != r.position {
		r.ahead = &aheadReader{size: r.offer.entries[r.index].Size, position: r.position, next: r.position, read: func(offset int64, p []byte) (int, time.Duration, error) {
			return r.offer.fetch(r.index, offset, p)
		}}
	}
	n, err := r.ahead.Read(p)
	r.position = r.ahead.position
	return n, err
}

// 交付資料後最多每 100 ms 刷出 HTTP 緩衝；不另開 goroutine 操作 writer。
// 不提供 ReaderFrom，確保 ServeContent 的複製經過 Write。
type davProgressWriter struct {
	http.ResponseWriter
	lastFlush time.Time
}

func (w *davProgressWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if n > 0 && err == nil && time.Since(w.lastFlush) >= 100*time.Millisecond {
		if f, ok := w.ResponseWriter.(http.Flusher); ok {
			f.Flush()
			w.lastFlush = time.Now()
		}
	}
	return n, err
}
func (r *davReader) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		off += r.position
	case io.SeekEnd:
		off += r.offer.entries[r.index].Size
	default:
		return 0, os.ErrInvalid
	}
	if off < 0 {
		return 0, os.ErrInvalid
	}
	r.position = off
	return off, nil
}

// 讀取錯誤保留給 serveDAVFile；ServeContent 不回報內容讀取失敗。
type davContent struct {
	io.ReadSeeker
	err error
}

func (c *davContent) Read(p []byte) (int, error) {
	n, err := c.ReadSeeker.Read(p)
	if err != nil && err != io.EOF {
		c.err = err
	}
	return n, err
}

// 內容不足時，HTTP 伺服器只會正常關閉連線；macOS 的 WebDAV 會把它當成檔案結尾，使複製回報成功
// 卻留下殘缺檔案，之後重新貼上也沿用同一份殘缺快取。分段傳輸無法避免，重設連線則可能讓複製卡住。
// 因此讀取失敗時由 failed 先卸載整份清單，使進行中的複製得到錯誤，之後才結束連線。
func serveDAVFile(w http.ResponseWriter, r *http.Request, name string, modified time.Time, file io.ReadSeeker, failed func()) {
	content := &davContent{ReadSeeker: file}
	http.ServeContent(&davProgressWriter{ResponseWriter: w}, r, name, modified, content)
	if content.err != nil {
		failed()
		panic(http.ErrAbortHandler)
	}
}

// refuseRange 拒絕只讀取一段內容的要求。macOS 開啟檔案後會下載整份內容，另以範圍要求提前讀取還沒下載到的部分：
// 同一份內容因此經網路傳兩次，複製仍要等整份下載完；最後一段超出檔尾時，macOS 還會把整段視為有效資料，
// 使檔案尾端多出一串零而複製回報成功。拒絕後 macOS 改為等待下載，內容與長度都正確。
func refuseRange(w http.ResponseWriter, r *http.Request, size int64) bool {
	if r.Header.Get("Range") == "" {
		return false
	}
	w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
	w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
	return true
}

// 強制卸載開始後才結束連線，未完成的複製才會回報失敗；兩者次序相反會留下看似成功的殘缺檔案。
// 卸載又須等進行中的讀取結束，所以不能等卸載完成才關閉連線，否則互相等待。
func unmountThenClose(mount string, closeConnections func()) {
	command := exec.Command("/sbin/umount", "-f", mount)
	if command.Start() != nil {
		closeConnections()
		return
	}
	finished := make(chan struct{})
	go func() { defer close(finished); _ = command.Wait() }()
	for deadline := time.Now().Add(2 * time.Second); mountListed(mount) && time.Now().Before(deadline); {
		select {
		case <-finished:
		case <-time.After(2 * time.Millisecond):
			continue
		}
		break
	}
	closeConnections()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
	}
}

// 核心一開始卸載，掛載點就不再列出。目錄名稱是隨機產生的，只比對名稱可避開 /var 的符號連結。
func mountListed(mount string) bool {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return false
	}
	list := make([]unix.Statfs_t, n+8)
	if n, err = unix.Getfsstat(list, unix.MNT_NOWAIT); err != nil {
		return false
	}
	for i := range list[:n] {
		if path.Base(unix.ByteSliceToString(list[i].Mntonname[:])) == path.Base(mount) {
			return true
		}
	}
	return false
}

type davResourceType struct {
	Collection *struct{} `xml:"D:collection,omitempty"`
}
type davProperties struct {
	Name     string          `xml:"D:displayname"`
	Type     davResourceType `xml:"D:resourcetype"`
	Size     int64           `xml:"D:getcontentlength"`
	Modified string          `xml:"D:getlastmodified"`
	ETag     string          `xml:"D:getetag"`
}
type davPropStat struct {
	Prop   davProperties `xml:"D:prop"`
	Status string        `xml:"D:status"`
}
type davResponse struct {
	Href string      `xml:"D:href"`
	Stat davPropStat `xml:"D:propstat"`
}
type davResponses struct {
	XMLName   xml.Name      `xml:"D:multistatus"`
	NS        string        `xml:"xmlns:D,attr"`
	Responses []davResponse `xml:"D:response"`
}

// mountOffer 掛載清單供 Finder 讀取，傳回掛載點與釋放函式；不碰剪貼簿。
func mountOffer(o *pullOffer, open func(index int) io.ReadSeeker) (_ string, _ func(), err error) {
	permissionError := errors.New("無法存取檔案貼上所需的網路卷宗；請在「系統設定 → 隱私權與安全性 → 檔案與檔案夾」允許 YourDesk 存取網路卷宗，然後重新複製檔案")
	if o.s.pull.permissionDeniedOffer == o.id {
		return "", nil, permissionError
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	mount, err := os.MkdirTemp("", mountPrefix)
	if err != nil {
		listener.Close()
		return "", nil, err
	}
	prefix := "/" + pullID() + "/"
	created := time.Now().UTC().Truncate(time.Second)
	entries := map[string]int{}
	for i, e := range o.entries {
		entries[e.Name] = i
	}
	var release func()
	// 每份清單每種方法只記錄一次，避免 Finder 中繼資料輪詢造成日誌洪水。
	var observedMethods atomic.Uint32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, prefix), "/")
		index, exists := entries[name]
		isRoot := name == ""
		if !isRoot && !exists {
			http.NotFound(w, r)
			return
		}
		e := pullEntry{Directory: true}
		if !isRoot {
			e = o.entries[index]
		}
		if authlog.IsEnabled() {
			bit := map[string]uint32{"OPTIONS": 1, "PROPFIND": 2, "HEAD": 4, "GET": 8}[r.Method]
			if bit != 0 && observedMethods.Or(bit)&bit == 0 {
				traceClipboard("mac-dav-request", o.id, map[string]any{"method": r.Method, "root": isRoot, "directory": e.Directory, "range": r.Header.Get("Range") != ""})
			}
		}
		w.Header().Set("DAV", "1")
		w.Header().Set("Allow", "OPTIONS, PROPFIND, HEAD, GET")
		switch r.Method {
		case "OPTIONS":
			w.WriteHeader(http.StatusOK)
		case "PROPFIND":
			depth := r.Header.Get("Depth")
			if depth != "0" && depth != "1" {
				http.Error(w, "僅支援有限深度", http.StatusForbidden)
				return
			}
			result := davResponses{NS: "DAV:"}
			appendEntry := func(n string, v pullEntry) {
				u := url.URL{Path: prefix + n}
				if v.Directory && !strings.HasSuffix(u.Path, "/") {
					u.Path += "/"
				}
				p := davProperties{Name: path.Base(n), Size: v.Size, Modified: created.Format(http.TimeFormat), ETag: strconv.Quote(o.id + "-" + n)}
				if v.Directory {
					p.Type.Collection = &struct{}{}
				}
				result.Responses = append(result.Responses, davResponse{Href: u.EscapedPath(), Stat: davPropStat{Prop: p, Status: "HTTP/1.1 200 OK"}})
			}
			appendEntry(name, e)
			if depth == "1" && e.Directory {
				for _, v := range o.entries {
					parent := path.Dir(v.Name)
					if parent == "." {
						parent = ""
					}
					if parent == name {
						appendEntry(v.Name, v)
					}
				}
			}
			data, err := xml.Marshal(result)
			if err != nil {
				http.Error(w, "XML error", 500)
				return
			}
			w.Header().Set("Content-Type", "application/xml; charset=utf-8")
			w.WriteHeader(207)
			_, _ = w.Write(append([]byte(xml.Header), data...))
		case "GET", "HEAD":
			if e.Directory {
				http.Error(w, "directory", http.StatusMethodNotAllowed)
				return
			}
			// 預先提供型態，HEAD／中繼資料查詢不嗅探內容、不啟動傳輸。
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("ETag", strconv.Quote(o.id+"-"+name))
			if refuseRange(w, r, e.Size) {
				return
			}
			serveDAVFile(w, r, path.Base(name), created, open(index), func() { release() })
		default:
			http.Error(w, "唯讀", http.StatusForbidden)
		}
	})
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
	// 讀取失敗與工作階段結束都會呼叫；後到者等先到者完成卸載後才返回。
	release = sync.OnceFunc(func() {
		traceClipboard("mac-mount-closed", o.id, nil)
		unmountThenClose(mount, func() { _ = server.Close() })
		_ = os.Remove(mount)
		pullMounts.Lock()
		delete(pullMounts.roots, mount)
		pullMounts.Unlock()
	})
	pullMounts.Lock()
	pullMounts.roots[mount] = release
	pullMounts.Unlock()
	go func() { _ = server.Serve(listener) }()
	defer func() {
		if err != nil {
			release()
		}
	}()
	ctx, cancel := context.WithTimeout(o.s.clipCtx, 20*time.Second)
	defer cancel()
	started := time.Now()
	traceClipboard("mac-mount-start", o.id, nil)
	output, err := exec.CommandContext(ctx, "/sbin/mount_webdav", "-S", "-o", "rdonly,nobrowse", "-v", "YourDesk", "http://"+listener.Addr().String()+prefix, mount).CombinedOutput()
	traceClipboard("mac-mount-finished", o.id, map[string]any{"success": err == nil, "elapsedMS": time.Since(started).Milliseconds(), "errorClass": authlog.ErrorClass(err)})
	if err != nil {
		return "", nil, fmt.Errorf("無法建立 Finder 延遲貼上掛載：%w：%s", err, strings.TrimSpace(string(output)))
	}
	// 掛載成功不代表本 App 已獲准存取網路卷宗。先實際列舉目錄，讓
	// macOS 在需要時要求授權；只讀取清單，不預先下載遠端檔案內容。
	// 若未取得授權，pboard 可能拒收 file URL，但 writeObjects 仍回報成功。
	traceClipboard("mac-mount-access-start", o.id, nil)
	_, err = os.ReadDir(mount)
	traceClipboard("mac-mount-access-finished", o.id, map[string]any{"success": err == nil, "permissionDenied": errors.Is(err, os.ErrPermission)})
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			o.s.pull.permissionDeniedOffer = o.id
			return "", nil, permissionError
		}
		return "", nil, fmt.Errorf("無法讀取 Finder 貼上掛載：%w", err)
	}
	return mount, release, nil
}

func nativePublishOffer(o *pullOffer) error {
	mount, release, err := mountOffer(o, func(index int) io.ReadSeeker { return &davReader{offer: o, index: index} })
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			release()
		}
	}()
	var roots []string
	for _, e := range o.entries {
		if path.Dir(e.Name) == "." {
			roots = append(roots, filepath.Join(mount, e.Name))
		}
	}
	if nativeRevision() != o.revision {
		traceClipboard("offer-rejected", o.id, map[string]any{"reason": "clipboard-changed-during-mount"})
		return fmt.Errorf("掛載期間本機已複製新內容，不覆寫剪貼簿")
	}
	if err = writeContent(content{Kind: "files", Paths: roots}); err != nil {
		traceClipboard("mac-pasteboard-write", o.id, map[string]any{"success": false, "roots": len(roots)})
		return err
	}
	traceClipboard("mac-pasteboard-write", o.id, map[string]any{"success": true, "roots": len(roots)})
	traceNativeFileClipboard(o.id, len(roots))
	o.s.pull.Lock()
	o.s.pull.cleanup = append(o.s.pull.cleanup, pullLease{offer: o, close: release})
	o.s.pull.Unlock()
	ok = true
	return nil
}
