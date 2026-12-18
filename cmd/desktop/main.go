// YourDesk 發行版入口：從執行檔所在目錄啟動原生 Client UI。
package main

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"yourdesk/internal/childprocess"
)

func main() {
	executable, err := os.Executable()
	if err != nil {
		reportLaunchFailure(err)
		os.Exit(1)
	}
	name := "yourdesk-client"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	args := append([]string{"-ui", "-signal", "wss://desktop.mars-cloud.com:8080/ws"}, os.Args[1:]...)
	path := filepath.Join(filepath.Dir(executable), name)
	if runtime.GOOS == "darwin" {
		// 讓 Finder 啟動的程序直接成為主視窗，保留單一 Dock 身分與重新開啟事件。
		err = syscall.Exec(path, append([]string{path}, args...), os.Environ())
	} else {
		child := childprocess.Command(path, args...)
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		err = child.Run()
	}
	if err != nil {
		reportLaunchFailure(err)
		os.Exit(1)
	}
}
