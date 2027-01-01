package p2p

import "testing"

// 接收端直接交給播放端，不符合大小限制的封包在此淘汰。
func TestReceiveAudioHandsOverValidPackets(t *testing.T) {
	p := &Peer{}
	p.receiveAudio(make([]byte, 40)) // 尚未開始播放時直接略過。
	var sizes []int
	p.OnAudio(func(data []byte) { sizes = append(sizes, len(data)) })
	for _, size := range []int{0, 24, 25, 8192 + 24, 8192 + 25} {
		p.receiveAudio(make([]byte, size))
	}
	if len(sizes) != 2 || sizes[0] != 25 || sizes[1] != 8192+24 {
		t.Fatalf("delivered sizes: %v", sizes)
	}
}
