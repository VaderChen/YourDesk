package streampipeline

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestConsumerOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got := make(chan int, 1000)
	c := NewConsumer(ctx, func(v int) { got <- v })
	defer c.Close()
	for i := 0; i < 1000; i++ {
		if !c.Submit(i) {
			t.Fatal("unexpected cancellation")
		}
	}
	for i := 0; i < 1000; i++ {
		select {
		case v := <-got:
			if v != i {
				t.Fatalf("got %d want %d", v, i)
			}
		case <-ctx.Done():
			t.Fatal("decode timeout")
		}
	}
}

func TestConsumerBackpressureAndClose(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	c := NewConsumer(ctx, func(v int) {
		if v != 1 {
			t.Errorf("queued frame decoded after cancellation: %d", v)
		}
		close(entered)
		<-release
	})
	defer c.Close()
	// Always unblock native work before deferred Close, even on a failing assertion.
	defer close(release)
	if !c.Submit(1) {
		t.Fatal("first submission")
	}
	<-entered
	if !c.Submit(2) {
		t.Fatal("second submission")
	}
	submitted := make(chan bool, 1)
	go func() { submitted <- c.Submit(3) }()
	select {
	case <-submitted:
		t.Fatal("more than two slots accepted")
	case <-time.After(20 * time.Millisecond):
	}
	closed := make(chan struct{})
	go func() { c.Close(); close(closed) }()
	select {
	case ok := <-submitted:
		if ok {
			t.Fatal("blocked submission accepted after close")
		}
	case <-ctx.Done():
		t.Fatal("submission did not unblock")
	}
	select {
	case <-closed:
		t.Fatal("close returned while decoding")
	default:
	}
	if c.Submit(4) {
		t.Fatal("accepted after close")
	}
}

func TestConsumerTrySubmitDropsWhenFull(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	var enteredOnce sync.Once
	c := NewConsumer(ctx, func(int) {
		enteredOnce.Do(func() { close(entered) })
		<-release
	})
	defer c.Close()
	if !c.TrySubmit(1) || !c.TrySubmit(2) {
		t.Fatal("first two submissions should occupy the bounded handoff")
	}
	<-entered
	if c.TrySubmit(3) {
		t.Fatal("full handoff must return false immediately")
	}
	close(release)
}

func TestConsumerTrySubmitHighPressure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	var enteredOnce sync.Once
	c := NewConsumer(ctx, func(int) {
		enteredOnce.Do(func() { close(entered) })
		<-release
	})
	defer c.Close()
	if !c.TrySubmit(1) || !c.TrySubmit(2) {
		t.Fatal("failed to fill handoff")
	}
	<-entered

	const attempts = 100_000
	done := make(chan int, 1)
	go func() {
		dropped := 0
		for i := 0; i < attempts; i++ {
			if !c.TrySubmit(i) {
				dropped++
			}
		}
		done <- dropped
	}()
	select {
	case dropped := <-done:
		if dropped != attempts {
			t.Fatalf("accepted %d submissions while consumer was blocked", attempts-dropped)
		}
	case <-time.After(time.Second):
		t.Fatal("TrySubmit blocked under sustained full-queue pressure")
	}
	close(release)
}

func TestBurstConsumerBoundsWaitingTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var got []int
		c := NewBurstConsumer(t.Context(), 8, 250*time.Millisecond, func(v int) {
			time.Sleep(100 * time.Millisecond)
			got = append(got, v)
		})
		defer c.Close()
		// 同時抵達的一批全部接受，超過容量才拒絕。
		for i := range 8 {
			if !c.TrySubmit(i) {
				t.Fatal("成批抵達被誤判為處理過慢", i)
			}
		}
		if c.TrySubmit(99) {
			t.Fatal("超過容量仍接受")
		}
		time.Sleep(210 * time.Millisecond) // 完成兩張，第三張等待 210 ms。
		if !c.TrySubmit(8) {
			t.Fatal("未達等待上限就拒絕")
		}
		time.Sleep(50 * time.Millisecond) // 第三張已等待 260 ms。
		if c.TrySubmit(99) {
			t.Fatal("處理過慢仍繼續累積延遲")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if len(got) != 9 {
			t.Fatal("已接受的項目遺失", got)
		}
		for i, v := range got {
			if v != i {
				t.Fatal("順序改變", got)
			}
		}
		if !c.TrySubmit(9) {
			t.Fatal("恢復閒置後仍拒絕")
		}
		time.Sleep(time.Second)
	})
}
