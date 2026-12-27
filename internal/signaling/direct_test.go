package signaling

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"
)

func TestDirectAttemptLimiterBackoffAndSuccess(t *testing.T) {
	limiter := newDirectAttemptLimiter()
	now := time.Unix(1000, 0)
	if !limiter.allowed("192.0.2.7", now) {
		t.Fatal("new source should be allowed")
	}
	limiter.failed("192.0.2.7", now)
	if limiter.allowed("192.0.2.7", now.Add(999*time.Millisecond)) {
		t.Fatal("first failed attempt should block for one second")
	}
	if !limiter.allowed("192.0.2.7", now.Add(time.Second)) {
		t.Fatal("source should be allowed after first backoff")
	}
	limiter.succeeded("192.0.2.7")
	if !limiter.allowed("192.0.2.7", now) {
		t.Fatal("successful authentication should clear the failure record")
	}
}

func TestDirectSource(t *testing.T) {
	if got := directSource("[2001:db8::1]:47823"); got != "2001:db8::1" {
		t.Fatalf("IPv6 source = %q", got)
	}
}

// 更換來源位址時，個別來源的限制不會生效，須由所有來源共用的次數限制。
func TestDirectAttemptLimiterCountsAllSources(t *testing.T) {
	limiter := newDirectAttemptLimiter()
	now := time.Unix(1000, 0)
	for i := range directFreeFailures {
		limiter.failed(fmt.Sprintf("2001:db8::%x", i), now)
	}
	if limiter.pause() != 0 {
		t.Fatal("偶爾輸入錯誤不應放慢")
	}
	for i := range 5000 { // 超過來源紀錄的上限後仍須計算。
		limiter.failed(fmt.Sprintf("2001:db8:1::%x", i), now)
	}
	limiter.succeeded("2001:db8::1")
	if limiter.pause() != directFailurePause {
		t.Fatal("更換來源可以不斷猜測密碼")
	}
	limiter.failed("192.0.2.7", now.Add(directCalm+time.Second))
	if limiter.pause() != 0 {
		t.Fatal("平靜一段時間後應恢復")
	}
}

func TestDirectGuessingIsSlowedWithoutDelayingTheOwner(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("HOME", directory)
	t.Setenv("XDG_CONFIG_HOME", directory)
	t.Setenv("AppData", directory)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	secret := []byte("isolated-direct-limit-fixture")
	limiter := newDirectAttemptLimiter()
	served, ready := make(chan struct{}, 4), make(chan struct{})
	go listenDirect(ctx, address, secret, limiter, func(context.Context, *Client) { served <- struct{}{} }, func() { close(ready) })
	<-ready
	connect := func(secret []byte) {
		t.Helper()
		client, err := DialDirect(ctx, address, secret)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = client.Receive(ctx) // 等對方結束。
		client.Close()
		limiter.succeeded("127.0.0.1") // 只留下所有來源共用的次數，等同更換來源位址。
	}
	owner := func() time.Duration {
		started := time.Now()
		connect(secret)
		<-served
		return time.Since(started)
	}
	connect([]byte("wrong"))
	if used := owner(); used > directFailurePause/2 {
		t.Fatal("一次輸入錯誤就放慢", used)
	}
	for i := range directFreeFailures {
		limiter.failed(fmt.Sprintf("2001:db8::%x", i), time.Now())
	}
	if used := owner(); used > directFailurePause/2 {
		t.Fatal("密碼正確仍須等待", used)
	}
	connect([]byte("wrong"))
	if used := owner(); used < directFailurePause/2 {
		t.Fatal("猜錯後立即可以再試", used)
	}
}
