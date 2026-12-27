package clientui

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"yourdesk/internal/agentremote"
)

func TestOnlyFileTransfersPreventSleep(t *testing.T) {
	for _, tc := range []struct {
		action, stage string
		want          bool
	}{
		{"status", "connected", false}, {"list", "connected", false}, {"stat", "connected", false},
		{"read", "disconnected", false}, {"read", "connected", true}, {"begin", "connected", true},
		{"resume", "connected", true}, {"write", "connected", true}, {"commit", "connected", true},
	} {
		t.Run(tc.action+" "+tc.stage, func(t *testing.T) {
			pipe := &filesWindowPipe{messages: make(chan []byte, 1)}
			input := newProcessInput(pipe)
			t.Cleanup(func() { input.Close(); waitProcessInput(t, input.stopped) })
			remote := &process{kind: "viewer", fileConnection: true, stage: tc.stage, terminalInstance: "current", stdin: input, done: make(chan struct{})}
			s := &server{children: map[string]*process{"viewer:one": remote}}
			done := make(chan struct{})
			go func() {
				defer close(done)
				payload, _ := json.Marshal(map[string]any{"session": "viewer:one", "instance": "current", "action": tc.action, "params": map[string]any{}})
				s.filesAction(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/files", bytes.NewReader(payload)))
			}()
			if tc.stage == "connected" && tc.action != "status" {
				var request struct{ Agent agentremote.Request }
				select {
				case data := <-pipe.messages:
					if err := json.Unmarshal(data, &request); err != nil {
						t.Fatal(err)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("操作沒有送出")
				}
				if s.transferAwake.Held() != tc.want {
					t.Errorf("操作進行中防止休眠為 %v", !tc.want)
				}
				s.mu.Lock()
				pending := remote.agentPending[request.Agent.ID]
				s.mu.Unlock()
				pending <- agentremote.Response{ID: request.Agent.ID, Result: json.RawMessage(`{}`)}
			}
			waitProcessInput(t, done)
			if s.transferAwake.Held() != tc.want {
				t.Errorf("操作完成後防止休眠為 %v", !tc.want)
			}
		})
	}
}
