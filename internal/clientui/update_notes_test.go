package clientui

import (
	"context"
	"path/filepath"
	"testing"

	"yourdesk/internal/settingsfile"
)

func TestPendingInstalledNotesSurviveNewReleaseCheck(t *testing.T) {
	t.Setenv("YOURDESK_TEST_UPDATE", "")
	t.Setenv("YOURDESK_TEST_UPDATE_NOTES", "")
	dir := t.TempDir()
	// 已安裝版說明尚未確認，但背景檢查已找到下一版。
	state := updateStatus{Version: "1.99.1231 build 2359", Available: true, NotesVersion: currentVersion(), ShowNotes: true, Notes: map[string][]string{"zh-Hant": {"本版更新"}}}
	if err := settingsfile.Save(filepath.Join(dir, "updates.json"), state); err != nil {
		t.Fatal(err)
	}
	u := newUpdateManager(context.Background(), dir)
	got := u.snapshot()
	if !got.ShowNotes || got.NotesVersion != currentVersion() || got.Notes["zh-Hant"][0] != "本版更新" {
		t.Fatalf("未保留已安裝版說明：%+v", got)
	}
	if !got.Available {
		t.Fatal("遺失下一版更新")
	}
	u.mu.Lock()
	u.state.ShowNotes = false
	u.state.Notes = nil
	u.state.NotesVersion = ""
	u.saveLocked()
	u.mu.Unlock()
	if newUpdateManager(context.Background(), dir).snapshot().ShowNotes {
		t.Fatal("已確認的說明再次顯示")
	}
}

// 版號的月日在跨年後變小，仍須視為較新；標籤與畫面格式的比較結果相同。
func TestVersionOrderAcrossYears(t *testing.T) {
	order := []string{"1.26.1230 build 1446", "1.26.1231-build-1839", "1.27.0101 build 0000", "v1.27.0101-build.2359", "1.27.1231 build 0001", "2.27.0101 build 0000"}
	for i := 1; i < len(order); i++ {
		if older, newer := versionKey(order[i-1]), versionKey(order[i]); older == "" || newer <= older {
			t.Errorf("%s（%q）應比 %s（%q）新", order[i], newer, order[i-1], older)
		}
	}
}
