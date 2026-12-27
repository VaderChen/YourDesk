// Package remotedata 提供已授權 P2P 工作階段的檔案查詢與受限輸出。
package remotedata

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"yourdesk/internal/p2p"
	"yourdesk/internal/useraccess"
)

type Search struct {
	Path    string `json:"path,omitempty"`
	Query   string `json:"query,omitempty"`
	Content string `json:"content,omitempty"`
	Limit   int    `json:"limit,omitempty"`
	Depth   int    `json:"depth,omitempty"`
}
type Read struct {
	Path   string `json:"path"`
	Offset int64  `json:"offset,omitempty"`
	Length int    `json:"length,omitempty"`
}
type Shell struct {
	Command   string `json:"command"`
	Directory string `json:"directory,omitempty"`
	TimeoutMS int    `json:"timeoutMs,omitempty"`
}
type Entry struct {
	Path      string `json:"path"`
	Directory bool   `json:"directory"`
	Size      int64  `json:"size"`
	Modified  string `json:"modified"`
}

func decode(raw json.RawMessage, target any) error {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("參數包含多餘資料")
	}
	return nil
}

// root、Windows 服務帳號或非互動工作階段不註冊檔案或 Shell 能力。
func Register(peer *p2p.Peer, authorized func() bool) {
	if !useraccess.Allowed() {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return
	}
	register := func(name string, handler func(context.Context, json.RawMessage) (any, error)) {
		_ = peer.RegisterCommandParams(name, func(ctx context.Context, raw json.RawMessage) (any, error) {
			if !useraccess.Allowed() {
				return nil, errors.New("目前執行身分不允許遠端檔案或 Shell 操作")
			}
			if !authorized() || ctx.Err() != nil {
				return nil, errors.New("遠端工作階段不可用")
			}
			return handler(ctx, raw)
		})
	}
	register("files.roots", func(ctx context.Context, raw json.RawMessage) (any, error) {
		var in struct{}
		if err := decode(raw, &in); err != nil {
			return nil, err
		}
		return map[string]any{"roots": []string{home}, "readOnly": true, "maxReadBytes": readLimit, "maxSearchEntries": 20}, nil
	})
	register("files.search", func(ctx context.Context, raw json.RawMessage) (any, error) {
		var in Search
		if err := decode(raw, &in); err != nil {
			return nil, err
		}
		return search(ctx, home, in)
	})
	register("files.read", func(ctx context.Context, raw json.RawMessage) (any, error) {
		var in Read
		if err := decode(raw, &in); err != nil {
			return nil, err
		}
		return read(ctx, home, in)
	})
	register("shell.run", func(ctx context.Context, raw json.RawMessage) (any, error) {
		var in Shell
		if err := decode(raw, &in); err != nil {
			return nil, err
		}
		if strings.TrimSpace(in.Command) == "" || len(in.Command) > 4096 || strings.ContainsRune(in.Command, 0) {
			return nil, errors.New("Shell 指令無效或過長")
		}
		if in.TimeoutMS == 0 {
			in.TimeoutMS = 3000
		}
		if in.TimeoutMS < 100 || in.TimeoutMS > 3000 {
			return nil, errors.New("執行期限須為 100～3000 毫秒")
		}
		if in.Directory == "" {
			in.Directory = home
		}
		if !filepath.IsAbs(in.Directory) || strings.ContainsRune(in.Directory, 0) {
			return nil, errors.New("工作目錄須為遠端絕對路徑")
		}
		run, cancel := context.WithTimeout(ctx, time.Duration(in.TimeoutMS)*time.Millisecond)
		defer cancel()
		return runShell(run, in)
	})
}
func relative(home, path string) (string, error) {
	if path == "" {
		return ".", nil
	}
	if strings.ContainsRune(path, 0) || len(path) > 2048 {
		return "", errors.New("路徑無效或過長")
	}
	if filepath.IsAbs(path) {
		r, err := filepath.Rel(home, path)
		if err != nil {
			return "", err
		}
		path = r
	}
	path = filepath.Clean(path)
	if !filepath.IsLocal(path) {
		return "", errors.New("路徑必須位於遠端使用者家目錄內")
	}
	return path, nil
}
func read(ctx context.Context, home string, in Read) (any, error) {
	if in.Offset < 0 || in.Offset > 1<<53 {
		return nil, errors.New("讀取位移無效")
	}
	if in.Length == 0 {
		in.Length = readLimit
	}
	if in.Length < 1 || in.Length > readLimit {
		return nil, fmt.Errorf("每次最多讀取 %d bytes", readLimit)
	}
	name, err := relative(home, in.Path)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("僅能讀取一般檔案，不接受連結或特殊裝置")
	}
	f, err := openRegular(root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	info, err = f.Stat()
	if err != nil {
		return nil, err
	}
	data := make([]byte, in.Length)
	n, err := f.ReadAt(data, in.Offset)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	data = data[:n]
	// 固定 Base64，避免 UTF-8 分塊邊界或 JSON 跳脫膨脹造成內容遺失。
	return map[string]any{"path": filepath.Join(home, name), "offset": in.Offset, "nextOffset": in.Offset + int64(n), "bytes": n, "size": info.Size(), "modified": info.ModTime().UTC().Format(time.RFC3339Nano), "eof": in.Offset+int64(n) >= info.Size(), "encoding": "base64", "data": base64.StdEncoding.EncodeToString(data), "utf8": utf8.Valid(data)}, nil
}
func search(ctx context.Context, home string, in Search) (any, error) {
	if len(in.Query) > 256 || len(in.Content) > 256 {
		return nil, errors.New("搜尋字串過長")
	}
	if in.Limit == 0 {
		in.Limit = 20
	}
	if in.Depth == 0 {
		in.Depth = 4
	}
	if in.Limit < 1 || in.Limit > 20 || in.Depth < 1 || in.Depth > 8 {
		return nil, errors.New("結果上限 1～20，搜尋深度 1～8")
	}
	name, err := relative(home, in.Path)
	if err != nil {
		return nil, err
	}
	select {
	case searchSlots <- struct{}{}:
	default:
		return nil, errors.New("先前的搜尋仍在等待遠端檔案系統回應，請稍後再試")
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		<-searchSlots
		return nil, err
	}
	s := &searcher{root: root, home: home, in: in, query: strings.ToLower(in.Query), content: []byte(in.Content), entries: []Entry{}}
	limited, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	// 開啟資料夾可能停住，例如 macOS 正在等待使用者允許存取；期限到時先回傳已找到的結果。
	done := make(chan error, 1)
	go func() {
		defer func() { root.Close(); <-searchSlots }()
		done <- s.run(limited, name)
	}()
	select {
	case err = <-done:
	case <-limited.Done():
		s.note(false, true)
	}
	if e := ctx.Err(); e != nil {
		err = e
	}
	return s.result(err)
}

const (
	searchResponse = 11000
	// Base64 後為 12 KiB；加上最長的路徑仍在 16 KiB 的回覆上限內。
	readLimit = 9 << 10
)

var (
	searchTimeout = 2500 * time.Millisecond
	searchVisits  = 50000
	// 停住的搜尋會留在背景直到系統回應；限制數量，重試時不會持續累積。
	searchSlots         = make(chan struct{}, 4)
	openSearchDirectory = openDirectory
)

// searcher 逐層搜尋：淺層的項目先看，單一龐大的資料夾不會用完額度而遺漏其他位置。
type searcher struct {
	root      *os.Root
	home      string
	in        Search
	query     string
	content   []byte
	buffer    []byte // One request owns the scratch space across the entire walk.
	mu        sync.Mutex
	entries   []Entry
	size      int
	visited   int
	skipped   int
	truncated bool
}

func (s *searcher) result(err error) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil && len(s.entries) == 0 {
		return nil, err
	}
	return map[string]any{"entries": slices.Clone(s.entries), "visited": s.visited, "skipped": s.skipped, "truncated": s.truncated, "contentBytesPerFile": 65536}, nil
}

func (s *searcher) note(skipped, truncated bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if skipped {
		s.skipped++
	}
	s.truncated = s.truncated || truncated
}

func (s *searcher) run(ctx context.Context, start string) error {
	level := []string{start}
	for depth := 1; len(level) > 0; depth++ {
		var next []string
		for _, dir := range level {
			children, more, err := s.directory(ctx, dir)
			if err != nil {
				if depth == 1 {
					return err
				}
				s.note(true, false)
			}
			if !more {
				s.note(false, true)
				return nil
			}
			next = append(next, children...)
		}
		if depth == s.in.Depth && len(next) > 0 {
			s.note(false, true)
			return nil
		}
		level = next
	}
	return nil
}

// directory 比對一個資料夾並回傳其子資料夾；more 為 false 表示已達期限、額度或筆數上限。
func (s *searcher) directory(ctx context.Context, dir string) (children []string, more bool, err error) {
	if ctx.Err() != nil {
		return nil, false, nil
	}
	info, err := s.root.Lstat(dir)
	if err != nil {
		return nil, true, err
	}
	if !info.IsDir() {
		return nil, true, errors.New("搜尋路徑不是一般目錄")
	}
	f, err := openSearchDirectory(s.root, dir)
	if err != nil {
		return nil, true, err
	}
	defer f.Close()
	for {
		items, readErr := f.ReadDir(256)
		for _, item := range items {
			if ctx.Err() != nil || !s.visit() {
				return children, false, nil
			}
			if item.Type()&os.ModeSymlink != 0 {
				s.note(true, false)
				continue
			}
			path := filepath.Join(dir, item.Name())
			if item.IsDir() {
				children = append(children, path)
			}
			if strings.Contains(strings.ToLower(item.Name()), s.query) && !s.match(path, item) {
				return children, false, nil
			}
		}
		if readErr == io.EOF {
			return children, true, nil
		}
		if readErr != nil {
			return children, true, readErr
		}
	}
}

func (s *searcher) visit() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.visited >= searchVisits || len(s.entries) >= s.in.Limit {
		return false
	}
	s.visited++
	return true
}

// match 處理檔名相符的項目；回傳 false 表示回應已滿。只有這些項目需要查詢檔案資訊。
func (s *searcher) match(path string, item os.DirEntry) bool {
	info, err := item.Info()
	if err != nil {
		s.note(true, false)
		return true
	}
	if s.in.Content != "" && !s.contains(path, info) {
		return true
	}
	entry := Entry{filepath.Join(s.home, path), info.IsDir(), info.Size(), info.ModTime().UTC().Format(time.RFC3339Nano)}
	b, _ := json.Marshal(entry)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.size+len(b) > searchResponse {
		return false
	}
	s.size += len(b) + 1
	s.entries = append(s.entries, entry)
	return true
}

func (s *searcher) contains(path string, info os.FileInfo) bool {
	if !info.Mode().IsRegular() {
		return false
	}
	file, err := openRegular(s.root, path)
	if err != nil {
		s.note(true, false)
		return false
	}
	defer file.Close()
	if info.Size() > 65536 {
		s.note(false, true)
	}
	s.buffer, err = readSearchContent(file, s.buffer, info.Size())
	return err == nil && utf8.Valid(s.buffer) && !bytes.ContainsRune(s.buffer, 0) && bytes.Contains(s.buffer, s.content)
}

// The size is only an allocation hint: a file may grow after Stat. Read at most
// 64 KiB, retaining capacity for the next file but never searching stale bytes.
func readSearchContent(file io.Reader, buffer []byte, sizeHint int64) ([]byte, error) {
	if cap(buffer) == 0 {
		size := int(min(max(sizeHint, 0), 65535)) + 1
		buffer = make([]byte, max(512, size))
	}
	buffer = buffer[:cap(buffer)]
	n := 0
	for {
		read, err := io.ReadFull(file, buffer[n:])
		n += read
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return buffer[:n], nil
		}
		if err != nil || n == 65536 {
			return buffer[:n], err
		}
		grown := make([]byte, min(65536, len(buffer)*2))
		copy(grown, buffer[:n])
		buffer = grown
	}
}
