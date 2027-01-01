package sctp

import (
	"encoding/binary"
	"time"
)

// 本目錄是 pion/sctp v1.11.1。YourDesk 的修改只有本檔，以及 association.go、packet.go、ack_timer.go 中標示
// YourDesk 的部分，封包格式不變。原因與量測見 docs/PACKET-LOSS-2026-12-25.md（重送也遺失的封包）與
// docs/CPU-USAGE-2026-12-29.md（合併確認、減少複製）。
//
// 上游的 RACK 只判斷第一次送出的資料是否遺失。重送的封包再遺失，就要等尾端探測（只補一筆，而且只要持續
// 送出新資料就輪不到）或至少一秒的逾時，期間依序送達的後續資料全部卡住。RFC 8985 的判斷涵蓋重送的資料。

const (
	// 重送的資料超過四分之一又遺失，表示線路負荷不了；隨機掉包即使達到百分之六也遠低於此。
	congestedShare  = 4
	congestedChunks = 4
	// 此時視窗可以低於設定的下限（minCwnd），但不低於此值，否則往返時間長時很久才能恢復。
	congestedCwnd = 16 * 1024
	// 這麼久沒有收到確認，視為網路中斷或閒置：其間送出的資料遺失與壅塞無關，也不再縮小視窗，
	// 否則未確認的資料會超過視窗，連探測恢復的訊息都送不出去。
	silenceTime = 200 * time.Millisecond
	// 這麼久沒有再遺失重送的資料，視窗就回到下限。上游只在有資料等候視窗時才放大它；之後若只送出少量資料，
	// 會一直停在低點，下次中斷時就沒有餘裕送出探測。
	relievedTime = time.Second
	// 久未收到確認時，每隔這段時間可以有一個封包超出視窗。
	probeInterval = 50 * time.Millisecond
)

type lossRecovery struct {
	acked           int64     // 上次送出後獲得確認的位元組。
	delivered, lost uint32    // 最近重送的資料中，送達與再次遺失的數量。
	reduced         time.Time // 上次縮小視窗的時間。
	relost          time.Time // 上次發現重送的資料又遺失的時間。
	congested       bool
	heard           time.Time // 最近一次收到確認。
	resumed         time.Time // 最近一次久未收到確認之後，再度收到的時間。
	sacked          []sackedChunk
	held            time.Time // 收到第一個尚未回報的封包的時間。
	probed          time.Time // 上次超出視窗送出探測的時間。
}

// sackedChunk 是這次確認新回報、位於缺口之後的資料。
type sackedChunk struct {
	tsn  uint32
	size int
}

// missesLocked 傳回一個函式，依遞增的 tsn 計算這次確認使它增加幾次遺失回報，滿三次就重送。上游每次確認
// 都只算一次；對端若把許多封包併成一次確認，就要多等。改依缺口之後新送達的資料量，相當於幾個滿載封包就算
// 幾次（RFC 6675 的 DupThresh），不會超過實際送達的封包數。沒有新資料的確認不算，但復原期間累計確認點
// 前進時至少算一次（RFC 9260 第 7.2.4 節）。
func (a *Association) missesLocked() func(tsn uint32) uint32 {
	sacked, after, least := a.recovery.sacked, 0, 0
	for _, c := range sacked {
		after += c.size
	}
	if a.inFastRecovery {
		least = 1
	}
	full := int(max(a.maxPayloadSize, 1))

	return func(tsn uint32) uint32 {
		for len(sacked) > 0 && sna32LT(sacked[0].tsn, tsn) {
			after -= sacked[0].size
			sacked = sacked[1:]
		}

		return uint32(max(least, (after+full-1)/full)) //nolint:gosec // G115
	}
}

// ackedLocked 在處理確認之後呼叫，size 是新確認的位元組。
func (a *Association) ackedLocked(size int, now time.Time) {
	r := &a.recovery
	r.acked += int64(size)
	if a.silentLocked(now) {
		r.resumed, r.congested = now, false
	} else if now.Sub(r.relost) > max(relievedTime, 4*a.rackMinRTT) {
		r.congested = false
	}
	r.heard = now
	if !r.congested && a.CWND() < a.minCwnd {
		a.setCWND(a.minCwnd)
		a.ssthresh = max(a.ssthresh, a.minCwnd)
	}
}

func (a *Association) silentLocked(now time.Time) bool {
	return now.Sub(a.recovery.heard) > max(silenceTime, 4*a.rackMinRTT)
}

// probeLocked 判斷視窗已滿時，是否仍可送出下一個封包作為探測。上游在這時只於中斷後第 1、3、7 秒重送，其間什麼
// 都不送，網路提早恢復也無從得知。多送的一個封包送達後，對端會立即回報缺口，接著就能重送其餘的資料；
// RFC 8985 第 7.3 節的尾端探測同樣不受視窗限制。只在上層送出資料時才會走到這裡，由它決定頻率。
func (a *Association) probeLocked() bool {
	now := time.Now()
	if !a.silentLocked(now) || now.Sub(a.recovery.probed) < probeInterval {
		return false
	}
	a.recovery.probed = now

	return true
}

// deliveredLocked 記錄 chunk 已送達，並判斷它是否為目前所知最晚送出而已送達的資料。重送後不到一次往返
// 就收到的確認屬於原封包，不能用來推斷其後的資料已遺失（RFC 8985 第 6.2 節步驟 2）。
func (a *Association) deliveredLocked(chunk *chunkPayloadData, newest, now time.Time) bool {
	if chunk.nSent > 1 {
		a.recovery.delivered++
		if now.Sub(chunk.since) < a.rackMinRTT {
			return false
		}
	}

	return chunk.since.After(newest)
}

// lostLocked 在判定 chunk 遺失時呼叫。重送的資料又遺失是另一次壅塞，須再縮小視窗（RFC 5681 第 4.3 節），
// 每次往返最多一次。
func (a *Association) lostLocked(chunk *chunkPayloadData, now time.Time) {
	r := &a.recovery
	if chunk.nSent < 2 || chunk.since.Before(r.resumed) {
		return
	}
	r.lost++
	r.relost = now
	if now.Sub(r.reduced) < time.Duration(a.SRTT()*float64(time.Millisecond)) {
		return
	}
	r.reduced = now
	if r.lost > congestedChunks && r.lost*congestedShare > r.lost+r.delivered {
		r.congested = true
	}
	r.lost, r.delivered = r.lost/2, r.delivered/2
	half := max(a.CWND()/2, 4*a.MTU())
	a.setCWND(half)
	a.ssthresh = max(half, a.minCwnd) // 不再遺失時，加倍成長回到下限。
	a.partialBytesAcked = 0
}

// overdueLocked 判斷不再重送的 chunk 是否已經遺失，而不是還在路上。上游在送出不重傳的資料時就標為放棄，
// 之後每收到一個確認，就通知對端略過還在路上的資料；對端必須立即確認，又引發下一個通知，平均每筆聲音多出
// 一至兩個封包，虛擬時鐘下還會不斷累積。改為與重送相同的判斷：較晚送出的資料已經送達才算遺失。
func (a *Association) overdueLocked(chunk *chunkPayloadData, delivered time.Time) bool {
	if a.rackDeliveredTime.After(delivered) {
		delivered = a.rackDeliveredTime
	}

	// 關閉期間不會再有新資料，不必等待。
	return chunk.acked || a.getState() != established || chunk.since.Add(a.rackReoWnd).Before(delivered)
}

// forwardDueLocked 判斷是否需要通知對端略過遺失的資料：同樣的內容每次往返最多一次。
func (a *Association) forwardDueLocked(now time.Time) bool {
	rtt := max(a.rackMinRTT, time.Duration(a.SRTT()*float64(time.Millisecond)))

	return a.advancedPeerTSNAckPoint != a.forwarded || now.Sub(a.forwardedAt) >= rtt
}

// skipAbandonedLocked 在最後送出的資料一直沒有確認時呼叫，之後不會再有確認可以判斷遺失。
func (a *Association) skipAbandonedLocked() {
	if !a.partialReliabilityEnabled() {
		return
	}
	for {
		chunk, ok := a.inflightQueue.get(a.advancedPeerTSNAckPoint + 1)
		if !ok || !chunk.abandoned() {
			break
		}
		a.advancedPeerTSNAckPoint++
	}
	if sna32GT(a.advancedPeerTSNAckPoint, a.cumulativeTSNAckPoint) {
		a.willSendForwardTSN = true
		a.awakeWriteLoop()
	}
}

func (a *Association) boundCWND(cwnd uint32) uint32 {
	if cwnd >= a.minCwnd {
		a.recovery.congested = false

		return cwnd
	}
	if a.recovery.congested && !a.silentLocked(time.Now()) {
		return max(cwnd, min(a.minCwnd, congestedCwnd))
	}
	a.recovery.congested = false

	return a.minCwnd
}

// burstBudgetLocked 是尾端恢復期間一次可以送出的量。上游固定為兩個封包，遺失數十 KB 就要十幾次往返才能
// 補齊；改為不少於已確認量的兩倍，與慢啟動相同，仍受視窗限制。第一次往返還沒有確認，維持原值。
func (a *Association) burstBudgetLocked(budget int64) int64 {
	acked := a.recovery.acked
	a.recovery.acked = 0
	if a.tlrFirstRTT {
		return budget
	}

	return max(budget, 2*acked*tlrUnitsPerMTU)
}

const (
	// 收到這麼多封包就回報一次。上游每兩個就單獨送出一個確認，占全部封包的三分之一，而每個封包都要兩端
	// 各一次系統呼叫與數次執行緒切換。改為 16 只再少百分之二的 CPU，卻使送出端一次放出更多資料。
	ackPackets = 8
	// 不足時最多等這麼久；只收到一個封包時仍依上游等 200 毫秒。快速網路上足以湊滿；較長會使慢速網路的
	// 確認變得晚而成批，送出端高估線路的容量，貼上檔案時佇列溢出（2 毫秒時最慢的影格由 130 增加到 300 毫秒）。
	ackSoon = 500 * time.Microsecond
)

// holdAckLocked 判斷收到第二個以後的封包時，是否等更多封包再一併回報。缺口、補上缺口與重複的資料
// 不經過這裡，仍立即回報。第二個封包超過 ackSoon 才到，表示封包稀疏，再等也湊不到更多，只會多用一次計時器。
func (a *Association) holdAckLocked() bool {
	if a.ackState != ackStateDelay || a.held+1 >= ackPackets {
		return false
	}

	return a.held != 1 || time.Since(a.recovery.held) < ackSoon
}

func (a *Association) delayAckLocked() {
	a.held++
	switch a.held {
	case 1:
		a.recovery.held = time.Now()
		a.ackTimer.start()
	case 2:
		a.ackTimer.hasten(ackSoon)
	}
}

// marshalSize 是 marshal 需要的容量；資料以外的內容很少，不足時由 append 擴充。
func (p *packet) marshalSize() int {
	size := int(packetHeaderSize)
	for _, c := range p.chunks {
		if data, ok := c.(*chunkPayloadData); ok {
			size += data.chunkSizeInPacket()
		} else {
			size += 32
		}
	}

	return size
}

// appendTo 把資料與補齊的零直接寫入 raw。上游的 marshal 先後寫入三個緩衝區，每次都重新配置與複製。
func (p *chunkPayloadData) appendTo(raw []byte) []byte {
	var flags uint8
	if p.endingFragment {
		flags = payloadDataEndingFragmentBitmask
	}
	if p.beginningFragment {
		flags |= payloadDataBeginingFragmentBitmask
	}
	if p.unordered {
		flags |= payloadDataUnorderedBitmask
	}
	if p.immediateSack {
		flags |= payloadDataImmediateSACK
	}
	size := p.chunkSize()
	typ := ctPayloadData
	if p.isIData() {
		typ = ctIData
	}
	raw = append(raw, byte(typ), flags)
	raw = binary.BigEndian.AppendUint16(raw, uint16(size)) //nolint:gosec // 與上游相同，不超過 MTU。
	raw = binary.BigEndian.AppendUint32(raw, p.tsn)
	raw = binary.BigEndian.AppendUint16(raw, p.streamIdentifier)
	if p.isIData() {
		raw = binary.BigEndian.AppendUint16(raw, 0)
		raw = binary.BigEndian.AppendUint32(raw, p.messageIdentifier)
		if p.beginningFragment {
			raw = binary.BigEndian.AppendUint32(raw, uint32(p.payloadType))
		} else {
			raw = binary.BigEndian.AppendUint32(raw, p.fragmentSequenceNumber)
		}
	} else {
		raw = binary.BigEndian.AppendUint16(raw, p.streamSequenceNumber)
		raw = binary.BigEndian.AppendUint32(raw, uint32(p.payloadType))
	}
	raw = append(raw, p.userData...)
	var zero [4]byte

	return append(raw, zero[:getPadding(size)]...)
}
