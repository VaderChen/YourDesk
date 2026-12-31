//go:build !darwin || !cgo

package main

import "time"

func showNativeCursor() {}

func pollNativePointer()                      {}
func preciseScroll() bool                     { return false }
func takeLocalInput() bool                    { return true }
func setEventWait(time.Duration)              {}
func setSleepInterrupt(<-chan struct{})       {}
func nativePointer() (float64, float64, bool) { return 0, 0, false }
