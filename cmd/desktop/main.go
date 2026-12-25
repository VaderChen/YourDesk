// YourDesk 發行版入口：從執行檔所在目錄啟動原生 Client UI。
package main

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"yourdesk/internal/applaunch"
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
	args := applaunch.Arguments(os.Args[1:])
	path := filepath.Join(filepath.Dir(executable), name)
	if runtime.GOOS == "darwin" {
		// APP 本身已直接啟動 Client；此入口只供直接執行與舊版更新程式的檔案檢查。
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
