package p2p

import (
	"testing"
	"time"
)

func TestRepeatSlowsDown(t *testing.T) {
	var r Repeat
	start := time.Unix(1000, 0)
	count := func(from, to time.Duration) (n int) {
		for at := from; at < to; at += 250 * time.Millisecond {
			if r.Due(start.Add(at), false) {
				n++
			}
		}
		return n
	}
	if n := count(0, 10*time.Second); n != 10 {
		t.Fatalf("前 10 秒送出 %d 次", n)
	}
	if n := count(10*time.Second, 70*time.Second); n != 6 {
		t.Fatalf("之後 60 秒送出 %d 次", n)
	}
	if !r.Due(start.Add(70*time.Second), true) {
		t.Fatal("內容改變時沒有立即送出")
	}
	if n := count(70*time.Second+250*time.Millisecond, 80*time.Second); n != 9 {
		t.Fatalf("內容改變後的 10 秒送出 %d 次", n)
	}
}
