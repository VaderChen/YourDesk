package clientui

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestWatchWaitsForChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		closing := make(chan struct{})
		s := &server{closing: closing}
		var content atomic.Value
		content.Store(`{"a":1}`)
		reads := 0
		ask := func(after string) (*httptest.ResponseRecorder, time.Duration) {
			started, w := time.Now(), httptest.NewRecorder()
			s.serveWatch(w, httptest.NewRequest("GET", "/api/state?after="+after, nil), 2*time.Second, func() ([]byte, error) {
				reads++
				return []byte(content.Load().(string)), nil
			})
			return w, time.Since(started)
		}
		first, took := ask("")
		version := first.Header().Get(watchVersion)
		if first.Code != 200 || first.Body.String() != `{"a":1}`+"\n" || version == "" || took != 0 {
			t.Fatalf("首次詢問：%d %q 版本 %q，等了 %v", first.Code, first.Body, version, took)
		}
		// 內容相同：不回覆，直到期限，期間依間隔檢查。
		reads = 0
		if w, took := ask(version); w.Code != 204 || took != watchLimit || reads > int(watchLimit/(2*time.Second))+1 {
			t.Fatalf("沒有變更：%d，等了 %v，檢查 %d 次", w.Code, took, reads)
		}
		// 內容變更後在一個檢查間隔內回覆新內容與新版本。
		time.AfterFunc(5*time.Second, func() { content.Store(`{"a":2}`) })
		w, took := ask(version)
		if w.Code != 200 || w.Body.String() != `{"a":2}`+"\n" || w.Header().Get(watchVersion) == version || took > 7*time.Second {
			t.Fatalf("變更後：%d %q，等了 %v", w.Code, w.Body, took)
		}
		// 頁面持有舊版本時立即補上。
		if w, took := ask(version); w.Code != 200 || took != 0 {
			t.Fatalf("舊版本：%d，等了 %v", w.Code, took)
		}
		time.AfterFunc(3*time.Second, func() { close(closing) })
		if w, took := ask(w.Header().Get(watchVersion)); w.Code != 204 || took != 3*time.Second {
			t.Fatalf("關閉程式時：%d，等了 %v", w.Code, took)
		}
	})
}

// 一般要求的期限比等候時間短；等候期間不得因此中斷，結束後同一條連線要恢復原本的期限。
func TestWatchOutlivesServerTimeouts(t *testing.T) {
	s := &server{}
	started := time.Now()
	var connections atomic.Int32
	web := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serveWatch(w, r, 100*time.Millisecond, func() ([]byte, error) {
			return json.Marshal(time.Since(started) > 1200*time.Millisecond)
		})
	}))
	web.Config.ReadTimeout, web.Config.WriteTimeout = 300*time.Millisecond, 300*time.Millisecond
	web.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	web.Start()
	defer web.Close()
	after := ""
	for _, want := range []string{"false\n", "true\n"} {
		response, err := web.Client().Get(web.URL + "?after=" + after)
		if err != nil {
			t.Fatalf("等候 %q 時中斷：%v", want, err)
		}
		body, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil || string(body) != want {
			t.Fatalf("收到 %q（%v），應為 %q", body, err, want)
		}
		after = response.Header.Get(watchVersion)
	}
	if n := connections.Load(); n != 1 {
		t.Fatalf("使用了 %d 條連線", n)
	}
}

// 狀態沒有變更時，內容必須逐位元組相同，否則頁面會不停重新取得。
func TestStateIsStable(t *testing.T) {
	s := &server{children: map[string]*process{}, info: map[string]string{"room": "room", "hostname": "host"}, updater: &updateManager{},
		library: Library{Sites: []Site{{ID: "a"}, {ID: "b"}, {ID: "c"}}}}
	for _, key := range []string{"viewer:a", "viewer:b", "terminal:c", "quick"} {
		s.children[key] = &process{kind: "viewer", siteID: key, stage: "connected"}
	}
	first, err := s.state()
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		time.Sleep(time.Millisecond)
		if next, _ := s.state(); !bytes.Equal(first, next) {
			t.Fatalf("沒有變更，內容卻不同：\n%s\n%s", first, next)
		}
	}
	s.children["viewer:a"].stage = "waiting"
	if next, _ := s.state(); bytes.Equal(first, next) {
		t.Fatal("連線狀態改變後內容仍相同")
	}
}

func TestPresenceUsesOneRequest(t *testing.T) {
	f := newPresenceFixture(t)
	s := &server{info: map[string]string{"room": "room"}, library: Library{Sites: []Site{f.site}}}
	s.options.Signal = f.site.Signal
	body, err := json.Marshal(s.presence(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Sites map[string]presence
		Local localPresence
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	online := func(p presence) bool { return p.Online != nil && *p.Online }
	if len(got.Sites) != 1 || !online(got.Sites["site"]) || got.Local.Room != "room" || !online(got.Local.presence) {
		t.Fatalf("查詢結果不完整：%s", body)
	}
	if n := f.requests.Load(); n != 1 {
		t.Fatalf("站台與本機使用同一個伺服器，卻送出 %d 次要求", n)
	}
	// 尚未取得本機 ID 時不查詢，也不影響站台。
	s.info["room"] = ""
	body, _ = json.Marshal(s.presence(t.Context()))
	got.Local, got.Sites = localPresence{}, nil
	if err := json.Unmarshal(body, &got); err != nil || !online(got.Sites["site"]) || got.Local.Online != nil {
		t.Fatalf("沒有本機 ID：%s（%v）", body, err)
	}
}
