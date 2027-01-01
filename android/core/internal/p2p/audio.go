package p2p

import (
	"github.com/pion/webrtc/v4"
)

// 聲音與畫面分流；接收回呼不等待解碼或播放。
func (p *Peer) bindAudio(dc *webrtc.DataChannel) {
	p.mu.Lock()
	if p.audio != nil || p.closed {
		p.mu.Unlock()
		_ = dc.Close()
		return
	}
	p.audio = dc
	p.mu.Unlock()
	p.onMessage(dc, func(m webrtc.DataChannelMessage) { p.receiveAudio(m.Data) })
}

// OnAudio 設定收到聲音封包時的處理；由接收執行緒直接呼叫，返回後不可再使用 data。未設定時略過封包。
func (p *Peer) OnAudio(handle func(data []byte)) { p.audioHandler.Store(&handle) }

func (p *Peer) receiveAudio(data []byte) {
	if len(data) <= 24 || len(data) > 8192+24 {
		return
	}
	if handle := p.audioHandler.Load(); handle != nil {
		(*handle)(data)
	}
}
