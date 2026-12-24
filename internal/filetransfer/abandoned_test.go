package filetransfer

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func uploadExists(hub *transferHub, id string) bool {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return hub.uploads[id] != nil
}

// 傳輸視窗關閉或當掉後，續傳憑證已遺失；這些上傳不得讓主機整天拒絕新的上傳。
func TestAbandonedUploadsYieldToNewOnes(t *testing.T) {
	hub, home, create := sharedHub(t)
	now := time.Now()
	hub.now = func() time.Time { return now }
	ids, tokens := make([]string, maxUploads), make([]string, maxUploads)
	for i := range ids {
		s := create(home)
		ids[i], tokens[i] = resumableUpload(t, s, fmt.Sprintf("old-%d", i), 10)
		s.detach()
		now = now.Add(time.Second)
	}
	s := create(home)
	if _, err := call(s, "begin", map[string]any{"path": "new", "size": 10}); err == nil {
		t.Fatal("剛斷線的上傳仍可能續傳，不應回收")
	}
	now = now.Add(uploadAbandoned)

	// 目的地不可用時不得犧牲任何上傳。
	if err := os.WriteFile(filepath.Join(home, "exists"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := call(s, "begin", map[string]any{"path": "exists", "size": 10}); err == nil {
		t.Fatal("覆寫既有檔案")
	}
	if len(hub.uploads) != maxUploads {
		t.Fatal("失敗的要求回收了其他上傳")
	}

	resumableUpload(t, s, "new", 10)
	if uploadExists(hub, ids[0]) || !uploadExists(hub, ids[1]) || len(hub.uploads) != maxUploads || hub.reserved != 40 {
		t.Fatalf("應只回收最早斷線的一個：%d 個，%d bytes", len(hub.uploads), hub.reserved)
	}
	if stages, _ := filepath.Glob(filepath.Join(home, tempPrefix+"*")); len(stages) != maxUploads {
		t.Fatalf("暫存檔數量不符：%v", stages)
	}
	mustCall(t, s, "resume", resumeArgs(ids[1], tokens[1], "old-1", 10))
}

func TestReclaimOnlyWhenItMakesRoom(t *testing.T) {
	hub, home, create := sharedHub(t)
	now := time.Now()
	hub.now = func() time.Time { return now }
	live, gone := create(home), create(home)
	active, _ := resumableUpload(t, live, "active", MaxFileSize/2)
	small, smallToken := resumableUpload(t, gone, "small", MaxFileSize/4)
	gone.detach()
	now = now.Add(2 * uploadAbandoned)
	if _, err := call(live, "begin", map[string]any{"path": "huge", "size": MaxFileSize}); err == nil {
		t.Fatal("超出額度的上傳被接受")
	}
	if !uploadExists(hub, active) || !uploadExists(hub, small) {
		t.Fatal("放不下時不應回收任何上傳")
	}
	// 續接後視為使用中，即使先前曾長時間中斷。
	back := create(home)
	mustCall(t, back, "resume", resumeArgs(small, smallToken, "small", MaxFileSize/4))
	if _, err := call(live, "begin", map[string]any{"path": "half", "size": MaxFileSize / 2}); err == nil {
		t.Fatal("回收了使用中的上傳")
	}
	back.detach()
	now = now.Add(uploadAbandoned)
	resumableUpload(t, live, "half", MaxFileSize/2)
	if !uploadExists(hub, active) || uploadExists(hub, small) || hub.reserved != MaxFileSize {
		t.Fatal("回收結果不符")
	}
}

func TestDiscardUploadsRemovesStages(t *testing.T) {
	hub, home, create := sharedHub(t)
	s := create(home)
	resumableUpload(t, s, "unfinished", 10)
	s.detach()
	hub.close()
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("結束後留下暫存檔：%v %v", entries, err)
	}
}

// 暫存檔所在磁碟已退出或失去權限時，不能讓一個刪不掉的上傳擋住所有新的上傳。
func TestReclaimSkipsUploadsThatCannotBeRemoved(t *testing.T) {
	hub, home, create := sharedHub(t)
	now := time.Now()
	hub.now = func() time.Time { return now }
	gone := create(home)
	mustCall(t, gone, "mkdir", map[string]string{"path": "locked"})
	stuck, _ := resumableUpload(t, gone, "locked/oldest", 10)
	gone.detach()
	for i := range maxUploads - 1 {
		now = now.Add(time.Second)
		s := create(home)
		resumableUpload(t, s, fmt.Sprintf("old-%d", i), 10)
		s.detach()
	}
	now = now.Add(uploadAbandoned)
	denyStageRemoval(t, filepath.Join(home, "locked"))
	resumableUpload(t, create(home), "new", 10)
	if !uploadExists(hub, stuck) || len(hub.uploads) != maxUploads || hub.reserved != 10*maxUploads {
		t.Fatalf("應保留刪不掉的上傳並回收下一個：%d 個，%d bytes", len(hub.uploads), hub.reserved)
	}
}
