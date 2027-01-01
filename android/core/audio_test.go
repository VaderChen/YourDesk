package core

import "testing"

type audioRecorder struct{ packets [][]byte }

func (r *audioRecorder) AudioReady(packet []byte) { r.packets = append(r.packets, packet) }

func TestAudioReachesOnlyTheCurrentListener(t *testing.T) {
	v := NewViewer()
	_, cancel, generation := v.beginConnect()
	defer cancel()
	v.deliverAudio([]byte{1}, generation) // 沒有播放端時不可保留，否則開始播放會先聽到舊的聲音。
	r := &audioRecorder{}
	v.SetAudioListener(r)
	v.deliverAudio([]byte{2}, generation-1)
	v.deliverAudio([]byte{3}, generation)
	if len(r.packets) != 1 || r.packets[0][0] != 3 {
		t.Fatalf("packets: %v", r.packets)
	}
	v.SetAudioListener(nil)
	v.deliverAudio([]byte{4}, generation)
	v.SetAudioListener(r)
	v.Close()
	v.deliverAudio([]byte{5}, v.generation)
	if len(r.packets) != 1 || v.audioListener != nil {
		t.Fatal("audio reached a stopped listener")
	}
}
