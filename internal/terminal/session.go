// Package terminal 提供經 P2P 驗證、隨連線回收的互動終端機。
package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"
	"yourdesk/internal/p2p"
	"yourdesk/internal/useraccess"
)

const (
	outputChunk    = 4096
	maxOutputChunk = 11 << 10 // 以 Base64 放入 16 KiB 的指令回覆後仍有餘裕。
	maxOutputWait  = 2 * time.Second
	outputGather   = 3 * time.Millisecond // 一次畫面更新常分成數次寫入，稍候合併，避免多一次往返。
)

type console interface {
	io.ReadWriteCloser
	Resize(int, int) error
	Wait() error
}
type request struct {
	Columns  int    `json:"columns"`
	Rows     int    `json:"rows"`
	Data     []byte `json:"data"`
	Sequence uint64 `json:"sequence"`
	Ack      uint64 `json:"ack"`
	Wait     int    `json:"wait"`  // 毫秒；沒有輸出時最多等待多久才回覆，舊版連線端不提供。
	Limit    int    `json:"limit"` // 單次輸出上限；未提供時為 outputChunk。
}
type session struct {
	mu                sync.Mutex
	space             *sync.Cond
	stopped           bool
	tty               console
	buffer, pending   []byte
	bufferRead        int
	sequence, written uint64
	ended             bool
	failure           string
	input             chan []byte
	done              chan struct{}
	once              sync.Once
	arrived           chan struct{} // 有讀取正在等待時才建立；輸出或結束時關閉。
}

func (s *session) close() {
	s.once.Do(func() {
		s.mu.Lock()
		s.stopped = true
		s.ended = true
		s.wakeReaders()
		s.space.Broadcast()
		s.mu.Unlock()
		close(s.done)
		s.tty.Close()
	})
}
func (s *session) read() {
	b := make([]byte, 4096)
	for {
		n, e := s.tty.Read(b)
		s.mu.Lock()
		for s.bufferedOutput()+n > 256*1024 && !s.stopped {
			s.space.Wait()
		}
		if s.stopped {
			s.mu.Unlock()
			return
		}
		s.appendOutput(b[:n])
		if e != nil {
			s.ended = true
		}
		s.wakeReaders()
		s.mu.Unlock()
		if e != nil {
			s.close()
			return
		}
	}
}

// These helpers run with s.mu held. The working buffer may be reused, but each
// pending response must remain immutable while P2P marshals it outside the lock.
func (s *session) bufferedOutput() int { return len(s.buffer) - s.bufferRead }

func (s *session) appendOutput(data []byte) {
	if len(s.buffer)+len(data) > cap(s.buffer) {
		n := s.bufferedOutput()
		if n+len(data) > cap(s.buffer) {
			buffer := make([]byte, n, min(256*1024, max(n+len(data), cap(s.buffer)*2)))
			copy(buffer, s.buffer[s.bufferRead:])
			s.buffer = buffer
		} else {
			copy(s.buffer, s.buffer[s.bufferRead:])
			s.buffer = s.buffer[:n]
		}
		s.bufferRead = 0
	}
	s.buffer = append(s.buffer, data...)
}

type readResult struct {
	Data     []byte `json:"data"`
	Ended    bool   `json:"ended"`
	Error    string `json:"error"`
	Sequence uint64 `json:"sequence"`
	Waited   bool   `json:"waited,omitempty"` // 已代為等待，連線端可立即再讀取。
}

// 呼叫時須持有 s.mu。
func (s *session) wakeReaders() {
	if s.arrived != nil {
		close(s.arrived)
		s.arrived = nil
	}
}

// waitOutput 等到有可讀的輸出、命令列結束或逾時；不取走輸出，因此可同時或重複呼叫。
func (s *session) waitOutput(ctx context.Context, ack uint64, limit time.Duration) {
	if deadline, ok := ctx.Deadline(); ok {
		limit = min(limit, time.Until(deadline)/2) // 留一半期限給回覆往返。
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	waited := false
	for {
		s.mu.Lock()
		if ack != s.sequence || s.ended || s.bufferedOutput() > 0 {
			gather := waited && !s.ended && s.bufferedOutput() < outputChunk
			s.mu.Unlock()
			if gather {
				time.Sleep(outputGather)
			}
			return
		}
		if s.arrived == nil {
			s.arrived = make(chan struct{})
		}
		arrived := s.arrived
		s.mu.Unlock()
		select {
		case <-arrived:
			waited = true
		case <-timer.C:
			return
		case <-ctx.Done():
			return
		}
	}
}

func (s *session) readOutput(ack uint64, limit int) (readResult, error) {
	if ack > s.sequence {
		return readResult{}, errors.New("終端機輸出序號無效")
	}
	if ack == s.sequence {
		s.pending = nil
	}
	if len(s.pending) == 0 && s.bufferedOutput() > 0 {
		n := min(s.bufferedOutput(), limit)
		s.pending = append([]byte(nil), s.buffer[s.bufferRead:s.bufferRead+n]...)
		s.bufferRead += n
		if s.bufferRead == len(s.buffer) {
			s.buffer = s.buffer[:0]
			s.bufferRead = 0
		}
		s.space.Broadcast()
		s.sequence++
	}
	return readResult{Data: s.pending, Ended: s.ended && s.bufferedOutput() == 0, Error: s.failure, Sequence: s.sequence}, nil
}

func Available() bool { return useraccess.Allowed() && supported() }

func Register(peer *p2p.Peer, authorized func() bool, active func(bool)) {
	if !Available() {
		return
	}
	var mu sync.Mutex
	var current *session
	closed := false
	go func() {
		<-peer.Done()
		mu.Lock()
		closed = true
		if current != nil {
			current.close()
		}
		mu.Unlock()
	}()
	// 連線端看到 open 就會開始使用，因此最後才公告，其他指令與讀取額度須先送達。
	for _, action := range []string{"read", "write", "resize", "close", "open"} {
		register := peer.RegisterCommandParams
		if action == "read" {
			// 等待輸出的讀取使用自己的額度；公告額度也表示支援等待。第二個留給逾時後的重試。
			register = func(name string, handler func(context.Context, json.RawMessage) (any, error)) error {
				return peer.RegisterCommandWindow(name, 2, handler)
			}
		}
		_ = register("terminal."+action, func(ctx context.Context, raw json.RawMessage) (any, error) {
			if !useraccess.Allowed() {
				return nil, errors.New("目前執行身分不允許遠端 Shell 操作")
			}
			if !authorized() || ctx.Err() != nil {
				return nil, errors.New("遠端連線已結束")
			}
			var in request
			if len(raw) > 0 && json.Unmarshal(raw, &in) != nil {
				return nil, errors.New("終端機參數無效")
			}
			// 等待期間不持有鎖，輸入與關閉才能同時進行。
			waits := action == "read" && in.Wait > 0
			if waits {
				mu.Lock()
				s := current
				mu.Unlock()
				if s != nil {
					s.waitOutput(ctx, in.Ack, min(time.Duration(in.Wait)*time.Millisecond, maxOutputWait))
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if closed || !authorized() || ctx.Err() != nil {
				return nil, errors.New("遠端連線已結束")
			}
			if action == "open" {
				if current != nil {
					return map[string]bool{"ok": true}, nil
				}
				if in.Columns < 20 || in.Columns > 500 || in.Rows < 5 || in.Rows > 300 {
					return nil, errors.New("終端機大小無效")
				}
				tty, e := start(in.Columns, in.Rows)
				if e != nil {
					return nil, e
				}
				current = &session{tty: tty, input: make(chan []byte, 16), done: make(chan struct{})}
				s := current
				s.space = sync.NewCond(&s.mu)
				active(true)
				go s.read()
				go func() {
					if err := tty.Wait(); err != nil {
						s.mu.Lock()
						if !s.stopped {
							s.failure = "命令列無法繼續執行，請確認遠端 Shell 狀態。"
						}
						s.mu.Unlock()
					}
				}()
				go func() {
					for {
						select {
						case <-s.done:
							return
						case b := <-s.input:
							if _, e := tty.Write(b); e != nil {
								s.mu.Lock()
								s.failure = "終端機輸入已中斷。"
								s.ended = true
								s.mu.Unlock()
								s.close()
								return
							}
						}
					}
				}()
				return map[string]bool{"ok": true}, nil
			}
			s := current
			if s == nil {
				return nil, errors.New("請先開啟終端機")
			}
			if action == "close" {
				s.close()
				return map[string]bool{"ok": true}, nil
			}
			if action == "resize" {
				if in.Columns < 20 || in.Columns > 500 || in.Rows < 5 || in.Rows > 300 {
					return nil, errors.New("終端機大小無效")
				}
				return map[string]bool{"ok": true}, s.tty.Resize(in.Columns, in.Rows)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if action == "write" {
				if len(in.Data) > 2048 || in.Sequence == 0 || in.Sequence > s.written+1 {
					return nil, errors.New("終端機輸入序號無效")
				}
				if in.Sequence <= s.written {
					return map[string]bool{"ok": true}, nil
				}
				if s.ended {
					return nil, errors.New("Shell 已結束")
				}
				select {
				case s.input <- append([]byte(nil), in.Data...):
					s.written = in.Sequence
					return map[string]bool{"ok": true}, nil
				default:
					return nil, errors.New("輸入過快，請重新連線。")
				}
			}
			limit := outputChunk
			if in.Limit > 0 {
				limit = min(in.Limit, maxOutputChunk)
			}
			out, err := s.readOutput(in.Ack, limit)
			out.Waited = waits
			return out, err
		})
	}
}
