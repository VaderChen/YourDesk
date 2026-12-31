//go:build !darwin || ios

package ui

import "time"

// 其他平台與上游相同（YourDesk）。
const (
	maxSkipCount     = 4
	resizedSkipCount = 0
)

func sleep(d time.Duration) { time.Sleep(d) }
