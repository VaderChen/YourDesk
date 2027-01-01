package p2p

import (
	"strings"
	"testing"

	"yourdeskandroid/core/internal/peertransport"
	"yourdeskandroid/core/internal/signaling"
)

// 連線描述須附上 SCTP 初始參數，被控端才能省略兩次來回。
func TestDescriptionCarriesSCTPParameters(t *testing.T) {
	pc, _, err := newTransportPC(t.Context(), &signaling.Client{}, peertransport.Native, true, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if _, err := pc.CreateDataChannel(ControlChannel, nil); err != nil {
		t.Fatal(err)
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(offer.SDP, "a=sctp-init:") {
		t.Error("沒有附上 SCTP 初始參數")
	}
}
