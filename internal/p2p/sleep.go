package p2p

import (
	"log/slog"
	"time"

	"github.com/pion/webrtc/v4"
	"yourdesk/internal/authlog"
)

// suspendLimit 是連線資料在停止執行多久之後不再可信：對方 30 秒收不到封包就結束連線，中央服務約 70 秒
// 沒有收到回應就移除註冊，路由器也可能已經忘記對外的埠。
const suspendLimit = 30 * time.Second

// suspended 判斷從 since 起是否比預定的時間多停了很久。睡眠期間單調時鐘是否前進因平台而異，因此比較實際時間；
// 手動調整時鐘也會符合，不可單獨據此結束正常的連線。
func suspended(since time.Time, planned time.Duration) bool {
	return wallClock().Sub(since.Round(0)) >= planned+suspendLimit
}

var wallClock = func() time.Time { return time.Now().Round(0) } // 測試可模擬睡眠。

const (
	sleepCheck = 5 * time.Second
	sleepGrace = 4 // 恢復後再檢查幾次；ICE 約 5 秒沒有收到封包才會判定中斷。
)

// leaveAfterSleep 在電腦從睡眠恢復後，確認收不到對方的封包就結束連線。Go 的計時在 macOS 睡眠期間暫停，
// ICE 恢復後還要等完整的 30 秒，但對方早已放棄；提早結束才能重新註冊或重新連線。
func (p *Peer) leaveAfterSleep() {
	if !goneAfterSleep(p.Done(), func() bool { return p.rtc().ICEConnectionState() == webrtc.ICEConnectionStateDisconnected }) {
		return
	}
	slog.Warn("電腦從睡眠恢復後已收不到對方的封包，結束連線")
	authlog.Event("session-slept", nil)
	p.markClosedReason(iceFailureMessage)
	_ = p.Close()
}

// goneAfterSleep 等到從睡眠恢復且對方已中斷時返回 true；連線自行結束時返回 false。
func goneAfterSleep(done <-chan struct{}, disconnected func() bool) bool {
	ticker := time.NewTicker(sleepCheck)
	defer ticker.Stop()
	for last, checks := wallClock(), 0; ; last = wallClock() {
		select {
		case <-done:
			return false
		case <-ticker.C:
		}
		if suspended(last, sleepCheck) {
			checks = sleepGrace
		} else if checks > 0 {
			checks--
		}
		if checks > 0 && disconnected() {
			return true
		}
	}
}
