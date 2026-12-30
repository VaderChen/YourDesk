package filetransfer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

const maxReceipts = 64

var errUploadQuota = errors.New("此主機最多保留 4 個上傳，總大小上限 2 GiB；請取消或完成既有傳輸")

// A hub is process-local only. Tokens/offsets are never saved to disk. Production
// peers share one bounded hub; tests inject isolated hubs and temporary homes.
type transferHub struct {
	mu          sync.Mutex
	uploads     map[string]*upload
	receipts    map[string]*receipt
	reserved    int64
	now         func() time.Time
	maintenance sync.Once
	// Commands hold mu through decoding and the synchronous file write. The
	// two extra bytes accommodate unpadded input before enforcing maxBlock.
	writeBuffer [maxBlock + 2]byte
}

type transferIdentity struct {
	filesystem bool
	owner      *session
	home       os.FileInfo
	path       string
	size       int64
	tokenHash  [sha256.Size]byte
}

type upload struct {
	transferIdentity
	parent     *os.Root
	file       *os.File
	stageInfo  os.FileInfo
	temp, name string
	offset     int64
	touched    time.Time
	detached   time.Time     // 擁有者斷線的時間；續接後歸零。
	changed    chan struct{} // 有提前抵達的區塊等待時才建立；受 hub.mu 保護。
}

// wake 在寫入位置、擁有者或存續狀態改變後喚醒等待中的區塊，由它們重新檢查。
func (u *upload) wake() {
	if u.changed != nil {
		close(u.changed)
		u.changed = nil
	}
}

type receipt struct {
	transferIdentity
	info      os.FileInfo
	completed time.Time
}

var processHub = newTransferHub()

func newTransferHub() *transferHub {
	return &transferHub{uploads: make(map[string]*upload), receipts: make(map[string]*receipt), now: time.Now}
}

func (h *transferHub) startMaintenance() {
	h.maintenance.Do(func() {
		go func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				h.mu.Lock()
				h.expireLocked()
				h.mu.Unlock()
			}
		}()
	})
}

func (s *session) begin(raw json.RawMessage) (any, error) {
	var in struct {
		Path  string `json:"path"`
		Size  int64  `json:"size"`
		Token string `json:"token,omitempty"`
	}
	if err := decode(raw, &in); err != nil {
		return nil, err
	}
	name, err := relative(in.Path)
	if err != nil {
		return nil, err
	}
	if in.Token != "" && !validResumeToken(in.Token) {
		return nil, errors.New("續傳憑證必須是 64 位小寫十六進位字串")
	}
	token := in.Token
	if token == "" {
		var entropy [32]byte
		if _, err = rand.Read(entropy[:]); err != nil {
			return nil, errors.New("無法建立傳輸識別碼")
		}
		token = hex.EncodeToString(entropy[:])
	}
	id := token[:32]
	if s.uploads[id] != nil || s.receipts[id] != nil {
		resumeRaw, _ := json.Marshal(map[string]any{"id": id, "token": token, "path": name, "size": in.Size})
		out, err := s.resume(resumeRaw)
		if err != nil {
			return nil, err
		}
		result := out.(map[string]any)
		result["id"], result["resumeToken"] = id, token
		return result, nil
	}
	if in.Size < 0 || in.Size > MaxFileSize {
		return nil, errUploadQuota
	}
	if !s.fits(in.Size) && !s.reclaimable(in.Size) {
		return nil, errUploadQuota
	}
	r, base, err := s.parent(name)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			r.Close()
		}
	}()
	if _, err = r.Lstat(base); !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("目的檔案已存在或無法存取；不會覆寫")
	}
	if err = EnsureSpace(r, in.Size); err != nil {
		return nil, err
	}
	// 確認目的地可用後才回收，避免註定失敗的要求犧牲其他上傳。
	if !s.reclaim(in.Size) {
		return nil, errUploadQuota
	}
	temp := tempPrefix + id + ".part"
	f, err := r.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	// Retain inode identity independently of the writable handle so even a
	// later handle failure can be cancelled. A transient Stat error is retried
	// during cleanup, without discarding the stage or its reservation.
	stageInfo, _ := f.Stat()
	s.uploads[id] = &upload{transferIdentity: transferIdentity{filesystem: s.filesystem != nil, owner: s, home: s.homeInfo, path: name, size: in.Size, tokenHash: sha256.Sum256([]byte(token))}, parent: r, file: f, stageInfo: stageInfo, temp: temp, name: base, touched: s.now()}
	s.reserved += in.Size
	keep = true
	return map[string]any{"id": id, "resumeToken": token, "state": "uploading", "nextOffset": int64(0), "window": chunkWindow, "block": s.block()}, nil
}

func validResumeToken(token string) bool {
	if len(token) != 64 {
		return false
	}
	for _, c := range token {
		if !(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func ownerLive(s *session) bool { return s != nil && !s.closed && (s.alive == nil || s.alive()) }

func (s *session) resume(raw json.RawMessage) (any, error) {
	var in struct {
		ID    string `json:"id"`
		Token string `json:"token"`
		Path  string `json:"path"`
		Size  int64  `json:"size"`
	}
	if err := decode(raw, &in); err != nil {
		return nil, err
	}
	name, err := relative(in.Path)
	if err != nil {
		return nil, err
	}
	if len(in.ID) != 32 || !validResumeToken(in.Token) || in.ID != in.Token[:32] || name == "." || in.Size < 0 || in.Size > MaxFileSize {
		return nil, errors.New("續傳憑證或參數無效")
	}
	u := s.uploads[in.ID]
	c := s.receipts[in.ID]
	var identity *transferIdentity
	if u != nil {
		identity = &u.transferIdentity
	} else if c != nil {
		identity = &c.transferIdentity
	}
	hash := sha256.Sum256([]byte(in.Token))
	if identity == nil || identity.filesystem != (s.filesystem != nil) || subtle.ConstantTimeCompare(identity.tokenHash[:], hash[:]) != 1 || identity.path != name || identity.size != in.Size || !os.SameFile(identity.home, s.homeInfo) {
		return nil, errors.New("續傳憑證不符、已逾時或主機已重新啟動")
	}
	if identity.owner != s && ownerLive(identity.owner) {
		return nil, errors.New("此傳輸仍由另一個已連線工作階段使用")
	}
	parent, base, err := s.parent(name)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if c != nil {
		info, err := parent.Lstat(base)
		if err != nil {
			return nil, err
		}
		if !sameVersion(info, c.info) {
			return nil, errors.New("已完成檔案後來已變更，無法確認續傳狀態")
		}
		c.owner = s
		return map[string]any{"state": "complete", "nextOffset": c.size}, nil
	}
	wantParent, err := u.parent.Stat(".")
	if err != nil {
		return nil, err
	}
	currentParent, err := parent.Stat(".")
	if err != nil {
		return nil, err
	}
	staged, err := u.file.Stat()
	if err != nil {
		return nil, err
	}
	current, err := u.parent.Lstat(u.temp)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(wantParent, currentParent) || !current.Mode().IsRegular() || !os.SameFile(current, staged) || staged.Size() != u.offset {
		return nil, errors.New("暫存檔案或目的目錄已變更，請取消後重新上傳")
	}
	if _, err = parent.Lstat(base); !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("目的檔案已存在或無法存取；不會覆寫")
	}
	u.owner = s
	u.touched = s.now()
	u.detached = time.Time{}
	return map[string]any{"state": "uploading", "nextOffset": u.offset, "window": chunkWindow, "block": s.block()}, nil
}

// awaitTurn 等待較早的區塊寫入。同時送出的區塊由不同 goroutine 處理，抵達順序不等於執行順序。
// 呼叫時持有 hub.mu，等待期間釋放；返回後須以回傳的 upload 為準。
func (s *session) awaitTurn(ctx context.Context, id string, offset int64) (*upload, error) {
	for {
		u := s.uploads[id]
		if u == nil || u.owner != s {
			return nil, errors.New("傳輸不存在、未續接或已逾時")
		}
		if offset <= u.offset || offset-u.offset > chunkWindow*int64(s.block()) {
			return u, nil
		}
		if u.changed == nil {
			u.changed = make(chan struct{})
		}
		changed := u.changed
		s.mu.Unlock()
		var err error
		select {
		case <-changed:
		case <-ctx.Done():
			err = ctx.Err()
		}
		s.mu.Lock()
		if err != nil {
			return nil, err
		}
		if s.closed || !s.allowed() {
			return nil, errors.New("目前工作階段不允許檔案傳輸")
		}
	}
}

func (s *session) write(ctx context.Context, raw json.RawMessage, data []byte) (any, error) {
	var in struct {
		ID     string `json:"id"`
		Offset int64  `json:"offset"`
		Data   string `json:"data"`
		Wait   bool   `json:"wait,omitempty"` // 依 window 提前送出的區塊；未指定時位移不連續立即失敗。
	}
	if err := decode(raw, &in); err != nil {
		return nil, err
	}
	if len(in.ID) != 32 || len(in.Data) > base64.StdEncoding.EncodedLen(maxBlock) || (len(data) != 0 && in.Data != "") {
		return nil, errors.New("傳輸資料無效或過大")
	}
	u := s.uploads[in.ID]
	if u == nil || u.owner != s {
		return nil, errors.New("傳輸不存在、未續接或已逾時")
	}
	if in.Wait {
		var err error
		if u, err = s.awaitTurn(ctx, in.ID, in.Offset); err != nil {
			return nil, err
		}
	}
	if len(data) == 0 {
		n, err := base64.StdEncoding.Strict().Decode(s.writeBuffer[:], []byte(in.Data))
		if err != nil {
			return nil, errors.New("傳輸資料或連續位移無效")
		}
		data = s.writeBuffer[:n]
	}
	n := len(data)
	if n < 1 || n > s.block() || in.Offset != u.offset || int64(n) > u.size-u.offset {
		return nil, errors.New("傳輸資料或連續位移無效")
	}
	written, err := u.file.Write(data)
	if err != nil || written != n {
		if cleanupErr := s.removeUpload(in.ID); cleanupErr != nil {
			return nil, errors.New("寫入失敗，暫存尚未清理；請重試取消此上傳")
		}
		if NoSpace(err) {
			return nil, ErrNoSpace
		}
		return nil, errors.New("寫入失敗，已取消此上傳")
	}
	u.offset += int64(written)
	u.touched = s.now()
	u.wake()
	return map[string]int64{"nextOffset": u.offset}, nil
}

func (s *session) finish(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	if method == "cancel" {
		return s.cancel(raw)
	}
	var in struct {
		ID string `json:"id"`
	}
	if err := decode(raw, &in); err != nil {
		return nil, err
	}
	if len(in.ID) != 32 {
		return nil, errors.New("傳輸識別碼無效")
	}
	u, c := s.uploads[in.ID], s.receipts[in.ID]
	if (u != nil && u.owner != s) || (c != nil && c.owner != s) {
		return nil, errors.New("請先以續傳憑證續接此傳輸")
	}
	if c != nil {
		return map[string]bool{"ok": true}, nil
	}
	if u == nil {
		return nil, errors.New("傳輸不存在或已逾時")
	}
	if u.offset != u.size {
		return nil, errors.New("檔案尚未完整傳入")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := u.file.Sync(); err != nil {
		return nil, err
	}
	info, err := u.file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() != u.size {
		return nil, errors.New("暫存檔案大小已變更")
	}
	// A retained parent handle may outlive a local rename. Never silently
	// commit into its new location when the originally requested path changed.
	currentParent, _, err := s.parent(u.path)
	if err != nil {
		return nil, err
	}
	expectedParent, err := u.parent.Stat(".")
	presentParent, presentErr := currentParent.Stat(".")
	currentParent.Close()
	if err != nil || presentErr != nil || !os.SameFile(expectedParent, presentParent) {
		return nil, errors.New("目的目錄已移動或替換，請取消後重新上傳")
	}
	if err = commitNoReplace(u.parent, u.temp, u.name, info); err != nil {
		return nil, err
	}
	// Windows finalizes the last-write timestamp when write handles close.
	// Capture the committed receipt afterwards, not from the still-open stage.
	u.file.Close()
	receiptInfo := info
	if finalInfo, finalErr := u.parent.Lstat(u.name); finalErr == nil && finalInfo.Mode().IsRegular() && os.SameFile(info, finalInfo) && finalInfo.Size() == u.size {
		receiptInfo = finalInfo
	}
	for len(s.receipts) >= maxReceipts {
		var oldest string
		for id, item := range s.receipts {
			if oldest == "" || item.completed.Before(s.receipts[oldest].completed) {
				oldest = id
			}
		}
		delete(s.receipts, oldest)
	}
	s.receipts[in.ID] = &receipt{transferIdentity: u.transferIdentity, info: receiptInfo, completed: s.now()}
	s.releaseCommittedUpload(in.ID, info)
	return map[string]bool{"ok": true}, nil
}

func (h *transferHub) removeUpload(id string) error {
	u := h.uploads[id]
	if u == nil {
		return nil
	}
	owned := u.stageInfo
	if owned == nil {
		var err error
		owned, err = u.file.Stat()
		if err != nil {
			return err
		}
		u.stageInfo = owned
	}
	// The reservation owns the staged inode, never an external replacement
	// symlink, directory, or unrelated regular file under the same name.
	current, err := u.parent.Lstat(u.temp)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && owned.Mode().IsRegular() && current.Mode().IsRegular() && os.SameFile(owned, current) {
		// Keep the handle and reservation until removal is confirmed, allowing
		// cancel/expiry to retry a temporary filesystem failure. os.Root stages
		// are opened with delete sharing on Windows as well.
		if err := u.parent.Remove(u.temp); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	h.releaseUpload(id)
	return nil
}

// A successful commit already has a receipt. The hard-link fallback on other
// platforms may leave a staging name, but must not become an active upload
// again when best-effort unlinking fails after the file has been committed.
func (h *transferHub) releaseCommittedUpload(id string, owned os.FileInfo) {
	u := h.uploads[id]
	if u == nil {
		return
	}
	// A staging name left by the hard-link fallback still requires ownership
	// verification before unlinking; a local replacement must be preserved.
	current, currentErr := u.parent.Lstat(u.temp)
	u.file.Close()
	if owned != nil && currentErr == nil && owned.Mode().IsRegular() && current.Mode().IsRegular() && os.SameFile(owned, current) {
		_ = u.parent.Remove(u.temp)
	}
	h.releaseUpload(id)
}

// releaseUpload only relinquishes handles and quota; cancellation calls it
// after confirming the owned staging name is gone or has been replaced.
func (h *transferHub) releaseUpload(id string) {
	u := h.uploads[id]
	if u == nil {
		return
	}
	u.file.Close()
	u.parent.Close()
	h.reserved -= u.size
	delete(h.uploads, id)
	u.wake()
}

func (h *transferHub) fits(size int64) bool {
	return size <= MaxFileSize-h.reserved && len(h.uploads) < maxUploads
}

// abandoned 列出斷線過久、可讓出額度的上傳，由最早斷線的開始。
func (h *transferHub) abandoned() []string {
	var ids []string
	for id, u := range h.uploads {
		if !ownerLive(u.owner) && !u.detached.IsZero() && h.now().Sub(u.detached) >= uploadAbandoned {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b string) int { return h.uploads[a].detached.Compare(h.uploads[b].detached) })
	return ids
}

// reclaimable 回報全部讓出後是否放得下；放不下時不應回收任何一個。
func (h *transferHub) reclaimable(size int64) bool {
	ids, free := h.abandoned(), MaxFileSize-h.reserved
	for _, id := range ids {
		free += h.uploads[id].size
	}
	return size <= free && len(h.uploads)-len(ids) < maxUploads
}

// reclaim 逐一回收到放得下為止。無法刪除的暫存檔保留額度供日後重試，改試下一個。
func (h *transferHub) reclaim(size int64) bool {
	if h.fits(size) {
		return true
	}
	for _, id := range h.abandoned() {
		if h.removeUpload(id) == nil && h.fits(size) {
			return true
		}
	}
	return false
}

func (h *transferHub) expireLocked() {
	for id, u := range h.uploads {
		if h.now().Sub(u.touched) >= uploadIdle {
			h.removeUpload(id)
		}
	}
	for id, c := range h.receipts {
		if h.now().Sub(c.completed) >= uploadIdle {
			delete(h.receipts, id)
		}
	}
}

func (s *session) cancelAllLocked() {
	for id, u := range s.uploads {
		if u.owner == s {
			s.removeUpload(id)
		}
	}
	for id, c := range s.receipts {
		if c.owner == s {
			delete(s.receipts, id)
		}
	}
}

// detach preserves only bounded in-memory metadata and private staged files.
// A new authorized peer must prove token possession before it can write/cancel.
func (s *session) detach() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	for _, u := range s.uploads {
		if u.owner == s {
			u.owner = nil
			u.detached = s.now()
			u.wake()
		}
	}
	for _, c := range s.receipts {
		if c.owner == s {
			c.owner = nil
		}
	}
	s.closeSources()
	s.root.Close()
}

// close cancels this session's owned work (used for explicit local teardown in
// tests). Peer disconnect uses detach, not this destructive variant.
func (s *session) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	s.cancelAllLocked()
	s.closeSources()
	s.root.Close()
}

// DiscardUploads 供 Host 結束前呼叫：續傳憑證只存在記憶體，程序結束後暫存檔已無法續傳。
func DiscardUploads() { processHub.close() }

func (h *transferHub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id := range h.uploads {
		h.removeUpload(id)
	}
	clear(h.receipts)
}

func sameVersion(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Mode().Type() == b.Mode().Type() && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (s *session) conflictsWithUpload(name string, directory bool) bool {
	for _, u := range s.uploads {
		if u.filesystem != (s.filesystem != nil) || !os.SameFile(u.home, s.homeInfo) {
			continue
		}
		// Actual protected staging names are checked again during traversal; this
		// conservative lexical check also covers common case-insensitive aliases.
		for current := u.path; current != "."; current = path.Dir(current) {
			if strings.EqualFold(current, name) {
				return true
			}
			if !directory {
				break
			}
		}
	}
	return false
}
