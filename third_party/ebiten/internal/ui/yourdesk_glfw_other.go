//go:build !android && !darwin && !js && !nintendosdk && !playstation5

package ui

import "github.com/hajimehoshi/ebiten/v2/internal/thread"

// 其他平台與上游相同（YourDesk）。
type roundState struct {
	focused       bool
	monitor       *Monitor
	width, height int
}

func (u *UserInterface) wrapMainThread(t thread.Thread) thread.Thread { return t }

func (u *UserInterface) callRound(f func() *Monitor) { u.mainThread.Call(func() { f() }) }

func (u *UserInterface) inputUpdated() bool { return false }
