package p2p

// VideoCapabilities 是連線端可接收的影片格式。隨 answer 送達時，被控端在通道開啟前就能決定格式，
// 不必多等一次網路來回；舊版程式會忽略這個欄位，因此通道開啟後仍須以控制訊息公告。
type VideoCapabilities struct {
	Codecs           []byte `json:"codecs"`
	Hardware         []byte `json:"hardware,omitempty"`
	KeyframeInterval int    `json:"keyframeInterval,omitempty"`
}

// Control 是同一份公告的控制訊息。
func (c VideoCapabilities) Control() Control {
	return Control{Type: "video-capabilities", Codecs: c.Codecs, HardwareDecodeCodecs: c.Hardware, KeyframeInterval: c.KeyframeInterval}
}
