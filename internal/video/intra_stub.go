//go:build (!darwin && !windows) || !cgo

package video

import "image"

// 沒有原生影片編解碼的建置；呼叫端改用 JPEG。
func NewIntraEncoder(Codec) (IntraEncoder, error) { return nil, ErrVideoUnavailable }

type platformDecoder struct{}

func newIntraDecoder(WireCodec) (IntraDecoder, error) { return platformDecoder{}, nil }

func (platformDecoder) Decode([]byte) (image.Image, error) { return nil, ErrVideoUnavailable }
func (platformDecoder) Close() error                       { return nil }
func (platformDecoder) DecodingMode() string               { return "unknown" }
func (platformDecoder) Backend() string                    { return "unavailable" }
