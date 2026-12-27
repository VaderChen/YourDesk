package settingsfile

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"testing/synctest"
	"time"
)

type sample struct {
	Name string   `json:"name"`
	List []string `json:"list"`
}

func sampleDefaults() sample { return sample{Name: "預設", List: []string{"127.0.0.1"}} }

func checkSample(value *sample) error {
	if value.Name == "" {
		return errors.New("名稱不可空白")
	}
	return nil
}

func TestSaveReplacesPrivately(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.json")
	for _, name := range []string{"第一次", "第二次"} {
		want := sample{Name: name, List: []string{"x"}}
		if err := Save(path, want); err != nil {
			t.Fatal(err)
		}
		got, kept, err := Load(path, sampleDefaults, checkSample)
		if err != nil || kept != "" || !reflect.DeepEqual(got, want) {
			t.Fatalf("%+v %q %v", got, kept, err)
		}
	}
	info, _ := os.Stat(path)
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("權限為 %o", info.Mode().Perm())
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatal("留下暫存檔")
	}
}

// 損壞的內容不可使程式無法啟動，也不可在之後保存時被覆寫。
func TestDamagedFileIsKeptAndDefaultsAreUsed(t *testing.T) {
	for _, content := range []string{"", `{"name":"中斷`, `{"name":3,"list":["改變預設"]}`, `{"name":"","list":["改變預設"]}`} {
		path := filepath.Join(t.TempDir(), "a.json")
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		got, kept, err := Load(path, sampleDefaults, checkSample)
		if err != nil || !reflect.DeepEqual(got, sampleDefaults()) {
			t.Fatalf("%q：%+v %v", content, got, err)
		}
		if err = Save(path, got); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(kept); err != nil || string(data) != content {
			t.Fatalf("%q：原檔沒有保留：%q %v", content, data, err)
		}
	}
	got, kept, err := Load(filepath.Join(t.TempDir(), "missing.json"), sampleDefaults, checkSample)
	if err != nil || kept != "" || !reflect.DeepEqual(got, sampleDefaults()) {
		t.Fatalf("第一次使用：%+v %q %v", got, kept, err)
	}
	if _, _, err = Load(t.TempDir(), sampleDefaults, checkSample); err == nil {
		t.Fatal("無法讀取時沒有回報錯誤")
	}
}

func TestReplaceRetriesWhileFileIsBeingRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := errors.New("使用中")
		for _, test := range []struct{ scanned, patience, limit time.Duration }{
			{0, 250 * time.Millisecond, 0},
			{200 * time.Millisecond, 250 * time.Millisecond, 250 * time.Millisecond},
			{4 * time.Second, 10 * time.Second, 5100 * time.Millisecond}, // 每次最多間隔 1 秒。
		} {
			started := time.Now()
			err := retry(test.patience, func() error {
				if time.Since(started) < test.scanned {
					return busy
				}
				return nil
			})
			if used := time.Since(started); err != nil || used > test.limit {
				t.Errorf("佔用 %v：%v 後 %v", test.scanned, used, err)
			}
		}
		started := time.Now()
		if err := retry(10*time.Second, func() error { return busy }); !errors.Is(err, busy) || time.Since(started) != 10*time.Second {
			t.Error("一直被佔用時應在期限後回報原因", time.Since(started), err)
		}
	})
}
