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
		packet := append([]byte(nil), m.Data...)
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
	buffered := dc.BufferedAmount()
	if !audioWritable(len(data), buffered, p.audioQueue.delay(buffered, now), p.networkDelay(now)) {
		return nil
	}
	if err := p.sendData(dc, data); err != nil {
		return err
	}
	p.audioQueue.add(len(data), dc.BufferedAmount(), now)
	return nil
}

// audioWritable 以最舊未確認的聲音判斷是否排隊。往返時間較長時，正常就有多包在途，
// 不可只看數量；沒有往返時間時最多四包。
func audioWritable(size int, buffered uint64, oldest, network time.Duration) bool {
	if buffered+uint64(size) <= uint64(4*size) {
		return true
	}
	return network > 0 && oldest < network+audioQueueDelay
}
