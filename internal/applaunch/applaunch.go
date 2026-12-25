// Package applaunch 判斷程式是否由桌面圖示啟動，並提供發行版主介面的預設參數。
package applaunch

import "os"

// Variable 只寫在 macOS APP 的 Info.plist（LSEnvironment），由 LaunchServices 帶入。
// 從終端機或 launchd 直接執行同一個檔案時沒有此變數，仍照一般命令列參數處理。
const Variable = "YOURDESK_APP_LAUNCH"

// Arguments 是發行版主介面的啟動參數；extra 在後，可覆寫預設值。
func Arguments(extra []string) []string {
	return append([]string{"-ui", "-signal", "wss://desktop.mars-cloud.com:8080/ws"}, extra...)
}

// Resolve 回傳實際要處理的命令列。標記用過就移除，子程序不會誤認為自己也是主介面。
func Resolve(args []string) []string {
	marked := os.Getenv(Variable) != ""
	os.Unsetenv(Variable)
	if !marked || len(args) == 0 {
		return args
	}
	return append([]string{args[0]}, Arguments(args[1:])...)
}
