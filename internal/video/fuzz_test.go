package video

import (
	"bytes"
	"testing"
)

// 影片封包來自遠端；任何內容都只能被拒絕，不可使程式停止。
// 平時執行內建樣本；長時間測試：go test -fuzz=FuzzVideoPackets ./internal/video
func FuzzVideoPackets(f *testing.F) {
	f.Add(byte(WireH264), []byte{2, 0, 0, 0, 2, 0x67, 1, 0, 0, 0, 2, 0x68, 1, 0, 0, 0, 2, 0x65, 1}, []byte(nil))
	f.Add(byte(WireHEVC), []byte{3, 0, 0, 0, 3, 0x40, 1, 1, 0, 0, 0, 3, 0x42, 1, 1, 0, 0, 0, 3, 0x44, 1, 1, 0, 0, 0, 3, 0x26, 1, 1}, []byte(nil))
	f.Add(byte(WireAV1), []byte{0x12, 0, 0x0a, 1, 0, 0x32, 1, 0}, []byte{0x81, 0, 0, 0, 0x0a, 1, 0})
	f.Add(byte(WireH264), []byte{0, 0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 1}, []byte{1, 66, 0, 30, 0xff, 0xe1, 0, 2, 0x67, 1, 1, 0, 2, 0x68, 1})
	f.Add(byte(WireHEVC), []byte{0, 0, 0, 1, 0x40, 1, 1, 0, 0, 1, 0x42, 1, 1, 0, 0, 1, 0x44, 1, 1, 0, 0, 1, 0x26, 1, 1}, append(append([]byte{1}, make([]byte, 20)...), 3, 1, 0x20, 0, 1, 0, 3, 0x40, 1, 1))
	f.Add(byte(WireH264), []byte{2, 0xff, 0xff, 0xff, 0xff, 0x67}, []byte{1})
	f.Fuzz(func(t *testing.T, kind byte, data, config []byte) {
		original := bytes.Clone(data)
		codec := WireCodec(kind)
		_, err := IsKeyframe(codec, data)
		var unpacked []byte
		var unpackErr error
		switch codec {
		case WireH264:
			unpacked, unpackErr = unpackH264(data)
		case WireHEVC:
			unpacked, unpackErr = unpackHEVC(data)
		default:
			unpackErr = err
		}
		if unpackErr == nil && err != nil {
			t.Fatal("無效的影片封包仍被接受", err)
		}
		// 解出的內容重新包裝後，仍須是同一種影格。
		if unpackErr == nil && len(unpacked) > 0 {
			key, _ := IsKeyframe(codec, data)
			var again []byte
			if codec == WireH264 {
				again, err = packH264(unpacked, nil)
			} else {
				again, err = packHEVC(unpacked, nil, nil)
			}
			if err == nil {
				if got, err := IsKeyframe(codec, again); err != nil || (key && !got) {
					t.Fatal("重新包裝後不再是有效的關鍵影格", err)
				}
			}
		}
		// 編碼器輸出也可能來自第三方驅動程式；包裝成功的結果必須能解開。
		if packed, err := packH264(data, config); err == nil {
			if _, err = unpackH264(packed); err != nil {
				t.Fatal("H.264 包裝後無法解開", err)
			}
		}
		var sets hevcParameterSets
		if packed, err := packHEVC(data, config, &sets); err == nil {
			if _, err = unpackHEVC(packed); err != nil {
				t.Fatal("HEVC 包裝後無法解開", err)
			}
		}
		var sequence []byte
		if packed, err := packAV1(data, config, &sequence); err == nil {
			if _, err = IsKeyframe(WireAV1, packed); err != nil {
				t.Fatal("AV1 包裝後無法讀取", err)
			}
		}
		if !bytes.Equal(original, data) {
			t.Fatal("輸入內容被改寫")
		}
	})
}
