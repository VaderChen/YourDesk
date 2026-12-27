package filetransfer

import (
	"os"

	"yourdesk/internal/agentremote"
	"yourdesk/internal/p2p"
)

// ErrNoSpace 以代碼傳回連線端，畫面才能說明真正的原因。
var ErrNoSpace error = &p2p.CommandError{Code: agentremote.CodeNoSpace, Message: "目的磁碟空間不足"}

var availableSpace = queryAvailableSpace // 測試可替換。

// EnsureSpace 在傳送前確認目的磁碟放得下，避免塞滿磁碟後才失敗。
// 無法得知剩餘空間時（部分網路或虛擬磁碟）仍照常傳送，由寫入結果決定。
func EnsureSpace(directory *os.Root, size int64) error {
	if size <= 0 {
		return nil
	}
	if free, known := availableSpace(directory, uint64(size)); known && free < uint64(size) {
		return ErrNoSpace
	}
	return nil
}
