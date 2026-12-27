//go:build darwin

package hostsession

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"yourdesk/internal/agentvideo"
	"yourdesk/internal/p2p"
	"yourdesk/internal/peertransport"
	"yourdesk/internal/remoteaudio"
	"yourdesk/internal/security"
	"yourdesk/internal/signaling"
)

// 正式的檢視端程式第一次連線就被拒絕時，即使開啟自動重連也立即結束並說明原因；主介面結束後才顯示。
func TestRefusedViewerEndsAtOnce(t *testing.T) {
	for name, options := range map[string][]string{"畫面": nil, "暫停": {"-mcp-paused"}} {
		t.Run(name, func(t *testing.T) {
			var refused time.Time
			var events []string
			runHiddenViewer(t, options, func(session context.Context, signal *signaling.Client) {
				_, _ = p2p.NewHostWithTransport(session, signal, peertransport.Native, nil, p2p.HostOptions{Admit: func(bool) (p2p.Refusal, error) {
					return p2p.RefusedPermission, errors.New("沒有權限")
				}})
			}, func(event, message string) bool {
				events = append(events, event)
				if (event == "disconnected" || event == "error") && strings.Contains(message, "輔助使用") {
					refused = time.Now()
				}
				return true
			})
			if refused.IsZero() {
				t.Fatal("沒有說明原因", events)
			}
			if waited := time.Since(refused); waited > 5*time.Second || strings.Contains(strings.Join(events, " "), "reconnecting") {
				t.Fatalf("說明原因後 %v 才結束：%v", waited, events)
			}
		})
	}
}

// 建立連線超過能力公告的期限時，不可誤判對方是舊版：畫面仍須暫停，聲音仍須協商編碼。
// 第一次詢問聲音編碼失敗時，稍後再試。
func TestSlowConnectionKeepsFeatures(t *testing.T) {
	var asked atomic.Int32
	var audible atomic.Bool
	var events []string
	runHiddenViewer(t, []string{"-mcp-paused"}, func(session context.Context, signal *signaling.Client) {
		peer, err := p2p.NewHostWithTransport(session, signal, peertransport.Native, nil, p2p.HostOptions{Admit: func(bool) (p2p.Refusal, error) {
			time.Sleep(9 * time.Second)
			return "", nil
		}})
		if err != nil {
			return
		}
		defer peer.Close()
		_ = peer.RegisterCommandParams("video.stream", func(context.Context, json.RawMessage) (any, error) {
			return agentvideo.State{Mode: "paused", ViewID: 1}, nil
		})
		_ = peer.RegisterCommand("audio.capabilities", func(context.Context) (any, error) {
			if asked.Add(1) == 1 {
				return nil, errors.New("暫時無法回覆")
			}
			return []remoteaudio.Capability{{Codec: "opus", Encode: true}, {Codec: "pcm", Encode: true}}, nil
		})
		configured := make(chan struct{})
		_ = peer.RegisterCommandParams("audio.configure", func(_ context.Context, params json.RawMessage) (any, error) {
			var settings remoteaudio.Settings
			if err := json.Unmarshal(params, &settings); err != nil {
				return nil, err
			}
			if settings.Enabled && !audible.Swap(true) {
				close(configured)
			}
			return remoteaudio.Status{Generation: settings.Generation}, nil // 不傳送聲音。
		})
		select {
		case <-session.Done():
		case <-peer.Done():
		case <-configured:
		case <-time.After(12 * time.Second):
		}
	}, func(event, _ string) bool {
		events = append(events, event)
		return event != "disconnected"
	})
	if !slices.Contains(events, "agent-ready") || slices.Contains(events, "video-compatibility") {
		t.Fatal("沒有暫停畫面", events)
	}
	if !audible.Load() || asked.Load() != 2 {
		t.Fatal("沒有啟用聲音", asked.Load(), events)
	}
}

// runHiddenViewer 以隱藏模式執行檢視端並開啟自動重連與聲音，連線由 host 處理；event 返回 false 或程式結束時返回。
func runHiddenViewer(t *testing.T, options []string, host func(context.Context, *signaling.Client), event func(event, message string) bool) {
	t.Helper()
	binary := os.Getenv("YOURDESK_AGENT_VIDEO_SMOKE_BINARY")
	if binary == "" {
		t.Skip("需指定已建置 Remote")
	}
	home := t.TempDir()
	config := filepath.Join(home, "Library", "Application Support", "YourDesk")
	if err := os.MkdirAll(config, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "preferences.json"), []byte(`{"autoReconnect":true,"remoteAudio":true,"audioCodec":"auto"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home) // 直連憑證也存放在暫存位置。
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	reserved, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	reserved.Close()
	text, _ := security.NewSecret()
	secret, _ := security.DecodeSecret(text)
	listening, stop := context.WithCancel(ctx)
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		_ = signaling.ListenDirect(listening, address, secret, host)
	}()
	defer func() { stop(); <-returned }()
	for {
		conn, err := net.DialTimeout("tcp", address, 50*time.Millisecond)
		if err == nil {
			conn.Close()
			break
		}
		if ctx.Err() != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	cmd := exec.CommandContext(ctx, binary, append([]string{"-room", address, "-secret-stdin", "-interactive-auth", "-mcp-managed", "-mcp-hidden", "-codec", "software-jpeg"}, options...)...)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	_ = json.NewEncoder(input).Encode(map[string]string{"secret": text})
	for scanner := bufio.NewScanner(output); scanner.Scan(); {
		var received struct{ Event, Message string }
		if line, ok := strings.CutPrefix(scanner.Text(), "YOURDESK_UI_EVENT "); ok && json.Unmarshal([]byte(line), &received) == nil && !event(received.Event, received.Message) {
			return
		}
	}
}
