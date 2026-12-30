package p2p

import (
	"encoding/binary"
	"encoding/json"
	"testing"
)

func fuzzFrame(sequence uint64, index, total uint32, flags byte, payload int) []byte {
	b := make([]byte, frameHeaderSize+payload)
	binary.BigEndian.PutUint64(b, sequence)
	binary.BigEndian.PutUint32(b[8:], 64)
	binary.BigEndian.PutUint32(b[12:], 48)
	binary.BigEndian.PutUint32(b[16:], index)
	binary.BigEndian.PutUint32(b[20:], total)
	b[40] = flags
	return b
}

// 影格分片來自遠端；重組結果的大小只能等於實際收到的資料。
func FuzzFrameAssembler(f *testing.F) {
	f.Add(fuzzFrame(1, 0, 1, 1, 8), fuzzFrame(2, 0, 2, 0, 8), fuzzFrame(2, 1, 2, 0, 3))
	f.Add(fuzzFrame(3, 1199, 1200, 1, 8), fuzzFrame(3, 0, 1, 1, 8), fuzzFrame(3, 5, 1200, 3, 8))
	f.Add([]byte{}, make([]byte, 43), make([]byte, 51))
	f.Fuzz(func(t *testing.T, a, b, c []byte) {
		var assembler frameAssembler
		received := 0
		for _, part := range [][]byte{a, b, c, a, c, b} {
			received += len(part)
			frame, ok := assembler.add(part)
			if ok && (len(frame.JPEG) > received || frame.Width == 0 || frame.Height == 0 || frame.Width > 8192 || frame.Height > 8192 || frame.Codec > 3) {
				t.Fatalf("重組出無效的影格：%dx%d，%d 位元組", frame.Width, frame.Height, len(frame.JPEG))
			}
		}
	})
}

func FuzzControl(f *testing.F) {
	for _, c := range []Control{{Type: "mouse-move", X: 0.5}, {Type: "command"}, {Type: "command-result"}} {
		b, _ := json.Marshal(c)
		f.Add(b)
	}
	f.Add([]byte(`{"type":"command","command":null}`))
	raw, _ := encodeRawControl(Control{Type: "command-response", CommandResponse: &CommandResponse{Version: CommandVersion, ID: 1, Result: json.RawMessage(`{"bytes":3}`)}}, []byte{0, 1, 2})
	f.Add(raw)
	f.Fuzz(func(t *testing.T, data []byte) {
		if c, err := receiveControl(data); err == nil {
			CanCoalesceMoves(c, c)
			new(Peer).handleCommand(Control{Type: "command-response", CommandResponse: c.CommandResponse})
		}
	})
}
