package commandsession

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"yourdesk/internal/authlog"
	"yourdesk/internal/buildinfo"
	"yourdesk/internal/parentlink"
	"yourdesk/internal/peertransport"
)

// Argument 是主程式切換為此模式的第一個參數。遠端畫面的執行檔在進入 main 之前就會啟動繪圖引擎
// 並接上視窗系統；命令列與檔案傳輸都用不到，因此改由主程式的執行檔負責。
const Argument = "--command-session"

// Main 執行 Argument 之後的參數，並回傳程序的結束代碼。
func Main(args []string) int {
	authlog.Start(buildinfo.Current(), "viewer")
	flags := flag.NewFlagSet(Argument, flag.ContinueOnError)
	signalURL := flags.String("signal", "", "rendezvous WebSocket URL")
	room := flags.String("room", "", "pairing room")
	transport := flags.String("transport", "", "虛擬傳輸模式：空白為原生 UDP，tailcat 為實驗性 Tailcat")
	terminal := flags.Bool("terminal", false, "互動式遠端終端機")
	files := flags.Bool("file-transfer", false, "獨立檔案傳輸")
	// 主介面對每種連線都附上這些參數；此模式沒有視窗，也一律由管道取得密碼。
	flags.String("name", "", "")
	for _, name := range []string{"secret-stdin", "interactive-auth", "mcp-managed", "mcp-paused", "mcp-hidden"} {
		flags.Bool(name, false, "")
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	mode := peertransport.Mode(*transport)
	var err error
	switch {
	case *room == "":
		err = errors.New("必須提供 -room")
	case *terminal == *files:
		err = errors.New("必須在 -terminal 與 -file-transfer 之間擇一")
	default:
		err = Run(*signalURL, *room, mode, *files)
	}
	if err == nil || parentlink.QuitRequested() {
		return 0
	}
	parentlink.Emit("error", parentlink.Message(err, mode == peertransport.Tailcat))
	fmt.Fprintln(os.Stderr, "yourdesk:", err)
	return 1
}
