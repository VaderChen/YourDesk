package clipboard

import (
	"testing"

	"golang.org/x/sys/unix"
)

// 等同 Finder「取得資訊 → 已鎖定」。
func lockFile(t *testing.T, path string) func() {
	t.Helper()
	if err := unix.Chflags(path, unix.UF_IMMUTABLE); err != nil {
		t.Fatal(err)
	}
	return func() { _ = unix.Chflags(path, 0) }
}
