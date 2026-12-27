package core

import (
	"context"
	"errors"
	"testing"

	"yourdeskandroid/core/internal/p2p"
)

// 被控端回報逾期時尚未執行，重試後即可繼續；其他錯誤不重試，且次數有上限。
func TestTerminalRetriesExpiredCalls(t *testing.T) {
	for _, test := range []struct {
		code, message   string
		failures, calls int
		fails           bool
	}{{"expired", "", 2, 3, false}, {"expired", "", 99, expiredAttempts, true}, {"failed", "", 1, 1, true}, {"failed", "遠端連線已結束", 1, 2, false}} {
		calls := 0
		_, err := callTerminal(context.Background(), func() (p2p.CommandResponse, error) {
			if calls++; calls <= test.failures {
				return p2p.CommandResponse{Code: test.code, Error: test.message}, errors.New(test.code)
			}
			return p2p.CommandResponse{}, nil
		})
		if calls != test.calls || (err != nil) != test.fails {
			t.Errorf("%s 失敗 %d 次：呼叫 %d 次，%v", test.code, test.failures, calls, err)
		}
	}
}
