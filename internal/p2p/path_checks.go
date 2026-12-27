package p2p

import (
	"fmt"
	"time"

	"github.com/pion/webrtc/v4"
)

// 被控端套用 answer 後，提早查看路徑的時間點。函式庫每 200 ms 才查看一次，而有多個網路介面時
// （VPN、虛擬機器、有線與無線並用），路徑接通後通常要等到下一次查看才會選用。間隔逐次拉長，
// 使額外等待不超過往返時間的一半左右；310 ms 緊接在經路由器的路徑可被選用之後。
var earlyPathChecks = []time.Duration{10, 25, 50, 85, 130, 190, 260, 310, 400, 500}

// hastenPath 在連線接通前依序觸發查看；此時尚無回應的路徑也會再試一次，掉封包時能更快恢復。
// 函式庫沒有提供查看的方法，但加入對端位址時會立刻查看。TCP 位址不會產生任何路徑（本程式只用
// UDP），因此只有觸發的作用；內容重複時會被略過，所以每次使用不同的連接埠。
func hastenPath(pc *webrtc.PeerConnection, done <-chan struct{}) {
	start := time.Now()
	timer := time.NewTimer(0)
	defer timer.Stop()
	<-timer.C
	for i, at := range earlyPathChecks {
		timer.Reset(time.Until(start.Add(at * time.Millisecond)))
		select {
		case <-done:
			return
		case <-timer.C:
		}
		if state := pc.ICEConnectionState(); state != webrtc.ICEConnectionStateNew && state != webrtc.ICEConnectionStateChecking {
			return
		}
		if pc.AddICECandidate(webrtc.ICECandidateInit{Candidate: fmt.Sprintf("candidate:1 1 tcp 1 127.0.0.1 %d typ host tcptype passive", i+1)}) != nil {
			return
		}
	}
}
