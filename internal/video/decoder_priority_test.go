package video

import (
	"bytes"
	"testing"
)

func TestHEVCSoftwareInputSmoke(t *testing.T) {
	data, err := unpackHEVC(probeHEVC)
	if err != nil || len(data) == 0 {
		t.Fatalf("HEVC fixture 無法轉換：%v", err)
	}
	if !bytes.Equal(data[:4], []byte{0, 0, 0, 1}) || ((data[4]>>1)&63) != 32 {
		t.Fatal("Annex B VPS 不正確")
	}
	for _, bad := range [][]byte{nil, probeHEVC[:3], probeHEVC[:len(probeHEVC)-1]} {
		if _, err := unpackHEVC(bad); err == nil {
			t.Fatal("截斷封包未拒絕")
		}
	}
	bad := append([]byte(nil), probeHEVC...)
	bad[5] = 0
	if _, err := unpackHEVC(bad); err == nil {
		t.Fatal("無效 VPS 未拒絕")
	}
}
