package p2p

import (
	"net"
	"net/netip"
	"testing"
	"time"
)

// 送出的資料久未獲得確認時，即使仍收到重送的資料也停止回覆；獲得確認後恢復。
func TestSilentPathIgnoresChecksWhenUnconfirmed(t *testing.T) {
	now := time.Unix(1000, 0)
	address := func(s string) net.Addr { return net.UDPAddrFromAddrPort(netip.MustParseAddrPort(s)) }
	s := &silentPath{}
	s.use(5000, "203.0.113.1", 6000, func() bool { return true }, now)
	// run 每 0.5 秒收到一次檢查，期間一直收到資料；返回停滯多久後開始不回覆，10 秒內都回覆時為 0。
	run := func(since time.Time, progress, checks bool) time.Duration {
		for start := now; now.Sub(start) < 10*time.Second; {
			for range 10 {
				if now = now.Add(50 * time.Millisecond); progress {
					since = now.Add(-200 * time.Millisecond)
				}
				s.stalled(now.Sub(since), now)
			}
			s.heard()
			if checks && s.ignores(address("10.0.0.2:5000"), address("203.0.113.1:6000"), now) {
				return now.Sub(since)
			}
		}
		return 0
	}
	if d := run(now, false, true); d < unconfirmedLimit || d > unconfirmedLimit+time.Second {
		t.Fatalf("停滯 %v 後才停止回覆", d)
	}
	if run(now, true, true) != 0 {
		t.Fatal("持續有進展仍不回覆")
	}
	since := now
	if run(since, false, false); s.ignores(address("10.0.0.2:5000"), address("203.0.113.1:6000"), now) {
		t.Fatal("整條路徑中斷後，第一次檢查就不回覆")
	}
	if run(since, false, true) == 0 {
		t.Fatal("沒有停止回覆")
	}
	s.use(5000, "203.0.113.1", 6000, func() bool { return true }, now)
	moved := now
	for run(since, false, true) == 0 {
	}
	if d := now.Sub(moved); d < followLimit+unconfirmedLimit || d > followLimit+unconfirmedLimit+time.Second {
		t.Fatalf("改道 %v 後又停止回覆，沒有等候對端跟上", d)
	}
	now = now.Add(time.Second) // 已獲得確認，不再回報。
	s.heard()
	if s.ignores(address("10.0.0.2:5000"), address("203.0.113.1:6000"), now) {
		t.Fatal("獲得確認後沒有恢復回覆")
	}
}

// 沒有資料、檢查卻持續送達時才停止回覆；收到資料、整條路徑中斷或對端不會定期詢問時都照常回覆。
func TestSilentPathIgnoresChecksWithoutData(t *testing.T) {
	now := time.Unix(1000, 0)
	address := func(s string) net.Addr { return net.UDPAddrFromAddrPort(netip.MustParseAddrPort(s)) }
	local, remote, other := address("10.0.0.2:5000"), address("203.0.113.1:6000"), address("203.0.113.1:6001")
	asked := true
	s := &silentPath{}
	check := func(from net.Addr) bool { return s.ignores(local, from, now) }
	pass := func(d time.Duration) { now = now.Add(d) }
	// run 每 2 秒收到一次檢查，返回多久後開始不回覆；30 秒內都回覆時為 0。
	run := func(data bool) time.Duration {
		for start := now; now.Sub(start) < 30*time.Second; {
			pass(2 * time.Second)
			if data {
				s.heard()
			}
			if check(remote) {
				return now.Sub(start)
			}
			if check(other) {
				t.Fatal("沒有回覆其他路徑的檢查")
			}
		}
		return 0
	}
	if run(false) != 0 {
		t.Fatal("接通前就不回覆")
	}
	s.use(5000, "203.0.113.1", 6000, func() bool { return asked }, now)
	if run(true) != 0 {
		t.Fatal("有資料仍不回覆")
	}
	if d := run(false); d < pathSilence || d > pathSilence+3*time.Second {
		t.Fatalf("沒有資料時 %v 後才停止回覆", d)
	}
	if pass(time.Second); !check(remote) || check(other) || s.ignores(address("10.0.0.2:5001"), remote, now) {
		t.Fatal("應只停止回覆使用中的路徑")
	}
	s.heard()
	if check(remote) {
		t.Fatal("收到資料後沒有恢復回覆")
	}
	// 整條路徑中斷時檢查也收不到；恢復後的第一次檢查須回覆。
	pass(20 * time.Second)
	if check(remote) {
		t.Fatal("中斷恢復後沒有回覆")
	}
	// 改道後重新計算。
	if run(false) == 0 {
		t.Fatal("沒有停止回覆")
	}
	s.use(5000, "::ffff:203.0.113.1", 6001, func() bool { return asked }, now)
	if check(remote) || check(other) {
		t.Fatal("改道後沒有重新計算")
	}
	for range 7 { // 等候對端跟上，再加上沒有資料的時間。
		if pass(2 * time.Second); check(other) {
			t.Fatal("沒有等候對端跟上")
		}
	}
	if pass(2 * time.Second); !check(other) {
		t.Fatal("改道後的路徑同樣不通，卻照常回覆")
	}
	s.use(5000, "203.0.113.1", 6000, func() bool { return asked }, now)
	asked = false
	if run(false) != 0 {
		t.Fatal("對端不會定期詢問時仍停止回覆")
	}
	asked = true
	s.use(5000, "host.local", 6000, func() bool { return asked }, now)
	if run(false) != 0 {
		t.Fatal("無法辨識路徑時仍停止回覆")
	}
}
