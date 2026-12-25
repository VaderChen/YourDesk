package video

type Codec string

const (
	CodecSoftwareAV1  Codec = "software-av1"
	CodecHardwareAV1  Codec = "hardware-av1"
	CodecAuto         Codec = "auto"
	CodecHardwareH264 Codec = "hardware-h264"
	CodecHardwareHEVC Codec = "hardware-hevc"
	CodecSoftwareH264 Codec = "software-h264"
	CodecHardwareJPEG Codec = "hardware-jpeg"
	CodecSoftwareJPEG Codec = "software-jpeg"
)

type Selection struct {
	Requested Codec
	Selected  Codec
	Backend   string
	Hardware  bool
	Detail    string
}

type DecoderSelection struct {
	Hardware bool
	Backend  string
	Codec    Codec
	Probed   bool
	Detail   string
}
