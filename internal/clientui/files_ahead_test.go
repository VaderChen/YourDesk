package clientui

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
)

type aheadSource struct {
	mu       sync.Mutex
	files    map[string][]byte
	versions map[string]int
	calls    map[string]int // 例如 "stat a"。
	fail     map[string]bool
}

func newAheadClient(t *testing.T, files map[string][]byte) (*fileDownloadClient, *aheadSource) {
	t.Helper()
	source := &aheadSource{files: files, versions: map[string]int{}, calls: map[string]int{}, fail: map[string]bool{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Action string
			Params struct {
				Path, Modified string
				Offset         int
				Length         int
			}
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		source.mu.Lock()
		defer source.mu.Unlock()
		path := in.Params.Path
		source.calls[in.Action+" "+path]++
		data, version := source.files[path], fmt.Sprint("v", source.versions[path])
		if data == nil || source.fail[in.Action+" "+path] || in.Action == "read" && in.Params.Modified != version {
			delete(source.fail, in.Action+" "+path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		out := map[string]any{"name": path, "size": len(data), "modified": version}
		if in.Action == "read" {
			end := min(len(data), in.Params.Offset+in.Params.Length)
			out = map[string]any{"data": base64.StdEncoding.EncodeToString(data[in.Params.Offset:end]), "bytes": end - in.Params.Offset, "nextOffset": end, "eof": end == len(data)}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(server.Close)
	return &fileDownloadClient{endpoint: server.URL, downloads: t.TempDir(), client: server.Client()}, source
}

func (s *aheadSource) count(call string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[call]
}

func checkAheadDownload(t *testing.T, client *fileDownloadClient, path string, want []byte) {
	t.Helper()
	out, err := client.prepareControlled(newFileDownloadControl(t.Context(), nil), path)
	if err != nil {
		t.Fatal(path, err)
	}
	if got, err := os.ReadFile(out.Path); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%s 內容不符：%d 位元組，%v", path, len(got), err)
	}
}

func TestDownloadsReadFollowingSmallFilesOnce(t *testing.T) {
	files := map[string][]byte{}
	var names []string
	for i, size := range []int{10, 0, 4096, aheadSize, 7000, 1, 300} {
		name := fmt.Sprint("file", i)
		names = append(names, name)
		files[name] = bytes.Repeat([]byte{byte(i + 1)}, size)
	}
	client, source := newAheadClient(t, files)
	for i, name := range names {
		client.readAhead(t.Context(), name, names[i+1:min(len(names), i+1+aheadFiles)])
		checkAheadDownload(t, client, name, files[name])
	}
	for _, name := range names {
		if reads, blocks := source.count("read "+name), (len(files[name])+downloadBlock-1)/downloadBlock; reads != blocks || source.count("stat "+name) != 2 {
			t.Errorf("%s 讀取 %d 塊、查詢 %d 次，應為 %d 塊與 2 次", name, reads, source.count("stat "+name), blocks)
		}
	}
	if len(client.ahead) != 0 {
		t.Errorf("仍保留 %d 個檔案", len(client.ahead))
	}
}

func TestDownloadIgnoresOutdatedOrFailedReadAhead(t *testing.T) {
	for _, change := range []string{"來源變更", "大小相同但版本不同", "查詢失敗", "讀取失敗", "檔案過大"} {
		t.Run(change, func(t *testing.T) {
			client, source := newAheadClient(t, map[string][]byte{"a": []byte("old content")})
			want := []byte("old content")
			switch change {
			case "查詢失敗":
				source.fail["stat a"] = true
			case "讀取失敗":
				source.fail["read a"] = true
			case "檔案過大":
				want = bytes.Repeat([]byte("x"), aheadSize+1)
				source.files["a"] = want
			}
			client.readAhead(t.Context(), "", []string{"a"})
			<-client.ahead["a"].done
			if change == "檔案過大" && source.count("read a") != 0 {
				t.Fatal("提前讀取了大檔案")
			}
			switch change {
			case "來源變更":
				want = []byte("new and longer content")
			case "大小相同但版本不同":
				want = []byte("new content")
			}
			if change == "來源變更" || change == "大小相同但版本不同" {
				source.mu.Lock()
				source.files["a"], source.versions["a"] = want, 1
				source.mu.Unlock()
			}
			checkAheadDownload(t, client, "a", want)
		})
	}
}

// 清單改變後不得累積先前提前讀取的內容。
func TestReadAheadKeepsOnlyCurrentList(t *testing.T) {
	files := map[string][]byte{}
	var names []string
	for i := range 12 {
		names = append(names, fmt.Sprint(i))
		files[names[i]] = []byte("data")
	}
	client, _ := newAheadClient(t, files)
	for i := range len(names) - aheadFiles - 1 {
		client.readAhead(t.Context(), names[i], names[i+1:])
		for _, file := range client.ahead {
			<-file.done
		}
		if len(client.ahead) > aheadFiles+1 {
			t.Fatalf("保留 %d 個檔案", len(client.ahead))
		}
	}
}
