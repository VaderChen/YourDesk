package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	retry "yourdesk/internal/reconnect"
)

// 重連都失敗時，須能說明最後一次的原因；一般的網路錯誤不可蓋掉原本的斷線提示。
func TestReconnectFailureReason(t *testing.T) {
	const busy = "遠端電腦正由另一台裝置連線中，請稍後再試。"
	for _, tc := range []struct {
		last error
		want string
	}{
		{endedBeforePicture(busy), busy},
		{endedBeforePicture(""), ""},
		{context.DeadlineExceeded, ""},
	} {
		synctest.Test(t, func(t *testing.T) {
			attempts := 0
			err := retry.Run(t.Context(), func(context.Context) (int, error) { return 0, nil }, func(context.Context, int) error {
				if attempts++; attempts < retry.Attempts {
					return errors.New("offline")
				}
				return tc.last
			})
			if got := knownReason(err); got != tc.want {
				t.Fatalf("%v：%q", tc.last, got)
			}
		})
	}
}
