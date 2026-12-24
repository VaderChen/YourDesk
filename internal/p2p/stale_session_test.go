package p2p

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestStaleSessionYieldsOnlyWhenContendedAndDisconnected(t *testing.T) {
	var disconnected atomic.Bool
	done, contended, result := make(chan struct{}), make(chan struct{}), make(chan bool, 1)
	go func() { result <- waitStale(done, contended, disconnected.Load) }()
	waiting := func(reason string) {
		t.Helper()
		select {
		case <-result:
			t.Fatal(reason)
		case <-time.After(30 * time.Millisecond):
		}
	}
	for range 5 {
		contended <- struct{}{}
	}
	waiting("仍連著的工作階段被結束")
	disconnected.Store(true)
	waiting("沒有等候者就結束連線")
	contended <- struct{}{}
	if !<-result {
		t.Fatal("已中斷的工作階段沒有讓出名額")
	}

	disconnected.Store(false)
	go func() { result <- waitStale(done, contended, disconnected.Load) }()
	close(done)
	if <-result {
		t.Fatal("正常結束被當成失效")
	}
}

func TestConnectedPeerSurvivesContention(t *testing.T) {
	a, b := clipboardTestPeers(t, nil)
	clipboardEventually(t, func() bool { return a.SupportsCommand("ping") && b.SupportsCommand("ping") })
	contended := make(chan struct{})
	go a.yieldWhenStale(contended)
	for range 5 {
		contended <- struct{}{}
	}
	select {
	case <-a.Done():
		t.Fatal("正常連線被結束")
	case <-time.After(100 * time.Millisecond):
	}
}
