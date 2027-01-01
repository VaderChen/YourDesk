package p2p

import (
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
	"github.com/pion/webrtc/v4"
)

// 與桌面版相同：兩端每 2 秒檢查一次使用中的路徑，連續三次沒有收到才視為中斷。
const pathSilence = 7 * time.Second

// pathFollower 是桌面版 pathFailover 中檢視端的部分。宣告支援後，被控端會維持連線時打通的其他路徑，並在
// 使用中的路徑不通時要求改走其中一條；要求由函式庫處理。路徑完全中斷、收不到要求時，由這裡自行改道。
//
// 手機只有一個網路時仍然有用：跨網路連線時，兩端各有數個經路由器打通的連接埠，只有單一連線被封住時可以
// 改走另一條。路由器只接受曾經送往的位址時，被控端臨時更換的連接埠無法送達手機，這是唯一的出路。
type pathFollower struct {
	now func() time.Time

	mu       sync.Mutex
	selected pathEnds
	heard    time.Time // 最近一次由使用中的路徑收到檢查；尚未接通時為零值。
}

// pathEnds 辨識一條路徑；兩端都是 ICE 位址。
type pathEnds struct {
	local, remote         string
	localPort, remotePort int
}

func newPathFollower() *pathFollower { return &pathFollower{now: time.Now} }

// apply 須在建立 PeerConnection 前呼叫。
func (f *pathFollower) apply(settings *webrtc.SettingEngine) {
	settings.SetICEBindingRequestHandler(func(_ *stun.Message, local, remote ice.Candidate, _ *ice.CandidatePair) bool {
		return f.request(pathEnds{local.Address(), remote.Address(), local.Port(), remote.Port()})
	})
}

// request 在收到已驗證的路徑檢查時呼叫，返回 true 表示改用這條路徑。
func (f *pathFollower) request(path pathEnds) bool {
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.heard.IsZero() {
		return false
	}
	silent := now.Sub(f.heard)
	if path == f.selected {
		f.heard = now
		return false
	}
	if silent < pathSilence {
		return false
	}
	f.selected, f.heard = path, now
	slog.Warn("原網路路徑已中斷，改用另一條路徑", "silent", silent.Round(time.Millisecond))
	return true
}

// use 記錄目前使用的路徑，返回是否為接通後的改道。
func (f *pathFollower) use(path pathEnds) (moved bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	moved = !f.heard.IsZero()
	f.selected, f.heard = path, f.now()
	return moved
}

// followPaths 須在建立連線前呼叫。
func (p *Peer) followPaths() {
	p.paths = newPathFollower()
	p.stall.notify = p.public.silent.stalled
}

// watchPath 記錄使用中的路徑；改道後往返時間可能不同，須重新量測。
func (p *Peer) watchPath(pc *webrtc.PeerConnection) {
	if p.paths == nil {
		return
	}
	pc.SCTP().Transport().ICETransport().OnSelectedCandidatePairChange(func(pair *webrtc.ICECandidatePair) {
		if pair == nil || pair.Local == nil || pair.Remote == nil || !p.reach(pc) {
			return
		}
		moved := p.paths.use(pathEnds{pair.Local.Address, pair.Remote.Address, int(pair.Local.Port), int(pair.Remote.Port)})
		p.public.silent.use(socketPort(pair.Local), pair.Remote.Address, int(pair.Remote.Port), func() bool { return p.SupportsCommand("ping") }, time.Now())
		p.pathDelay.reset()
		if moved {
			go p.resumeOnPath(pc)
		}
	})
}

// socketPort 是本機實際使用的連接埠；經路由器查得的位址，對外的連接埠與本機不同。
func socketPort(local *webrtc.ICECandidate) int {
	if local.RelatedPort != 0 {
		return int(local.RelatedPort)
	}
	return int(local.Port)
}

// resumeOnPath 在改道後呼叫。被控端收到手機在新路徑送出的檢查才會跟著改道；加入無法連線的位址會使函式庫
// 立即檢查一次，不必等到下一次定期檢查（最久 2 秒）。
func (p *Peer) resumeOnPath(pc *webrtc.PeerConnection) {
	_ = pc.AddICECandidate(webrtc.ICECandidateInit{Candidate: fmt.Sprintf("candidate:1 1 tcp 1 127.0.0.1 %d typ host tcptype passive", p.pathMoves.Add(1))})
	p.exposeLoss()
}
