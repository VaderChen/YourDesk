package remoteaudio

import (
	"bytes"
	"testing"
)

func FuzzPacket(f *testing.F) {
	f.Add(Packet{Generation: 1, Sequence: 1, Codec: 1, Data: []byte{1}}.Marshal())
	f.Add(Packet{Generation: 1, Sequence: 1, Codec: 2, Data: make([]byte, FrameBytes)}.Marshal())
	f.Add(Packet{Generation: 1, Sequence: 1, Codec: 3, Data: []byte{0xfc, 0xff, 0xfe}}.Marshal())
	f.Add([]byte("YDA1"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if p, err := Parse(data); err == nil && !bytes.Equal(p.Marshal(), data) {
			t.Fatal("聲音封包重新產生後內容不同")
		}
	})
}
