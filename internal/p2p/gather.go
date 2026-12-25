package p2p

import (
	"context"
	"net/netip"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	// 查到對外位址後，再等其他查詢伺服器的時間。任一伺服器沒有回應時，不必等到函式庫的 5 秒逾時。
	gatherGrace = 200 * time.Millisecond
	// 完全沒有回應時的上限。使用者正在等待連線，2 秒內已送出 3 次查詢；
	// 被控端則在連線前預先查詢，不受此限。
	viewerGatherLimit = 2 * time.Second
	hostGatherLimit   = 10 * time.Second
)

// gatherWatch 判斷何時已有足以連線的位址；須在 SetLocalDescription 之前建立。
type gatherWatch struct {
	complete  <-chan struct{}
	reflexive chan struct{}
}

func watchGather(pc *webrtc.PeerConnection) *gatherWatch {
	w := &gatherWatch{complete: webrtc.GatheringCompletePromise(pc), reflexive: make(chan struct{})}
	var once sync.Once
	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		switch c.Typ {
		case webrtc.ICECandidateTypeRelay:
			_ = pc.Close()
		case webrtc.ICECandidateTypeSrflx:
			// 只有 IPv4 需要對外位址才能穿越路由器；IPv6 先回覆時仍要等 IPv4。
			if ip, err := netip.ParseAddr(c.Address); err == nil && ip.Unmap().Is4() {
				once.Do(func() { close(w.reflexive) })
			}
		}
	})
	return w
}

// wait 返回後，尚未完成的查詢仍在背景繼續，之後查到的位址只供本機使用。
func (w *gatherWatch) wait(ctx context.Context, limit time.Duration) error {
	timeout := time.NewTimer(limit)
	defer timeout.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-w.complete:
		return nil
	case <-timeout.C:
		return nil
	case <-w.reflexive:
	}
	grace := time.NewTimer(gatherGrace)
	defer grace.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-w.complete:
	case <-grace.C:
	}
	return nil
}
