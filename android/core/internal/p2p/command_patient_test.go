package p2p

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/webrtc/v4"
)

// 網路停頓時，一般指令 5 秒後放棄；命令列的操作須等到恢復，否則遠端仍在執行的工作會隨之結束。
func TestPatientCommandSurvivesStall(t *testing.T) {
	for name, test := range map[string]struct{ relative, patient, answered bool }{
		"命令列":  {true, true, true},
		"一般指令": {true, false, false},
		"舊版對端": {false, true, false}, // 以絕對時間判斷期限，等待再久也只會收到逾期。
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &Peer{done: make(chan struct{}), control: new(webrtc.DataChannel)}
				p.commandsInit()
				p.commands.remote = CommandCapabilities{Version: CommandVersion, Methods: []string{"terminal.read"}, RelativeTimeout: test.relative}
				ctx, cancel := context.WithTimeout(context.Background(), 33*time.Second)
				defer cancel()
				call := p.CallCommandParams
				if test.patient {
					call = p.CallCommandPatient
				}
				time.AfterFunc(20*time.Second, func() {
					p.handleCommand(Control{Type: "command-response", CommandResponse: &CommandResponse{Version: CommandVersion, ID: 1, Result: json.RawMessage(`"ok"`)}})
				})
				started := time.Now()
				out, err := call(ctx, "terminal.read", nil)
				if test.answered != (err == nil && string(out.Result) == `"ok"`) {
					t.Fatalf("%v 後 %+v %v", time.Since(started), out, err)
				}
				if want := map[bool]time.Duration{true: 20 * time.Second, false: commandTimeout}[test.answered]; time.Since(started) != want {
					t.Fatalf("等待 %v，應為 %v", time.Since(started), want)
				}
				time.Sleep(time.Minute) // 讓尚未觸發的計時器結束。
			})
		})
	}
}
