package sctp

import (
	"bytes"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/logging"
)

func lossAssociation(cwnd uint32) *Association {
	a := &Association{mtu: 1200, minCwnd: 64 * 1024, rackMinRTT: 40 * time.Millisecond}
	a.srtt.Store(float64(40))
	a.setCWND(cwnd)
	a.ssthresh = cwnd
	return a
}

// resend 模擬一段時間的重送，每 4 毫秒一筆，每 100 筆有 lost 筆再次遺失。
func resend(a *Association, lost, count int) {
	for i := range count {
		time.Sleep(4 * time.Millisecond)
		now := time.Now()
		chunk := &chunkPayloadData{nSent: 2, since: now.Add(-50 * time.Millisecond)}
		a.ackedLocked(1200, now)
		if i%100 < lost {
			a.lostLocked(chunk, now)
		} else {
			a.deliveredLocked(chunk, time.Time{}, now)
		}
	}
}

// 隨機掉包時，重送的封包只有少數再次遺失，視窗維持在下限；大多再次遺失才低於下限。
func TestWindowDropsBelowMinimumOnlyUnderHeavyLoss(t *testing.T) {
	for name, tc := range map[string]struct {
		lost int
		want uint32
	}{"隨機掉包": {6, 64 * 1024}, "超速": {60, congestedCwnd}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := lossAssociation(256 * 1024)
				for range 50 {
					a.lostLocked(&chunkPayloadData{nSent: 1, since: time.Now()}, time.Now()) // 由原有的快速重送縮小視窗。
				}
				if a.CWND() != 256*1024 {
					t.Fatal("第一次遺失也縮小視窗", a.CWND())
				}
				time.Sleep(time.Second)
				resend(a, tc.lost, 1000)
				if a.CWND() != tc.want {
					t.Fatalf("視窗為 %d，應為 %d", a.CWND(), tc.want)
				}
				if a.ssthresh < a.minCwnd {
					t.Fatal("恢復時無法加倍成長", a.ssthresh)
				}
				a.setCWND(a.minCwnd)
				if a.setCWND(1200); a.CWND() != a.minCwnd {
					t.Fatal("恢復後仍低於下限", a.CWND())
				}
			})
		})
	}
}

// 中斷期間重送的資料在恢復時一次全部判定為遺失，不是壅塞。視窗若因此縮小，下次中斷時連探測恢復的訊息都送不出去。
func TestOutageIsNotCongestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := lossAssociation(64 * 1024)
		for range 5 {
			resend(a, 0, 100)
			time.Sleep(3 * time.Second)
			now := time.Now()
			a.ackedLocked(0, now)
			for range 60 {
				a.lostLocked(&chunkPayloadData{nSent: 3, since: now.Add(-time.Second)}, now)
				a.lostLocked(&chunkPayloadData{nSent: 3, since: now.Add(-time.Second)}, now.Add(45*time.Millisecond))
			}
		}
		if a.setCWND(1200); a.CWND() != a.minCwnd {
			t.Fatal("中斷後視窗低於下限", a.CWND())
		}
		// 線路原本就超速時，中斷也解除限制。
		resend(a, 60, 1000)
		if a.CWND() != congestedCwnd {
			t.Fatal(a.CWND())
		}
		time.Sleep(time.Second)
		if a.setCWND(1200); a.CWND() != a.minCwnd {
			t.Fatal("中斷期間仍限制視窗", a.CWND())
		}
	})
}

func TestWindowShrinksOncePerRoundTrip(t *testing.T) {
	a, now := lossAssociation(512*1024), time.Now()
	again := &chunkPayloadData{nSent: 3, since: now}
	for range 20 {
		a.lostLocked(again, now)
	}
	if a.CWND() != 256*1024 {
		t.Fatal(a.CWND())
	}
	if a.lostLocked(again, now.Add(41*time.Millisecond)); a.CWND() != 128*1024 {
		t.Fatal(a.CWND())
	}
}

// 重送後立即收到的確認屬於原封包；據此推斷其後送出的資料已遺失，會造成一連串多餘的重送。
func TestAcknowledgementOfOriginalIsNotUsed(t *testing.T) {
	a, now := lossAssociation(64*1024), time.Now()
	earlier := now.Add(-100 * time.Millisecond)
	for _, tc := range []struct {
		sent uint32
		ago  time.Duration
		want bool
	}{{1, 10 * time.Millisecond, true}, {2, 10 * time.Millisecond, false}, {2, 45 * time.Millisecond, true}, {1, 200 * time.Millisecond, false}} {
		if got := a.deliveredLocked(&chunkPayloadData{nSent: tc.sent, since: now.Add(-tc.ago)}, earlier, now); got != tc.want {
			t.Fatalf("%+v 判斷為 %v", tc, got)
		}
	}
}

func TestRecoveryBurstFollowsAcknowledgements(t *testing.T) {
	a := lossAssociation(64 * 1024)
	const fixed = 2400 * tlrUnitsPerMTU
	a.tlrFirstRTT, a.recovery.acked = true, 30_000
	if got := a.burstBudgetLocked(fixed); got != fixed {
		t.Fatal("第一次往返不應放寬", got)
	}
	a.tlrFirstRTT, a.recovery.acked = false, 30_000
	if got := a.burstBudgetLocked(fixed); got != 60_000*tlrUnitsPerMTU {
		t.Fatal(got)
	}
	if got := a.burstBudgetLocked(fixed); got != fixed {
		t.Fatal("重複使用同一次確認", got)
	}
}

func receivedData(tsn uint32) *chunkPayloadData {
	return &chunkPayloadData{tsn: tsn, streamSequenceNumber: uint16(tsn - 1), beginningFragment: true, endingFragment: true, userData: make([]byte, 1000)}
}

// receiver 傳回已連線的關聯，以及收到一個資料封包、送出待送確認時呼叫的函式。
func receiver(t *testing.T) (a *Association, receive func(tsn uint32), sacks func() int) {
	t.Helper()
	local, remote := net.Pipe()
	a = createAssociationFromConfigWithTsn(&Config{LoggerFactory: logging.NewDefaultLoggerFactory(), NetConn: local}, 1)
	t.Cleanup(func() {
		a.closeWriteLoopOnce.Do(func() { close(a.closeWriteLoopCh) })
		a.closeAllTimers()
		_, _ = local.Close(), remote.Close()
	})
	a.setState(established)
	a.payloadQueue.init(0)
	receive = func(tsn uint32) {
		a.handleChunksStart()
		if err := a.handleChunk(&packet{}, receivedData(tsn)); err != nil {
			t.Fatal(err)
		}
		a.handleChunksEnd()
	}
	return a, receive, func() int {
		synctest.Wait()
		a.lock.Lock()
		defer a.lock.Unlock()
		return len(a.gatherOutboundSackPackets(nil))
	}
}

func TestAcknowledgementsAreMerged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, receive, sacks := receiver(t)
		total := 0
		for tsn := uint32(1); tsn <= 800; tsn++ {
			receive(tsn)
			total += sacks()
		}
		if total != 800/ackPackets {
			t.Fatal("連續的封包沒有合併確認", total)
		}
		for tsn := uint32(801); tsn <= 803; tsn++ {
			receive(tsn)
		}
		if n := sacks(); n != 0 {
			t.Fatal("不足時應稍候", n)
		}
		if time.Sleep(ackSoon); sacks() != 1 {
			t.Fatal("稍候之後沒有確認")
		}
		receive(804)
		if time.Sleep(ackInterval - time.Millisecond); sacks() != 0 {
			t.Fatal("單一封包不應提早確認")
		}
		if time.Sleep(time.Millisecond); sacks() != 1 {
			t.Fatal("單一封包沒有確認")
		}
		if time.Sleep(time.Second); sacks() != 0 {
			t.Fatal("重複確認")
		}
	})
}

// 封包間隔比等待上限長時，與上游相同，每兩個立即確認一次。
func TestSparseDataIsAcknowledgedWithoutWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, receive, sacks := receiver(t)
		for tsn := uint32(1); tsn <= 40; tsn++ {
			receive(tsn)
			if n, want := sacks(), int(tsn+1)%2; n != want {
				t.Fatal("確認的時機不符", tsn, n, want)
			}
			if time.Sleep(ackSoon); sacks() != 0 {
				t.Fatal("多餘的確認", tsn)
			}
		}
	})
}

// 對端要靠這些確認才能停止重送，不能延後（RFC 9260 第 6.2 與 6.7 節）。
func TestLossIsAcknowledgedAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, receive, sacks := receiver(t)
		receive(1)
		for i, tsn := range []uint32{3, 4, 2, 2, 1} { // 出現缺口、仍有缺口、補上缺口、重複、重複。
			if receive(tsn); sacks() != 1 {
				t.Fatal("沒有立即確認", i, tsn)
			}
		}
	})
}

// sender 傳回已連線的關聯，其中 tsn 1 到 count 的資料已送出而尚未確認。
func sender(t *testing.T, count uint32, size int) *Association {
	t.Helper()
	local, remote := net.Pipe()
	a := createAssociationFromConfigWithTsn(&Config{LoggerFactory: logging.NewDefaultLoggerFactory(), NetConn: local}, 1)
	t.Cleanup(func() {
		a.closeWriteLoopOnce.Do(func() { close(a.closeWriteLoopCh) })
		a.closeAllTimers()
		_, _ = local.Close(), remote.Close()
	})
	a.setState(established)
	a.myNextTSN = count + 1
	for tsn := uint32(1); tsn <= count; tsn++ {
		a.inflightQueue.pushNoCheck(&chunkPayloadData{tsn: tsn, nSent: 1, since: time.Now(), userData: make([]byte, min(size, int(a.maxPayloadSize)))})
	}
	return a
}

// 對端把幾個封包併成一次確認時，也要能立即看出缺口；小訊息只有幾個封包的量，不能因此提早判定。
func TestLossFollowsDeliveredData(t *testing.T) {
	const full = 1 << 16
	for _, tc := range []struct {
		name string
		size int
		gaps []gapAckBlock // 每個元素是一次確認新回報的範圍。
		want []uint32      // 每次確認後 tsn 1 的遺失回報次數。
	}{
		{"一次確認三個滿載封包", full, []gapAckBlock{{2, 4}}, []uint32{3}},
		{"逐一確認", full, []gapAckBlock{{2, 2}, {2, 3}, {2, 4}}, []uint32{1, 2, 3}},
		{"重複的確認", full, []gapAckBlock{{2, 3}, {2, 3}}, []uint32{2, 2}},
		{"一次確認許多小訊息", 50, []gapAckBlock{{2, 11}}, []uint32{1}},
	} {
		a := sender(t, 12, tc.size)
		for i, gap := range tc.gaps {
			sack := &chunkSelectiveAck{advertisedReceiverWindowCredit: 1 << 20, gapAckBlocks: []gapAckBlock{gap}}
			if err := a.handleSack(sack); err != nil {
				t.Fatal(tc.name, err)
			}
			if c, _ := a.inflightQueue.get(1); c.missIndicator != tc.want[i] {
				t.Fatalf("%s：第 %d 次確認後為 %d，應為 %d", tc.name, i+1, c.missIndicator, tc.want[i])
			}
		}
		if last := tc.want[len(tc.want)-1]; a.inFastRecovery != (last == 3) {
			t.Fatal(tc.name, "立即重送", a.inFastRecovery)
		}
	}
}

// 同一次確認有數個缺口時，各自只計算其後送達的資料。
func TestLaterGapNeedsItsOwnEvidence(t *testing.T) {
	a := sender(t, 6, 1<<16)
	sack := &chunkSelectiveAck{advertisedReceiverWindowCredit: 1 << 20, gapAckBlocks: []gapAckBlock{{2, 3}, {5, 5}}}
	if err := a.handleSack(sack); err != nil {
		t.Fatal(err)
	}
	first, _ := a.inflightQueue.get(1)
	later, _ := a.inflightQueue.get(4)
	if first.missIndicator != 3 || later.missIndicator != 1 {
		t.Fatal(first.missIndicator, later.missIndicator)
	}
}

// 計時器在處理封包期間到期時，等待送出的確認不得改回延後：計時器已停止，之後不會再有人送出。
func TestAcknowledgementSurvivesTimerRace(t *testing.T) {
	for held := uint32(1); held < ackPackets-1; held++ {
		synctest.Test(t, func(t *testing.T) {
			a, receive, sacks := receiver(t)
			for tsn := uint32(1); tsn <= held; tsn++ {
				receive(tsn)
			}
			a.handleChunksStart()
			if err := a.handleChunk(&packet{}, receivedData(held+1)); err != nil {
				t.Fatal(err)
			}
			time.Sleep(ackInterval)
			synctest.Wait()
			a.handleChunksEnd()
			total := sacks()
			time.Sleep(10 * time.Second)
			if total += sacks(); total != 1 {
				t.Fatalf("已收到 %d 個封包時，之後 10 秒送出 %d 個確認", held, total)
			}
		})
	}
}

// 同一次確認同時發現新遺失與重送也遺失時，視窗只縮小一次。
func TestOneAcknowledgementShrinksWindowOnce(t *testing.T) {
	a := sender(t, 12, 1<<16)
	a.minCwnd = 64 * 1024
	a.setCWND(512 * 1024)
	a.ssthresh = 512 * 1024
	a.srtt.Store(float64(40))
	a.rackMinRTT = 40 * time.Millisecond
	now := time.Now()
	a.recovery.heard = now
	for tsn := uint32(1); tsn <= 12; tsn++ {
		c, _ := a.inflightQueue.get(tsn)
		c.since = now.Add(-100 * time.Millisecond)
		if tsn == 1 {
			c.nSent, c.since = 2, now.Add(-200*time.Millisecond) // 重送過的資料。
		}
		a.rackInsert(c)
	}
	sack := &chunkSelectiveAck{advertisedReceiverWindowCredit: 1 << 20, gapAckBlocks: []gapAckBlock{{2, 6}, {8, 12}}}
	a.lock.Lock()
	defer a.lock.Unlock()
	if err := a.handleSack(sack); err != nil {
		t.Fatal(err)
	}
	if a.CWND() != 256*1024 {
		t.Fatal("視窗", a.CWND())
	}
	if a.recovery.lost == 0 || !a.inFastRecovery {
		t.Fatal("測試沒有同時觸發兩種判斷", a.recovery.lost, a.inFastRecovery)
	}
}

// 處理確認時會暫時放開鎖；其間送出新資料，不得使已確認的量變少。
func TestAcknowledgedBytesIgnoreNewData(t *testing.T) {
	a := sender(t, 4, 1000)
	s := a.createStream(0, false)
	s.bufferedAmount, s.bufferedAmountLow = 4000, 1000
	s.onBufferedAmountLow = func() {
		a.lock.Lock()
		defer a.lock.Unlock()
		for tsn := uint32(5); tsn <= 9; tsn++ {
			a.inflightQueue.pushNoCheck(&chunkPayloadData{tsn: tsn, nSent: 1, since: time.Now(), userData: make([]byte, 1000)})
		}
	}
	a.lock.Lock()
	defer a.lock.Unlock()
	if err := a.handleSack(&chunkSelectiveAck{cumulativeTSNAck: 4, advertisedReceiverWindowCredit: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	if a.inflightQueue.size() != 5 || a.recovery.acked != 4000 {
		t.Fatal(a.inflightQueue.size(), a.recovery.acked)
	}
}

// 過載結束後即使只送出少量資料，視窗也要回到下限；仍在遺失重送的資料時不得提早放大。
func TestWindowRecoversWithoutFullUse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := sender(t, 1, 1000)
		a.lock.Lock()
		defer a.lock.Unlock()
		a.minCwnd = 64 * 1024
		a.rackMinRTT = 10 * time.Millisecond
		a.recovery.heard = time.Now()
		a.recovery.congested = true
		a.setCWND(congestedCwnd)
		heard := func(times int) {
			for range times {
				time.Sleep(50 * time.Millisecond)
				a.ackedLocked(1000, time.Now())
			}
		}
		for range 5 { // 每半秒又遺失一次。
			a.lostLocked(&chunkPayloadData{nSent: 2, since: time.Now()}, time.Now())
			if heard(10); a.CWND() != congestedCwnd {
				t.Fatal("仍在遺失時放大視窗", a.CWND())
			}
		}
		if heard(12); a.CWND() != a.minCwnd {
			t.Fatal("恢復後的視窗", a.CWND())
		}
	})
}

// 不重傳的資料還在路上時不得通知對端略過；確定遺失才通知，同樣的內容每次往返最多一次。
func TestSkipsOnlyLostData(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const rtt = 40 * time.Millisecond
		a := sender(t, 0, 0)
		a.lock.Lock()
		defer a.lock.Unlock()
		a.useForwardTSN = true
		a.rackMinRTT = rtt
		a.srtt.Store(float64(40))
		for tsn := uint32(1); tsn <= 6; tsn++ {
			c := &chunkPayloadData{tsn: tsn, nSent: 1, since: time.Now(), userData: make([]byte, 100), beginningFragment: true, endingFragment: true}
			c.setAbandoned(true)
			c.setAllInflight()
			a.inflightQueue.pushNoCheck(c)
			time.Sleep(20 * time.Millisecond)
		}
		notices := func(cumulative uint32, gaps ...gapAckBlock) int {
			if err := a.handleSack(&chunkSelectiveAck{cumulativeTSNAck: cumulative, gapAckBlocks: gaps, advertisedReceiverWindowCredit: 1 << 20}); err != nil {
				t.Fatal(err)
			}
			return len(a.gatherOutboundForwardTSNPackets(nil))
		}
		for tsn := uint32(1); tsn <= 2; tsn++ {
			if n := notices(tsn); n != 0 {
				t.Fatalf("確認 %d 時略過了還在路上的資料", tsn)
			}
		}
		if n := notices(2, gapAckBlock{2, 2}); n != 1 || a.advancedPeerTSNAckPoint != 4 { // 3 遺失，4 已送達。
			t.Fatal("遺失後的通知", n, a.advancedPeerTSNAckPoint)
		}
		for range 5 {
			if n := notices(2, gapAckBlock{2, 2}); n != 0 {
				t.Fatal("往返時間內重複通知")
			}
		}
		time.Sleep(5 * rtt) // 測試中的確認較晚，量到的往返時間會變長。
		if n := notices(2, gapAckBlock{2, 2}); n != 1 {
			t.Fatal("通知本身遺失後沒有再送")
		}
		if n := notices(4); n != 0 {
			t.Fatal("已經略過仍再通知")
		}
		// 最後兩筆遺失，之後沒有確認：由尾端探測通知。
		a.onPTOTimerLocked()
		if n := len(a.gatherOutboundForwardTSNPackets(nil)); n != 1 || a.advancedPeerTSNAckPoint != 6 {
			t.Fatal("尾端遺失的通知", n, a.advancedPeerTSNAckPoint)
		}
	})
}

// 直接寫入封包的結果必須與上游相同。
func TestDataMarshalsLikeUpstream(t *testing.T) {
	for bits := range 32 {
		for size := range 9 {
			data := func() *chunkPayloadData {
				return &chunkPayloadData{
					beginningFragment: bits&1 != 0, endingFragment: bits&2 != 0, unordered: bits&4 != 0, immediateSack: bits&8 != 0, iData: bits&16 != 0,
					tsn: 0x01020304, streamIdentifier: 0x0506, streamSequenceNumber: 0x0708, messageIdentifier: 0x090a0b0c, fragmentSequenceNumber: 0x0d0e0f10,
					payloadType: PayloadTypeWebRTCBinary, userData: bytes.Repeat([]byte{0xa5}, size),
				}
			}
			p := &packet{sourcePort: 5000, destinationPort: 5000, verificationTag: 7, chunks: []chunk{data(), &chunkSelectiveAck{cumulativeTSNAck: 9}, data()}}
			got, err := p.marshal(false)
			if err != nil {
				t.Fatal(err)
			}
			want := append([]byte(nil), got[:packetHeaderSize]...)
			for _, c := range p.chunks {
				raw, err := c.marshal()
				if err != nil {
					t.Fatal(err)
				}
				want = append(want, raw...)
				want = append(want, make([]byte, getPadding(len(want)))...)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("%05b %d\n%x\n%x", bits, size, got, want)
			}
		}
	}
}
