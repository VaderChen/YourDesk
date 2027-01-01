package p2p

import (
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// silentChecks 是資料不通的期間至少要收到幾次檢查。檢查也同時中斷時是整條路徑不通，恢復後資料會
	// 隨即送達，不可在第一次檢查時就認為只有資料不通。
	silentChecks = 3
	// unconfirmedLimit 是送出的資料多久沒有獲得確認就視為不通。停滯期間持續送出極小的訊息（stallProbe），
	// 路徑正常時一次往返就會獲得確認。
	unconfirmedLimit = 4 * time.Second
	// followLimit 是檢視端自行改道後，已發行的被控端最久多久才會跟著改道：原路徑安靜 pathSilence 之後，再等
	// 下一次檢查（2 秒）。這段期間資料仍送往原路徑，不代表新的路徑不通。
	followLimit = pathSilence + 2*time.Second
)

// silentPath 讓檢視端對路徑檢查的回覆如實反映資料是否送達。使用中的連線被封住時，每秒仍會通過少數封包；
// 若恰好都是檢查，兩端都會認為路徑正常而不改道，直到控制通道確認逾時才結束，約 40 秒。
//
// 檢查持續送達，資料卻不通時，不再回覆這條路徑的檢查；被控端得不到回覆便會比較其他路徑並要求改道，已發行的
// 被控端也適用。資料不通是指久未收到任何資料（被控端每 5 秒詢問一次），或送出的資料久未獲得確認。
type silentPath struct {
	data atomic.Bool // 上次檢查之後收到資料。

	mu     sync.Mutex
	port   int // 使用中的本機連接埠；0 表示尚未接通。
	remote netip.AddrPort
	asked  func() bool // 被控端是否會定期詢問；沒有定期詢問時，閒置期間本來就沒有資料。
	since  time.Time   // 最近一次確認有資料的時間。
	checks int         // 之後收到的檢查。
	muted  bool        // 已停止回覆。

	moved       time.Time // 開始使用這條路徑的時間；改道時包括等候對端跟上的時間。
	unconfirmed time.Time // 送出的資料由何時起沒有獲得確認，以及最近一次回報的時間。
	reported    time.Time
	unanswered  int // 之後收到的檢查。
}

// use 記錄使用中的路徑，重新計算沒有資料的時間。
func (s *silentPath) use(port int, remote string, remotePort int, asked func() bool, now time.Time) {
	address, err := netip.ParseAddr(remote)
	if err != nil {
		port = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.moved.IsZero() { // 接通後的改道。
		now = now.Add(followLimit)
	}
	s.port, s.remote, s.asked = port, probeKey(netip.AddrPortFrom(address, uint16(remotePort))), asked
	s.since, s.checks, s.muted = now, 0, false
	s.moved, s.unanswered = now, 0
}

// stalled 在送出的資料沒有進展時反覆呼叫，d 是已持續多久。
func (s *silentPath) stalled(d time.Duration, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if since := now.Add(-d); !since.Equal(s.unconfirmed) {
		s.unconfirmed, s.unanswered = since, 0
	}
	s.reported = now
}

// heard 在收到檢查以外的封包時呼叫。
func (s *silentPath) heard() {
	if !s.data.Load() {
		s.data.Store(true)
	}
}

// ignores 在收到檢查時呼叫，返回 true 表示不應回覆。
func (s *silentPath) ignores(local, from net.Addr, now time.Time) bool {
	socket, ok := local.(*net.UDPAddr)
	source, known := from.(*net.UDPAddr)
	if !ok || !known {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.port == 0 || socket.Port != s.port || probeKey(source.AddrPort()) != s.remote {
		return false
	}
	if s.data.Swap(false) {
		s.since, s.checks = now, 0
	} else {
		s.checks++
	}
	s.unanswered++
	received := s.checks < silentChecks || now.Sub(s.since) < pathSilence || !s.asked()
	// 停滯期間至少每 0.1 秒回報一次；超過一段時間沒有回報就是已獲得確認。
	waited := min(now.Sub(s.unconfirmed), now.Sub(s.moved))
	confirmed := s.unconfirmed.IsZero() || now.Sub(s.reported) > 250*time.Millisecond || s.unanswered < silentChecks || waited < unconfirmedLimit
	if received && confirmed {
		s.muted = false
		return false
	}
	if !s.muted {
		s.muted = true
		slog.Warn("使用中的路徑只通過檢查、資料不通，停止回覆讓對端改道", "received", received, "confirmed", confirmed)
	}
	return true
}
