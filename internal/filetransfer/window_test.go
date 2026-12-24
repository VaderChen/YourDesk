package filetransfer

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func earlyWrite(ctx context.Context, s *session, id string, offset int, data []byte) <-chan error {
	raw, _ := json.Marshal(map[string]any{"id": id, "offset": offset, "data": base64.StdEncoding.EncodeToString(data), "wait": true})
	done := make(chan error, 1)
	go func() { _, err := s.command(ctx, "write", raw); done <- err }()
	return done
}

// waitQueued 等到提前抵達的區塊確實在等待，避免測試只驗證到依序抵達的情況。
func waitQueued(t *testing.T, s *session, id string) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(time.Millisecond) {
		s.mu.Lock()
		u := s.uploads[id]
		queued := u != nil && u.changed != nil
		s.mu.Unlock()
		if queued {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("區塊沒有等待")
		}
	}
}

func awaitWrite(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("寫入沒有返回")
		return nil
	}
}

func TestEarlyBlocksAreWrittenInOrder(t *testing.T) {
	s, home := testSession(t)
	data := make([]byte, 6*ChunkSize+123)
	for i := range data {
		data[i] = byte(i*7 + i/ChunkSize)
	}
	id := startUpload(t, s, "early.bin", int64(len(data)))
	var pending []<-chan error
	for offset := 6 * ChunkSize; offset > 0; offset -= ChunkSize {
		pending = append(pending, earlyWrite(context.Background(), s, id, offset, data[offset:min(offset+ChunkSize, len(data))]))
		waitQueued(t, s, id)
	}
	// 等待期間不可佔住其他檔案操作。
	mustCall(t, s, "list", map[string]any{"path": ""})
	if err := awaitWrite(t, earlyWrite(context.Background(), s, id, 0, data[:ChunkSize])); err != nil {
		t.Fatal(err)
	}
	for _, done := range pending {
		if err := awaitWrite(t, done); err != nil {
			t.Fatal(err)
		}
	}
	mustCall(t, s, "commit", map[string]any{"id": id})
	actual, err := os.ReadFile(filepath.Join(home, "early.bin"))
	if err != nil || !bytes.Equal(actual, data) {
		t.Fatalf("內容不符：%v，%d 位元組", err, len(actual))
	}
}

func TestEarlyBlockStopsWaiting(t *testing.T) {
	block := bytes.Repeat([]byte{1}, ChunkSize)
	t.Run("期限", func(t *testing.T) {
		s, _ := testSession(t)
		id := startUpload(t, s, "a", 4*ChunkSize)
		ctx, cancel := context.WithCancel(context.Background())
		done := earlyWrite(ctx, s, id, ChunkSize, block)
		waitQueued(t, s, id)
		cancel()
		if err := awaitWrite(t, done); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		// 放棄的區塊不影響後續依序寫入。
		writeChunk(t, s, id, 0, block)
		writeChunk(t, s, id, ChunkSize, block)
	})
	t.Run("取消上傳", func(t *testing.T) {
		s, _ := testSession(t)
		id := startUpload(t, s, "a", 4*ChunkSize)
		done := earlyWrite(context.Background(), s, id, ChunkSize, block)
		waitQueued(t, s, id)
		mustCall(t, s, "cancel", map[string]any{"id": id})
		if err := awaitWrite(t, done); err == nil {
			t.Fatal("取消後仍寫入")
		}
	})
	t.Run("斷線", func(t *testing.T) {
		s, _ := testSession(t)
		id := startUpload(t, s, "a", 4*ChunkSize)
		done := earlyWrite(context.Background(), s, id, ChunkSize, block)
		waitQueued(t, s, id)
		s.detach()
		if err := awaitWrite(t, done); err == nil {
			t.Fatal("斷線後仍寫入")
		}
	})
	t.Run("超出額度", func(t *testing.T) {
		s, _ := testSession(t)
		id := startUpload(t, s, "a", 64*ChunkSize)
		if err := awaitWrite(t, earlyWrite(context.Background(), s, id, (chunkWindow+1)*ChunkSize, block)); err == nil {
			t.Fatal("接受了過早的區塊")
		}
	})
	t.Run("舊版檢視端", func(t *testing.T) {
		s, _ := testSession(t)
		id := startUpload(t, s, "a", 4*ChunkSize)
		if _, err := call(s, "write", map[string]any{"id": id, "offset": ChunkSize, "data": base64.StdEncoding.EncodeToString(block)}); err == nil {
			t.Fatal("未要求等待的不連續位移應立即失敗")
		}
	})
}

// 檢視端看到 list 就開始使用；屆時的公告必須已包含區塊額度。
func TestBlockCommandsAreAnnouncedBeforeList(t *testing.T) {
	list := slices.Index(commandMethods, "list")
	for _, name := range []string{"read", "write"} {
		if i := slices.Index(commandMethods, name); i < 0 || i > list {
			t.Fatalf("%s 晚於 list 公告：%v", name, commandMethods)
		}
	}
}
