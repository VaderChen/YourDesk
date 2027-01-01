package reconnect

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func dialed(context.Context) (int, error) { return 0, nil }

func TestThreeFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		count := 0
		failure := errors.New("offline")
		err := Run(context.Background(), dialed, func(context.Context, int) error { count++; return failure })
		if count != 3 || !errors.Is(err, failure) {
			t.Fatalf("attempts=%d err=%v", count, err)
		}
	})
}
func TestSuccessStopsRetries(t *testing.T) {
	for success := 1; success <= 3; success++ {
		synctest.Test(t, func(t *testing.T) {
			count := 0
			err := Run(context.Background(), dialed, func(context.Context, int) error {
				count++
				if count == success {
					return nil
				}
				return errors.New("offline")
			})
			if err != nil || count != success {
				t.Fatalf("attempts=%d err=%v", count, err)
			}
		})
	}
}
func TestCancelDuringDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(time.Second, cancel)
		err := Run(ctx, func(context.Context) (int, error) { t.Fatal("attempt after cancellation"); return 0, nil }, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}
func TestAttemptTimeoutAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		count := 0
		start := time.Now()
		err := Run(context.Background(), dialed, func(ctx context.Context, _ int) error { count++; <-ctx.Done(); return ctx.Err() })
		if count != 3 || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 105*time.Second {
			t.Fatalf("attempts=%d elapsed=%v err=%v", count, time.Since(start), err)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		count := 0
		time.AfterFunc(3*time.Second, cancel)
		err := Run(ctx, dialed, func(ctx context.Context, _ int) error { count++; <-ctx.Done(); return ctx.Err() })
		if count != 1 || !errors.Is(err, context.Canceled) {
			t.Fatalf("attempts=%d err=%v", count, err)
		}
	})
}

// 離線時撥號立即失敗；三次重連仍須保留完整期限，網路恢復後立即接上，即使恢復時期限將盡或正在兩次重連之間。
func TestRestoredNetworkConnectsPromptly(t *testing.T) {
	offline := errors.New("network is unreachable")
	const handshake = 3 * time.Second
	for restored := time.Second; restored <= 110*time.Second; restored += 500 * time.Millisecond {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			err := Run(context.Background(), func(context.Context) (int, error) {
				if time.Since(start) < restored {
					return 0, offline
				}
				return 7, nil
			}, func(ctx context.Context, value int) error {
				if value != 7 {
					t.Fatal("未收到撥號的結果")
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(handshake):
					return nil
				}
			})
			elapsed := time.Since(start)
			if restored <= 100*time.Second && (err != nil || elapsed-restored > dialInterval+handshake) {
				t.Fatalf("%v 時恢復，%v 後才接上：%v", restored, elapsed-restored, err)
			}
			if restored > 105*time.Second && (!errors.Is(err, offline) || elapsed != 105*time.Second) {
				t.Fatalf("持續離線應在 105 秒結束並保留原因：%v %v", elapsed, err)
			}
		})
	}
}

// 已連上信令卻無法建立連線時仍逐次拉長間隔，讓被控端有時間釋放前一條連線。
func TestRefusedConnectionsKeepSpacing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		_ = Run(context.Background(), dialed, func(context.Context, int) error { return errors.New("busy") })
		if elapsed := time.Since(start); elapsed != 15*time.Second {
			t.Fatal(elapsed)
		}
	})
}

func TestDialStopsOnCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(5*time.Second, cancel)
		calls := 0
		err := Run(ctx, func(context.Context) (int, error) { calls++; return 0, errors.New("offline") }, nil)
		if !errors.Is(err, context.Canceled) || calls != 2 {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
	})
}
