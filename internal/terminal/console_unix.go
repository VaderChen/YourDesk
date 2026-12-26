//go:build darwin || linux

package terminal

import (
	"github.com/creack/pty"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"

	"yourdesk/internal/runtimeenv"
)

type unixConsole struct {
	*os.File
	cmd    *exec.Cmd
	once   sync.Once
	exited atomic.Bool
}

func supported() bool { return true }

var restoreSignals sync.Once

// useDefaultSignals 讓 Shell 以預設方式處理中斷與掛斷。以 nohup 或在指令檔中背景啟動時，這兩個訊號
// 會被忽略，並由所有子程序繼承：Ctrl+C 可能無效，關閉命令列後前景程式也會繼續執行。
// 改由本程序接收後，子程序就會恢復預設；收到的訊號不處理，本程序仍與忽略時相同。
func useDefaultSignals() {
	restoreSignals.Do(func() {
		for _, s := range []os.Signal{syscall.SIGINT, syscall.SIGHUP} {
			if signal.Ignored(s) {
				signal.Notify(make(chan os.Signal, 1), s)
			}
		}
	})
}

func start(cols, rows int) (console, error) {
	shell := os.Getenv("SHELL")
	if !filepath.IsAbs(shell) {
		shell = "/bin/sh"
	}
	cmd := exec.Command(shell, "-l")
	cmd.Dir, _ = os.UserHomeDir()
	cmd.Env = append(runtimeenv.WithUTF8(os.Environ()), "TERM=xterm-256color", "COLORTERM=truecolor")
	useDefaultSignals()
	f, e := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if e != nil {
		return nil, e
	}
	return &unixConsole{File: f, cmd: cmd}, nil
}
func (c *unixConsole) Resize(cols, rows int) error {
	return pty.Setsize(c.File, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}
func (c *unixConsole) Wait() error { err := c.cmd.Wait(); c.exited.Store(true); return err }
func (c *unixConsole) Close() error {
	c.once.Do(func() {
		if !c.exited.Load() {
			_ = syscall.Kill(-c.cmd.Process.Pid, syscall.SIGKILL)
		}
		c.File.Close()
	})
	return nil
}
