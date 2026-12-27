package clientui

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"yourdesk/internal/agentremote"
)

// slotRig 是沒有立即回覆的傳檔程序；held 為它尚未處理完的操作。
type slotRig struct {
	server *server
	remote *process
	held   []agentremote.Request
}

func newSlotRig() (*slotRig, *filesWindowPipe) {
	pipe := &filesWindowPipe{messages: make(chan []byte, 256)}
	remote := &process{kind: "viewer", fileConnection: true, stage: "connected", stdin: newProcessInput(pipe), done: make(chan struct{})}
	return &slotRig{server: &server{children: map[string]*process{"viewer:one": remote}}, remote: remote}, pipe
}

func (r *slotRig) call(ctx context.Context, action string) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := r.server.callRemoteAgent(ctx, mcpAction{expectedProcess: r.remote, patient: true, Session: "viewer:one", Action: action})
		done <- err
	}()
	return done
}

func (r *slotRig) receive(t *testing.T, pipe *filesWindowPipe) int {
	synctest.Wait()
	for {
		select {
		case data := <-pipe.messages:
			var message struct{ Agent agentremote.Request }
			if err := json.Unmarshal(data, &message); err != nil {
				t.Fatal(err)
			}
			r.held = append(r.held, message.Agent)
		default:
			return len(r.held)
		}
	}
}

func (r *slotRig) reply() {
	request := r.held[0]
	r.held = r.held[1:]
	r.server.mu.Lock()
	if ch := r.remote.agentPending[request.ID]; ch != nil {
		ch <- agentremote.Response{ID: request.ID}
	}
	r.server.mu.Unlock()
	synctest.Wait()
}

// 網路停頓時反覆暫停與繼續下載：傳檔程序持有的操作不得超過上限，新的操作等候而不是失敗。
func TestAbandonedFileRequestsKeepTheirSlots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, pipe := newSlotRig()
		for range 10 {
			ctx, cancel := context.WithCancel(context.Background())
			var calls []<-chan error
			for range downloadWindow {
				calls = append(calls, rig.call(ctx, "xfer.read"))
			}
			rig.receive(t, pipe)
			cancel()
			for _, call := range calls {
				if err := <-call; err == nil {
					t.Fatal("已取消的操作不得成功")
				}
			}
		}
		if n := rig.receive(t, pipe); n != fileBlockLimit {
			t.Fatalf("傳檔程序持有 %d 項操作，上限為 %d", n, fileBlockLimit)
		}
		// 上傳與目錄操作不受暫停下載影響。
		for _, action := range []string{"xfer.write", "xfer.stat"} {
			call := rig.call(context.Background(), action)
			if n := rig.receive(t, pipe); n != fileBlockLimit+1 {
				t.Fatalf("%s 被先前的讀取擋住", action)
			}
			rig.held = append(rig.held[fileBlockLimit:], rig.held[:fileBlockLimit]...)
			rig.reply()
			if err := <-call; err != nil {
				t.Fatal(err)
			}
		}
		next := rig.call(context.Background(), "xfer.read")
		if n := rig.receive(t, pipe); n != fileBlockLimit || len(next) != 0 {
			t.Fatal("沒有空位時應等候", n, len(next))
		}
		rig.reply()
		if n := rig.receive(t, pipe); n != fileBlockLimit {
			t.Fatal("有空位後沒有送出", n)
		}
		for len(rig.held) > 0 {
			rig.reply()
		}
		if err := <-next; err != nil {
			t.Fatal("等候後的操作失敗", err)
		}
		if n := len(rig.remote.agentPending); n != 0 || len(rig.remote.fileSlots.read) != 0 || len(rig.remote.fileSlots.other) != 0 {
			t.Fatal("名額沒有歸還", n, len(rig.remote.fileSlots.read))
		}
		_ = rig.remote.stdin.Close()
	})
}

// 傳檔程序沒有回覆、已結束或管道關閉時，名額都必須歸還，等候中的操作也要結束。
func TestFileSlotsAreAlwaysReturned(t *testing.T) {
	for name, end := range map[string]func(*process){
		"一直沒有回覆": func(*process) { time.Sleep(stallTimeout + time.Second) },
		"程序結束":   func(p *process) { close(p.done) },
		"管道關閉":   func(p *process) { _ = p.stdin.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, pipe := newSlotRig()
				ctx, cancel := context.WithCancel(context.Background())
				var calls []<-chan error
				for range fileBlockLimit {
					calls = append(calls, rig.call(ctx, "xfer.read"))
				}
				rig.receive(t, pipe)
				cancel()
				waiting := rig.call(context.Background(), "xfer.read")
				synctest.Wait()
				started := time.Now()
				end(rig.remote)
				synctest.Wait()
				for _, call := range append(calls, waiting) {
					if err := <-call; err == nil {
						t.Fatal("沒有回覆的操作不得成功")
					}
				}
				synctest.Wait()
				if name != "一直沒有回覆" && time.Since(started) != 0 {
					t.Fatal("連線結束後仍在等候", time.Since(started))
				}
				if n := len(rig.remote.fileSlots.read); n != 0 || len(rig.remote.agentPending) != 0 {
					t.Fatal("名額沒有歸還", n, len(rig.remote.agentPending))
				}
				_ = rig.remote.stdin.Close()
			})
		})
	}
}

// 傳檔程序忙碌時取消：還沒寫出的操作不會有回覆，必須立即歸還名額。
func TestUnsentFileRequestsReturnSlotsAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, pipe := newSlotRig()
		pipe.messages = make(chan []byte) // 收下之前都停在寫入。
		ctx, cancel := context.WithCancel(context.Background())
		var calls []<-chan error
		for range downloadWindow {
			calls = append(calls, rig.call(ctx, "xfer.read"))
		}
		synctest.Wait()
		cancel()
		for _, call := range calls {
			if err := <-call; err == nil {
				t.Fatal("已取消的操作不得成功")
			}
		}
		rig.receive(t, pipe)
		if n := rig.receive(t, pipe); n != 1 || len(rig.remote.fileSlots.read) != 1 {
			t.Fatalf("送出 %d 項，仍佔用 %d 個名額", n, len(rig.remote.fileSlots.read))
		}
		rig.reply()
		if n := len(rig.remote.fileSlots.read); n != 0 {
			t.Fatal("名額沒有歸還", n)
		}
		_ = rig.remote.stdin.Close()
	})
}

// 等候空位時取消（例如再次暫停）必須立即結束，且不佔用名額。
func TestWaitingForFileSlotCanBeCancelled(t *testing.T) {
	slot := make(chan struct{}, 1)
	slot <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := acquireSlot(ctx, slot, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	done := make(chan struct{})
	close(done)
	if err := acquireSlot(context.Background(), slot, done); !errors.Is(err, errRemoteEnded) {
		t.Fatal(err)
	}
}
