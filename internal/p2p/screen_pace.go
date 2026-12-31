package p2p

import (
	"context"
	"errors"
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	// 閒置期間最多累積這麼久的額度，剛連線時也有這麼多。
	screenCredit = time.Second
	// 使用累積的額度時，未確認的資料由兩片開始，沒有排隊與遺失才逐步放寬到上限。
	screenBurstPiece = chunkSize + frameHeaderSize + 8
	screenBurstMin   = 2 * screenBurstPiece
	screenBurstMax   = 128 * 1024
	// 往返時間極短時，整張畫面會在發現遺失之前就全部送出，因此另外限制每秒的位元數。
	screenBurstRate = 96_000_000
	// 分片超過往返時間這麼久仍未確認，就視為線路已滿。約 25 Mbps 以下的線路光是傳送一片就會超過，
	// 因此維持平時的速度。
	screenBurstDelay = 10 * time.Millisecond
	screenBurstPoll  = time.Millisecond
	// 有些線路直接丟棄超速的封包，事前不會出現排隊。提早送出後這段時間內發生遺失，就恢復平時的速度，
	// 之後再嘗試；每次遺失都等待更久。
	screenBurstBlame = time.Second
	screenHoldMin    = time.Minute
	screenHoldMax    = 30 * time.Minute
)

// screenPacer 計算每個分片須等待的時間，讓長時間的平均不超過上限。整張更新的畫面一次就有數百 KB，
// 依平均速度逐片送出時，再快的網路也要等數百毫秒，因此以閒置期間累積的額度提早送出。
// 只由影像的傳送工作者使用。
type screenPacer struct {
	credit time.Duration // 尚未使用的傳輸時間；負值表示必須先等待。
	at     time.Time

	window  int       // 使用額度時，可以有多少未確認的資料。
	widened time.Time // 上次放寬 window 的時間。
	next    time.Time // 下一片可以提早送出的時間。

	used   time.Time     // 上次提早送出的時間。
	hold   time.Duration // 下次發生遺失時停用多久。
	resume time.Time     // 在此之前不提早送出。
}

// lost 在遺失的封包未能很快補上，或佇列停滯時呼叫。與提早送出無關的不影響速度；
// 立即補上的零星遺失也不需要呼叫，不會延誤畫面。
func (s *screenPacer) lost(now time.Time) {
	if s.used.IsZero() || now.Sub(s.used) > screenBurstBlame || now.Before(s.resume) {
		return
	}
	if now.Sub(s.resume) > s.hold {
		s.hold = 0 // 恢復後能維持這麼久，表示線路負荷得了，這次只是偶然遺失。
	}
	s.hold = min(max(s.hold*2, screenHoldMin), screenHoldMax)
	s.resume = now.Add(s.hold)
}

// take 扣除一個分片所需的傳輸時間 cost，傳回須等待的時間。early 表示額度足夠，可以更早送出。
func (s *screenPacer) take(cost time.Duration, now time.Time) (wait time.Duration, early bool) {
	if s.at.IsZero() {
		s.credit = screenCredit
	} else {
		s.credit = min(s.credit+now.Sub(s.at), screenCredit)
	}
	s.at = now
	s.credit -= cost
	if s.credit >= 0 {
		return cost, true
	}
	return min(-s.credit, cost), false
}

// ready 判斷額度足夠時是否可以立即送出 size。buffered 是未確認的資料，congested 表示線路已滿或有遺失。
// 兩者都要經過一次往返 delay 才看得到，因此每次往返只放寬一片，並將分片平均分散在往返時間內；
// 連續送出太多，緩衝小的路由器就會掉封包。
func (s *screenPacer) ready(size, buffered int, congested bool, now time.Time, delay time.Duration) bool {
	if congested || s.window == 0 {
		s.window, s.widened = screenBurstMin, now
	}
	if congested || buffered+size > s.window || s.next.Sub(now) > screenBurstPoll || now.Before(s.resume) {
		return false
	}
	if now.Sub(s.widened) >= delay && buffered+size > s.window-screenBurstPiece/2 { // 用滿才放寬，只送小影格時無從得知線路能否負荷。
		s.window, s.widened = min(s.window+screenBurstPiece, screenBurstMax), now
	}
	if s.next.Before(now) {
		s.next = now
	}
	s.next = s.next.Add(max(delay*time.Duration(size)/time.Duration(s.window), transmitTime(size, screenBurstRate)))
	s.used = now
	return true
}

// transmitTime 是以指定速度傳送 size 位元組所需的時間。向上取整，避免小分片計算截斷後超出預算。
func transmitTime(size, bitsPerSecond int) time.Duration {
	bits, rate := int64(size)*8*int64(time.Second), int64(bitsPerSecond)
	return time.Duration((bits + rate - 1) / rate)
}

// linkOverloaded 判斷重送的封包是否也大量遺失；傳輸層只在這時把視窗縮到下限以下。
func (p *Peer) linkOverloaded() bool {
	window := p.rtc().SCTP().Stats().CongestionWindow
	return window > 0 && window < sctpMinWindow
}

// waitScreenPace 等到可以送出 size 位元組的分片。
func (p *Peer) waitScreenPace(ctx context.Context, dc *webrtc.DataChannel, size, bitsPerSecond int, timer *time.Timer) error {
	if bitsPerSecond <= 0 {
		return errors.New("影像流量上限必須大於零")
	}
	now := time.Now()
	wait, early := p.screenPacer.take(transmitTime(size, bitsPerSecond), now)
	ready := func(now time.Time) bool {
		buffered, delay := dc.BufferedAmount(), p.networkDelay(now)
		return p.screenPacer.ready(size, int(buffered), p.screenQueue.delay(buffered, now) > delay+screenBurstDelay, now, delay)
	}
	var poll <-chan time.Time
	if early {
		if p.linkOverloaded() {
			p.screenPacer.lost(now)
		}
		if ready(now) {
			return nil
		}
		ticker := time.NewTicker(screenBurstPoll)
		defer ticker.Stop()
		poll = ticker.C
	}
	timer.Reset(wait)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.Done():
			return errors.New("連線已結束")
		case <-timer.C:
			return nil
		case now := <-poll:
			if ready(now) {
				return nil
			}
		}
	}
}
