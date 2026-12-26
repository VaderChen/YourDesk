//go:build darwin || linux

package terminal

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// testShell 直接操作虛擬終端機，不經過 P2P。
type testShell struct {
	*testing.T
	console
	received chan string
	output   string
}

func openTestShell(t *testing.T) *testShell {
	t.Helper()
	c, err := start(100, 24)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	go func() { _ = c.(*unixConsole).Wait() }()
	s := &testShell{T: t, console: c, received: make(chan string, 256)}
	go func() {
		defer close(s.received)
		buffer := make([]byte, 4096)
		for {
			n, err := c.Read(buffer)
			if n > 0 {
				s.received <- string(buffer[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	s.send("printf 'READY_%s\\n' OK\r")
	s.expect("READY_OK")
	return s
}

func (s *testShell) send(text string) {
	s.Helper()
	if _, err := s.console.Write([]byte(text)); err != nil {
		s.Fatal(err)
	}
}

func (s *testShell) until(limit time.Duration, done func() bool) bool {
	deadline := time.After(limit)
	for !done() {
		select {
		case data, ok := <-s.received:
			if !ok {
				return done()
			}
			s.output += data
		case <-deadline:
			return false
		}
	}
	return true
}

func (s *testShell) expect(text string) {
	s.Helper()
	if !s.until(15*time.Second, func() bool { return strings.Contains(s.output, text) }) {
		s.Fatalf("沒有出現 %q：%q", text, s.output)
	}
}

// 從 Finder、登入項目或系統服務啟動的被控端沒有語系設定。
func TestShellHandlesUnicodeWithoutLocale(t *testing.T) {
	for _, shell := range []string{"/bin/bash", "/bin/zsh"} {
		if _, err := os.Stat(shell); err != nil {
			continue
		}
		t.Run(filepath.Base(shell), func(t *testing.T) {
			t.Setenv("SHELL", shell)
			t.Setenv("HOME", t.TempDir()) // 不受使用者的 Shell 設定影響。
			for _, name := range []string{"LANG", "LC_ALL", "LC_CTYPE"} {
				t.Setenv(name, "")
			}
			directory := t.TempDir()
			if err := os.WriteFile(filepath.Join(directory, "報告檔案.txt"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			s := openTestShell(t)
			s.output = ""
			const text = "測試✓日本語한글é"
			s.send("echo " + text)
			s.expect(text) // 尚未按 Enter，這是輸入時的顯示。
			s.output = ""
			s.send("\r")
			s.expect(text)
			s.output = ""
			s.send("cd '" + directory + "'; ls\r")
			s.expect("報告檔案.txt")
		})
	}
}

// 以 nohup 或在指令檔中背景啟動的被控端會忽略這兩個訊號，遠端命令列不可受影響。
func TestShellSignalsWhenHostIgnoresThem(t *testing.T) {
	const helper = "YOURDESK_TEST_IGNORED_SIGNALS"
	if os.Getenv(helper) == "" {
		// 訊號設定屬於整個程序，因此另開程序測試，不影響其他測試。
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		// macOS 的 /bin/sh 會清除 DYLD_*，由 env 在最後一步重新設定。
		command := exec.Command("/bin/sh", "-c", `trap "" INT HUP; exec /usr/bin/env "$@"`, "sh",
			"DYLD_LIBRARY_PATH="+os.Getenv("DYLD_LIBRARY_PATH"), helper+"=1", "SHELL=/bin/sh",
			executable, "-test.v", "-test.run=^TestShellSignalsWhenHostIgnoresThem$")
		out, err := command.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "--- PASS: TestShellSignalsWhenHostIgnoresThem") {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	if !signal.Ignored(syscall.SIGINT) || !signal.Ignored(syscall.SIGHUP) {
		t.Fatal("測試程序沒有忽略訊號")
	}
	s := openTestShell(t)
	started := regexp.MustCompile(`PID=(\d+)\s`)
	run := func() int {
		t.Helper()
		s.output = ""
		s.send("/bin/sh -c 'echo PID=$$; exec sleep 60'\r")
		if !s.until(15*time.Second, func() bool { return started.MatchString(s.output) }) {
			t.Fatalf("前景程式沒有啟動：%q", s.output)
		}
		pid, _ := strconv.Atoi(started.FindStringSubmatch(s.output)[1])
		t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
		return pid
	}

	run()
	interrupted := false
	for range 10 { // Shell 正在處理中斷時可能丟棄緊接著的輸入，因此沒有成功就再按一次。
		time.Sleep(150 * time.Millisecond)
		s.send("\x03")
		time.Sleep(150 * time.Millisecond)
		s.send("printf 'INTERRUPT_%s\\n' OK\r")
		if interrupted = s.until(time.Second, func() bool { return strings.Contains(s.output, "INTERRUPT_OK") }); interrupted {
			break
		}
	}
	if !interrupted {
		t.Fatal("Ctrl+C 沒有中斷前景程式")
	}

	pid := run()
	for _, ignored := range []syscall.Signal{syscall.SIGINT, syscall.SIGHUP} { // 本程序仍須忽略。
		if err := syscall.Kill(os.Getpid(), ignored); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(100 * time.Millisecond)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("關閉命令列後，前景程式仍在執行")
		}
	}
}
