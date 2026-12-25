package clipboard

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 由 startHelper 以另一個程序執行，讓測試能真正強制終止它。
func TestTemporaryHelper(t *testing.T) {
	source := os.Getenv("YOURDESK_TEST_SNAPSHOT")
	if source == "" {
		t.Skip("只供 TestSnapshotDisappearsWithKilledProgram 啟動")
	}
	snapshot, err := prepareTree(context.Background(), []string{source}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 內容須仍可讀取；Windows 之外檔名此時已移除。
	data := make([]byte, 8<<20)
	if n, err := snapshot.readAt(snapshot.entries[0], data, 0); n != len(data) || data[n-1] != 7 {
		t.Fatal(n, err)
	}
	os.Stdout.WriteString("ready\n")
	time.Sleep(time.Minute)
}

func startHelper(t *testing.T, name string, environment ...string) (*exec.Cmd, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+name+"$")
	cmd.Env = append(os.Environ(), environment...)
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	line, err := bufio.NewReader(output).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "ready") {
		t.Fatalf("輔助程序沒有就緒：%q %v", line, err)
	}
	return cmd, strings.TrimSpace(strings.TrimPrefix(line, "ready"))
}

func TestSnapshotDisappearsWithKilledProgram(t *testing.T) {
	dir, source := t.TempDir(), filepath.Join(t.TempDir(), "source.bin")
	if err := os.WriteFile(source, bytes.Repeat([]byte{7}, 8<<20), 0600); err != nil {
		t.Fatal(err)
	}
	cmd, _ := startHelper(t, "TestTemporaryHelper", "YOURDESK_TEST_SNAPSHOT="+source, "TMPDIR="+dir, "TMP="+dir, "TEMP="+dir)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	for range 40 {
		if found, _ := filepath.Glob(filepath.Join(dir, snapshotPrefix+"*")); len(found) == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("程式遭強制終止後快照仍留在磁碟")
}

func TestRemoveStaleSnapshotsKeepsRecentAndOtherFiles(t *testing.T) {
	dir, old := t.TempDir(), time.Now().Add(-48*time.Hour)
	create := func(name string, modified time.Time) {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	create(snapshotPrefix+"old", old)
	create(snapshotPrefix+"recent", time.Now())
	create("other-program", old)
	if err := os.Mkdir(filepath.Join(dir, snapshotPrefix+"directory"), 0700); err != nil {
		t.Fatal(err)
	}
	removeStaleSnapshots(dir, time.Now().Add(-24*time.Hour))
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if got := strings.Join(names, " "); got != "other-program "+snapshotPrefix+"directory "+snapshotPrefix+"recent" {
		t.Fatalf("清除後剩下：%s", got)
	}
}
