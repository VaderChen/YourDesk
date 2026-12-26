package terminal

import (
	"bytes"
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

// stuckConsole 模擬沒有讀取輸入的程式；release 關閉後才收下寫入的內容。
type stuckConsole struct {
	release, closed chan struct{}
	once            sync.Once
	mu              sync.Mutex
	got             []byte
}

func (c *stuckConsole) Read([]byte) (int, error) { <-c.closed; return 0, io.EOF }
func (c *stuckConsole) Write(b []byte) (int, error) {
	select {
	case <-c.release:
	case <-c.closed:
		return 0, io.ErrClosedPipe
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got = append(c.got, b...)
	return len(b), nil
}
func (c *stuckConsole) Close() error          { c.once.Do(func() { close(c.closed) }); return nil }
func (c *stuckConsole) Resize(int, int) error { return nil }
func (c *stuckConsole) Wait() error           { return nil }

func stuckSession(t *testing.T) (*session, *stuckConsole) {
	tty := &stuckConsole{release: make(chan struct{}), closed: make(chan struct{})}
	s := testOutputSession()
	s.tty, s.typing, s.done = tty, make(chan struct{}, 1), make(chan struct{})
	finished := make(chan struct{})
	go func() { defer close(finished); s.feed() }()
	t.Cleanup(func() {
		s.close()
		select {
		case <-finished:
		case <-time.After(3 * time.Second):
			t.Error("結束後仍在傳送輸入")
		}
	})
	return s, tty
}

func (s *session) type1(sequence uint64, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeInput(sequence, data)
}

// 程式沒有讀取時，輸入依大小保留；收不下的那次沒有寫入，之後以相同序號再送。
func TestInputWaitsForProgramWithoutLoss(t *testing.T) {
	s, tty := stuckSession(t)
	var want []byte
	sequence := uint64(0)
	send := func(data []byte) error {
		err := s.type1(sequence+1, data)
		if err == nil {
			sequence++
			want = append(want, data...)
		}
		return err
	}
	for i := range 200 { // 執行長時間工作時多按的按鍵。
		if err := send([]byte{byte('a' + i%26)}); err != nil {
			t.Fatalf("第 %d 次按鍵：%v", i+1, err)
		}
	}
	block := bytes.Repeat([]byte("0123456789abcdef"), 128)
	var err error
	for err == nil {
		err = send(block)
	}
	if !errors.Is(err, errInputFull) || len(want) < maxTyped-len(block) || len(want) > maxTyped+4096 {
		t.Fatalf("收下 %d 位元組後：%v", len(want), err)
	}
	close(tty.release)
	for deadline := time.Now().Add(3 * time.Second); err != nil; time.Sleep(time.Millisecond) {
		if err = send(block); err != nil && (!errors.Is(err, errInputFull) || time.Now().After(deadline)) {
			t.Fatal(err)
		}
	}
	if err = s.type1(sequence, []byte("重複")); err != nil { // 回覆遺失後重送。
		t.Fatal(err)
	}
	if err = s.type1(sequence+2, []byte("跳號")); err == nil {
		t.Fatal("接受了不連續的序號")
	}
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(time.Millisecond) {
		tty.mu.Lock()
		got := bytes.Clone(tty.got)
		tty.mu.Unlock()
		if len(got) >= len(want) || time.Now().After(deadline) {
			if !bytes.Equal(got, want) {
				t.Fatalf("程式收到 %d 位元組，應為 %d，或順序不符", len(got), len(want))
			}
			break
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.typed != nil {
		t.Fatal("送完後仍保留輸入緩衝")
	}
}
