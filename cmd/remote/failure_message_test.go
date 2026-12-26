package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
)

// 說明須對應實際原因，且介面有翻譯；網路問題不可說成對方版本過舊。
func TestFailureMessages(t *testing.T) {
	data, err := os.ReadFile("../../internal/clientui/web/translations.json")
	if err != nil {
		t.Fatal(err)
	}
	var translations map[string]json.RawMessage
	if err := json.Unmarshal(data, &translations); err != nil {
		t.Fatal(err)
	}
	const blocked = "已找到遠端裝置，但加密連線未能建立。請確認防火牆設定後重試。"
	const ended = "遠端連線已結束，請確認網路與遠端裝置後重試。"
	const files = "對方尚未支援檔案傳輸，請更新對方的 YourDesk 後再試。"
	for _, test := range []struct {
		err     error
		tailcat bool
		want    string
	}{
		{setupError(blocked), false, blocked},
		{setupError(blocked), true, blocked},
		{setupError(""), false, ended},
		{fmt.Errorf("開啟檔案視窗：%w", userError(files)), false, files},
		{errors.New("signaling: refused"), false, "無法完成連線服務握手，請檢查網路與遠端 Client 狀態。"},
		{errors.New("未知"), false, "遠端連線失敗，請確認遠端 Client 與網路狀態後再試。"},
		{errors.New("時間超出"), false, "遠端握手資料已過期，請重新啟動遠端 Client，並確認雙方系統時間正確。"},
		{context.DeadlineExceeded, false, "等待遠端握手逾時；Client 已註冊，但尚未完成連線。請更新或重新啟動遠端 Client 後再試。"},
		{errors.New("未知"), true, "遠端連線失敗，請確認遠端 Client 與網路狀態後再試。 對方可能尚未支援 Tailcat，請更新對方的 YourDesk，或關閉 Tailcat 後重試。"},
	} {
		got := failureMessage(test.err, test.tailcat)
		if got != test.want {
			t.Errorf("%v：顯示 %q，預期 %q", test.err, got, test.want)
		}
		if translations[got] == nil {
			t.Errorf("沒有翻譯：%q", got)
		}
	}
}
