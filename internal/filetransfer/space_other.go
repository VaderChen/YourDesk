//go:build !darwin && !linux && !windows

package filetransfer

import (
	"errors"
	"os"
)

func queryAvailableSpace(*os.Root, uint64) (uint64, bool) { return 0, false }

// NoSpace 判斷寫入失敗是否因為空間用完。
func NoSpace(err error) bool { return errors.Is(err, ErrNoSpace) }
