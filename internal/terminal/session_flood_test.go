package terminal

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"yourdesk/internal/textpack"
)

// floodConsole 的程式不斷輸出編號的行，直到停止；速度只受讀取者限制。
type floodConsole struct {
	outputConsole
	line     int
	rest     []byte
	produced atomic.Int64
	stopped  atomic.Bool
}

func (c *floodConsole) Read(b []byte) (int, error) {
	if c.stopped.Load() {
		<-c.closed
		return 0, io.EOF
	}
	for len(c.rest) < len(b) {
		c.line++
		c.rest = fmt.Appendf(c.rest, "%08d compile package/%x ok\r\n", c.line, c.line*2654435761)
	}
	n := copy(b, c.rest)
	c.rest = append(c.rest[:0], c.rest[n:]...)
	c.produced.Add(int64(n))
	return n, nil
}

func startFlood(t *testing.T) (*session, *floodConsole) {
	c := &floodConsole{outputConsole: outputConsole{closed: make(chan struct{})}}
	s := testOutputSession()
	s.tty, s.done, s.typing = c, make(chan struct{}), make(chan struct{}, 1)
	_, _ = s.readOutput(0, outputChunk, false) // 命令列頁面在程式開始輸出前就已在讀取。
	go s.read()
	t.Cleanup(s.close)
	return s, c
}

// pull 讀取一次並等待往返時間。
func pull(t *testing.T, s *session, ack uint64, limit int, packed bool, rtt time.Duration) ([]byte, uint64) {
	t.Helper()
	time.Sleep(rtt / 2)
	s.waitOutput(context.Background(), ack, 100*time.Millisecond)
	s.mu.Lock()
	out, err := s.readOutput(ack, limit, packed)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	data := out.Data
	if out.Packed != nil {
		if len(out.Packed) > limit || out.Data != nil {
			t.Fatalf("packed output of %d bytes, plain %d", len(out.Packed), len(out.Data))
		}
		if data, err = textpack.Unpack(out.Packed); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(rtt / 2)
	return data, out.Sequence
}

// 程式停止後，之前積存的輸出須在幾次往返內顯示完畢，且全程不影響傳輸速度。
func TestFloodStopsSoonAfterInterrupt(t *testing.T) {
	const rtt = 120 * time.Millisecond
	for _, tc := range []struct {
		name        string
		limit       int
		packed      bool
		trips, rate int // 停止後最多幾次往返；期間平均每次往返至少取走多少。
	}{
		{"packed", maxOutputChunk, true, 4, 30 << 10},
		{"older viewer", maxOutputChunk, false, 4, maxOutputChunk - 100},
		{"MCP and older Android", outputChunk, false, 6, outputChunk - 100},
	} {
		synctest.Test(t, func(t *testing.T) {
			s, c := startFlood(t)
			defer s.close()
			var ack uint64
			received := 0
			const rounds = 50
			for range rounds {
				data, sequence := pull(t, s, ack, tc.limit, tc.packed, rtt)
				received, ack = received+len(data), sequence
			}
			if received < rounds*tc.rate*9/10 {
				t.Errorf("%s: %d bytes in %d round trips", tc.name, received, rounds)
			}
			c.stopped.Store(true)
			trips := 0
			for int64(received) < c.produced.Load() {
				data, sequence := pull(t, s, ack, tc.limit, tc.packed, rtt)
				received, ack = received+len(data), sequence
				trips++
			}
			if trips > tc.trips {
				t.Errorf("%s: output continued for %d round trips", tc.name, trips)
			}
		})
	}
}

// 沒有人讀取時（網路中斷），程式仍可再輸出 256 KiB，不會立即停住。
func TestFloodContinuesWhileNobodyReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, c := startFlood(t)
		defer s.close()
		backlog := func() int { s.mu.Lock(); defer s.mu.Unlock(); return s.bufferedOutput() }
		var ack uint64
		for range 10 {
			_, ack = pull(t, s, ack, maxOutputChunk, false, 100*time.Millisecond)
		}
		synctest.Wait()
		if n := backlog(); n > 3*maxOutputChunk {
			t.Errorf("%d bytes waiting while the viewer reads", n)
		}
		time.Sleep(readerIdle + time.Second)
		synctest.Wait()
		if n := backlog(); n < maxBuffered-8192 || n > maxBuffered {
			t.Errorf("%d bytes kept during an outage", n)
		}
		// 恢復後先送完積存的部分，仍依原本順序。
		before := c.produced.Load()
		for range 5 {
			_, ack = pull(t, s, ack, maxOutputChunk, false, 100*time.Millisecond)
		}
		if after := c.produced.Load(); after != before {
			t.Errorf("%d more bytes were produced before the backlog shrank", after-before)
		}
	})
}

// 壓縮與原文交錯、重送與任意內容混合時，連線端收到的內容仍完整且依序。
func TestPackedOutputKeepsOrder(t *testing.T) {
	random := rand.New(rand.NewSource(20261227))
	s := testOutputSession()
	var expected, received []byte
	var ack uint64
	packedReplies := 0
	for i := range 4000 {
		if n := random.Intn(9000); s.bufferedOutput()+n <= maxBuffered {
			data := bytes.Repeat([]byte(fmt.Sprintf("%06d ", i)), n/7+1)[:n]
			if i%5 == 0 {
				_, _ = random.Read(data)
			}
			s.appendOutput(data)
			expected = append(expected, data...)
		}
		out, err := s.readOutput(ack, 1+random.Intn(maxOutputChunk), i%7 != 0)
		if err != nil {
			t.Fatal(err)
		}
		if i%3 == 0 { // 回覆遺失後以相同序號再讀，內容不變。
			again, err := s.readOutput(ack, maxOutputChunk, i%2 == 0)
			if err != nil || again.Sequence != out.Sequence || !bytes.Equal(again.Data, out.Data) || !bytes.Equal(again.Packed, out.Packed) {
				t.Fatalf("retry returned something else at %d: %v", i, err)
			}
		}
		if out.Sequence > ack {
			data := out.Data
			if out.Packed != nil {
				packedReplies++
				if data, err = textpack.Unpack(out.Packed); err != nil {
					t.Fatal(err)
				}
			}
			received, ack = append(received, data...), out.Sequence
		}
	}
	if !bytes.HasPrefix(expected, received) || len(received) < len(expected)-maxBuffered || packedReplies < 500 {
		t.Fatalf("received %d of %d bytes, %d packed", len(received), len(expected), packedReplies)
	}
}
