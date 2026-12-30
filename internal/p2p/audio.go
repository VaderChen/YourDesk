package p2p

import (
	"bytes"
	"errors"
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	maxAudioMessage = 8192 + 24
	// 聲音在往返時間之外最多再等待這麼久；更舊的聲音播放時已來不及。
	audioQueueDelay = 100 * time.Millisecond
	// 遺失的聲音要等影像的缺口補上才會從未確認量清除，期間看起來像在排隊；沒有真正排隊時最多容許累積這麼多包。
	audioLostPackets = 50
	// 往返時間比平常多出這麼久，就視為線路正在排隊。平均後的往返時間落後於實際排隊，門檻須低於 audioQueueDelay，
	// 否則頻寬不足時會多送聲音，加長所有資料的延遲。
	audioSteadyDelay = 30 * time.Millisecond
	// 接收視窗低於此值時，資料會留在本機等待。
	audioMinWindow = 16 * 1024
	// 這麼久沒有送出聲音，就視為目前沒有播放。
	playbackPause = 200 * time.Millisecond
)

// 聲音不重傳也不保證順序：有序通道遺失一包後，其後各包都要等待傳輸層確認放棄，
// 逾時可達一秒。序號由接收端檢查，遲到的包直接略過。
func audioChannelOptions() *webrtc.DataChannelInit {
	return &webrtc.DataChannelInit{Ordered: boolPtr(false), MaxRetransmits: uint16Ptr(0)}
}

func (p *Peer) bindAudio(dc *webrtc.DataChannel) {
	p.mu.Lock()
	if p.audio != nil {
		p.mu.Unlock()
		_ = dc.Close()
		return
	}
	p.audio = dc
	p.mu.Unlock()
	p.onMessage(dc, func(m webrtc.DataChannelMessage) {
		if p.FilesOnly() || len(m.Data) <= 24 || len(m.Data) > maxAudioMessage {
			return
		}
		packet := m.Data // 每則訊息都是獨立的緩衝區。
		select {
		case p.audioInbox <- packet:
			return
		default:
		}
		select {
		case <-p.audioInbox:
		default:
		}
		select {
		case p.audioInbox <- packet:
		default:
		}
	})
}
func (p *Peer) AudioMessages() <-chan []byte { return p.audioInbox }
func (p *Peer) SendAudio(data []byte) error {
	if p.FilesOnly() || len(data) <= 24 || len(data) > maxAudioMessage {
		return errors.New("聲音封包不可傳送")
	}
	p.audioWriteMu.Lock()
	defer p.audioWriteMu.Unlock()
	p.mu.RLock()
	dc, control, closed := p.audio, p.control, p.closed
	p.mu.RUnlock()
	if closed || dc == nil || dc.ReadyState() != webrtc.DataChannelStateOpen {
		return errors.New("聲音通道尚未就緒")
	}
	// 零星鍵鼠與心跳不得餓死聲音；只有控制積壓時才讓出傳輸額度。
	if control != nil && control.BufferedAmount() > 8*1024 {
		return nil
	}
	now := time.Now()
	p.audioSent = now
	if now.Before(p.audioResume) {
		if len(p.audioHeld) < lossAudioHeld {
			p.audioHeld = append(p.audioHeld, bytes.Clone(data))
		}
		return nil
	}
	held := p.audioHeld
	p.audioHeld = nil
	for _, earlier := range held {
		if err := p.writeAudio(dc, earlier, now); err != nil {
			return err
		}
	}
	return p.writeAudio(dc, data, now)
}

func (p *Peer) audioPlaying(now time.Time) bool {
	p.audioWriteMu.Lock()
	defer p.audioWriteMu.Unlock()
	return now.Sub(p.audioSent) < playbackPause
}

// holdAudio 使 resume 之前的聲音先保留，之後一起送出。
func (p *Peer) holdAudio(resume time.Time) {
	p.audioWriteMu.Lock()
	defer p.audioWriteMu.Unlock()
	p.audioResume = resume
}

func (p *Peer) writeAudio(dc *webrtc.DataChannel, data []byte, now time.Time) error {
	if !p.audioAllowed(dc, len(data), now) {
		return nil
	}
	if err := p.sendData(dc, data); err != nil {
		return err
	}
	p.audioQueue.add(len(data), dc.BufferedAmount(), now)
	p.audioPath.sent(now)
	return nil
}

// audioPath 判斷路徑是否仍有回應。只由持有 audioWriteMu 的呼叫者使用。
type audioPath struct {
	received uint64    // 上次檢查時收到的資料量，包括對端的確認。
	asked    time.Time // 其後第一次送出聲音的時間；零值表示沒有等待中的回應。
	last     time.Time // 最近一次送出聲音的時間。
}

func (a *audioPath) responding(received uint64, now time.Time, limit time.Duration) bool {
	if received != a.received {
		a.received, a.asked = received, time.Time{}
	}
	return a.asked.IsZero() || now.Sub(a.asked) < limit
}

func (a *audioPath) sent(now time.Time) {
	a.last = now
	if a.asked.IsZero() {
		a.asked = now
	}
}

// audioAllowed 決定現在是否送出聲音。聲音在本機或線路上排隊，或路徑沒有回應時略過，
// 避免延誤影像，也避免恢復後才送達過時的聲音。
func (p *Peer) audioAllowed(dc *webrtc.DataChannel, size int, now time.Time) bool {
	buffered, network := dc.BufferedAmount(), p.networkDelay(now)
	writable := audioWritable(size, buffered, p.audioQueue.delay(buffered, now), network)
	if network <= 0 {
		return writable
	}
	stats := p.rtc().SCTP().Stats()
	if !p.audioPath.responding(stats.BytesReceived, now, network+audioQueueDelay) {
		// 有其他資料未確認時由 stallProbe 探測；沒有時由聲音自己定期探測。
		return p.reliableBuffered() == 0 && now.Sub(p.audioPath.last) >= stallProbeInterval
	}
	return writable || buffered <= uint64(audioLostPackets*size) && !p.transportQueuing(stats, network)
}

// transportQueuing 回報新送出的資料是否會排隊：未確認量超過傳輸層的視窗而留在本機，或往返時間已因線路壅塞而變長。
func (p *Peer) transportQueuing(stats webrtc.SCTPTransportStats, network time.Duration) bool {
	return p.reliableBuffered() > uint64(stats.CongestionWindow) || stats.ReceiverWindow < audioMinWindow ||
		time.Duration(stats.SmoothedRoundTripTime*float64(time.Second)) > network+audioSteadyDelay
}

// audioWritable 以最舊未確認的聲音判斷是否排隊。往返時間較長時，正常就有多包在途，
// 不可只看數量；沒有往返時間時最多四包。
func audioWritable(size int, buffered uint64, oldest, network time.Duration) bool {
	if buffered+uint64(size) <= uint64(4*size) {
		return true
	}
	return network > 0 && oldest < network+audioQueueDelay
}
