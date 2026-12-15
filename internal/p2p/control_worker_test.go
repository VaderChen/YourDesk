package p2p

import (
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"yourdesk/internal/eventqueue"
)

func TestControlWorkerStallWithoutQueueOverflow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		done, release := make(chan struct{}), make(chan struct{})
		inbox := eventqueue.New(1, CanCoalesceMoves)
		var failures atomic.Int32
		go new(Peer).runControlWorker(done, inbox, func(Control) { <-release }, func() { failures.Add(1); close(done) })
		inbox.Push(Control{Type: "key"}, 0)
		synctest.Wait()
		time.Sleep(29 * time.Second)
		synctest.Wait()
		if failures.Load() != 0 {
			t.Fatal("premature timeout")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if failures.Load() != 1 {
			t.Fatal("blocked worker not detected")
		}
		close(release)
		synctest.Wait()
	})
}

func TestControlWorkerIdleAndRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		done := make(chan struct{})
		defer close(done)
		inbox := eventqueue.New(1, CanCoalesceMoves)
		var completed atomic.Int32
		go new(Peer).runControlWorker(done, inbox, func(Control) { time.Sleep(5 * time.Second); completed.Add(1) }, func() { t.Error("healthy worker declared stalled") })
		for range 3 {
			inbox.Push(Control{Type: "key"}, 0)
			time.Sleep(10 * time.Second)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if completed.Load() != 3 {
			t.Fatal("events lost")
		}
	})
}

func TestControlWorkerCancellationDuringHandler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		done, release := make(chan struct{}), make(chan struct{})
		inbox := eventqueue.New(1, CanCoalesceMoves)
		go new(Peer).runControlWorker(done, inbox, func(Control) { <-release }, func() { t.Error("timeout after cancellation") })
		inbox.Push(Control{Type: "key"}, 0)
		synctest.Wait()
		close(done)
		time.Sleep(time.Minute)
		close(release)
		synctest.Wait()
	})
}
