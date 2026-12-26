package remoteaudio

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"time"
)

const (
	capturePoll = 5 * time.Millisecond
	// 完全無聲這麼久後停止編碼與傳送。macOS 沒有聲音時仍持續提供全零資料，
	// Windows 則不提供；接收端 0.5 秒沒有封包就會釋放播放裝置，兩個平台因此行為一致。
	silenceHold = 3 * time.Second
	// 無聲期間放慢檢查；最多晚這麼久送出第一包，擷取緩衝足以保留期間的聲音。
	silentPoll = 20 * time.Millisecond

	playbackIdle = 500 * time.Millisecond
	// 封包到達時就會套用設定；此間隔只負責發現沒有封包時的變更與釋放播放裝置。
	receiverPoll = 250 * time.Millisecond

	// 開始播放前先累積這麼多包（約 60 ms），吸收網路抖動；太少會在開頭反覆中斷。
	playbackLead = 3
	// 連續遺失不超過這麼多包時以解碼器補償；更長的缺口補償聽起來不自然，重建解碼器。
	maxConcealed = 5
)

// concealer 依先前的聲音推算一包遺失的內容。
type concealer interface {
	conceal() ([]byte, error)
}

type Status struct {
	Generation uint64 `json:"generation"`
	Enabled    bool   `json:"enabled"`
	Codec      string `json:"codec"`
	Bitrate    int    `json:"bitrate"`
	Hardware   bool   `json:"hardware"`
	Error      string `json:"error,omitempty"`
}

// Source 的租約須持續更新；關閉視窗、失去網路或停用通知遺失時仍會停止擷取。
type Source struct {
	changed chan struct{}
	open    func(int, int, int, int) (device, error)
	mu      sync.Mutex
	wanted  Settings
	lease   time.Time
	status  Status
}

func (s *Source) Configure(settings Settings) (Status, error) {
	settings = settings.Normalized()
	if err := settings.Validate(); err != nil {
		return Status{}, err
	}
	if settings.Codec == "auto" {
		return Status{}, errors.New("自動聲音編碼必須先完成兩端協商")
	}
	if settings.Generation == 0 {
		return Status{}, errors.New("聲音設定世代無效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if settings.Generation < s.wanted.Generation {
		return s.status, errors.New("聲音設定已過期")
	}
	if settings.Generation == s.wanted.Generation && settings != s.wanted {
		return s.status, errors.New("同一聲音世代不可更改設定")
	}
	if s.changed == nil {
		s.changed = make(chan struct{}, 1)
	}
	select {
	case s.changed <- struct{}{}:
	default:
	}
	s.wanted = settings
	s.lease = time.Now().Add(6 * time.Second)
	return s.status, nil
}
func (s *Source) snapshot() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.wanted
	if time.Now().After(s.lease) {
		v.Enabled = false
	}
	return v
}
func (s *Source) publish(status Status) { s.mu.Lock(); s.status = status; s.mu.Unlock() }

// 只保留最近六包 PCM，且在複製前裁掉過期資料，避免擷取突波擴大配置。
func appendCapturedPCM(pending, data []byte, frameBytes int) []byte {
	if len(data) == 0 {
		return pending
	}
	limit := frameBytes * 6
	if len(data) >= limit {
		pending = pending[:0]
		data = data[len(data)-limit:]
	} else if excess := len(pending) + len(data) - limit; excess > 0 {
		pending = pending[:copy(pending, pending[excess:])]
	}
	if cap(pending) < len(pending)+len(data) {
		buffer := make([]byte, len(pending), limit)
		copy(buffer, pending)
		pending = buffer
	}
	return append(pending, data...)
}

func silentPCM(pcm []byte) bool {
	for _, v := range pcm {
		if v != 0 {
			return false
		}
	}
	return true
}

func (s *Source) Run(ctx context.Context, send func([]byte) error) {
	open := s.open
	if open == nil {
		open = openDevice
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var capture, encoder device
	var applied Settings
	var pending []byte
	var sequence uint64
	var emptyFrames int
	var heard time.Time // 最近一次有聲音的時間。
	poll := capturePoll
	stop := func() {
		if capture != nil {
			capture.close()
			capture = nil
		}
		if encoder != nil {
			encoder.close()
			encoder = nil
		}
		pending = nil
		emptyFrames = 0
	}
	defer stop()
	ticker := time.NewTicker(capturePoll)
	defer ticker.Stop()
	ticker.Stop()
	s.mu.Lock()
	if s.changed == nil {
		s.changed = make(chan struct{}, 1)
	}
	changed := s.changed
	s.mu.Unlock()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-changed:
		}
		wanted := s.snapshot()
		if wanted != applied {
			stop()
			ticker.Stop()
			applied = wanted
			sequence = 0
			status := Status{Generation: wanted.Generation, Codec: wanted.Codec, Bitrate: wanted.Bitrate()}
			if wanted.Enabled {
				pref := 1
				if wanted.Codec == "aac-software" {
					pref = 0
				}
				var err error
				encoder, err = open(1, int(wanted.WireCodec()), wanted.Bitrate(), pref)
				if err == nil {
					capture, err = open(3, 0, 0, 0)
				}
				if err != nil {
					stop()
					status.Error = err.Error()
				} else {
					heard, poll = time.Now(), capturePoll
					ticker.Reset(poll)
					status.Enabled = true
					status.Hardware = encoder.hardware()
				}
			}
			s.publish(status)
		}
		if capture == nil || encoder == nil {
			ticker.Stop()
			continue
		}
		data, err := capture.process(nil)
		if err != nil {
			stop()
			s.publish(Status{Generation: applied.Generation, Error: err.Error()})
			continue
		}
		frameBytes := applied.FrameBytes()
		pending = appendCapturedPCM(pending, data, frameBytes)
		consumed := 0
		for len(pending)-consumed >= frameBytes {
			pcm := pending[consumed : consumed+frameBytes]
			consumed += frameBytes
			if !silentPCM(pcm) {
				heard = time.Now()
			} else if time.Since(heard) > silenceHold {
				continue
			}
			encoded, e := encoder.process(pcm)
			if len(encoded) == 0 {
				emptyFrames++
			} else {
				emptyFrames = 0
			}
			if e == nil && emptyFrames > 20 {
				e = errors.New("聲音編碼器未產生輸出")
			}
			if e != nil && encoder.hardware() {
				encoder.close()
				emptyFrames = 0
				encoder, e = open(1, int(applied.WireCodec()), applied.Bitrate(), 0)
				if e == nil {
					encoded, e = encoder.process(pcm)
					s.publish(Status{Generation: applied.Generation, Enabled: true, Codec: applied.Codec, Bitrate: applied.Bitrate()})
				}
			}
			if e != nil {
				stop()
				s.publish(Status{Generation: applied.Generation, Error: e.Error()})
				break
			}
			if len(encoded) > 0 && len(encoded) <= MaxPacket {
				sequence++
				_ = send(Packet{applied.Generation, sequence, applied.WireCodec(), encoded}.Marshal())
			}
		}
		if pending != nil {
			// 編碼及硬體備援完成後才搬動殘餘資料，保留整個緩衝區供下次擷取重用。
			pending = pending[:copy(pending, pending[consumed:])]
		}
		if capture != nil {
			next := capturePoll
			if time.Since(heard) > silenceHold {
				next = silentPoll
			}
			if next != poll {
				poll = next
				ticker.Reset(poll)
			}
		}
	}
}

// RunReceiver 只接受目前啟用世代；先開原生解碼器、後開播放裝置，不觸碰麥克風。
func RunReceiver(ctx context.Context, inbox <-chan []byte, settings func() Settings, report func(string), statusChanged ...func(Status)) {
	runReceiver(ctx, openDevice, inbox, settings, report, statusChanged...)
}

func runReceiver(ctx context.Context, open func(int, int, int, int) (device, error), inbox <-chan []byte, settings func() Settings, report func(string), statusChanged ...func(Status)) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var decoder, playback device
	var waiting [][]byte // 播放裝置開啟前累積的聲音。
	var current Settings
	var sequence uint64
	var lastPacket time.Time
	var failed bool
	var lastStatus Status
	publish := func(status Status) {
		if status == lastStatus {
			return
		}
		lastStatus = status
		for _, changed := range statusChanged {
			if changed != nil {
				changed(status)
			}
		}
	}
	stop := func() {
		if decoder != nil {
			decoder.close()
			decoder = nil
		}
		if playback != nil {
			playback.close()
			playback = nil
		}
		waiting = nil
		sequence = 0
		publish(Status{Generation: current.Generation})
	}
	defer stop()
	play := func(pcm []byte) error {
		if len(pcm) == 0 {
			return nil
		}
		if playback != nil {
			_, err := playback.process(pcm)
			return err
		}
		if waiting = append(waiting, pcm); len(waiting) < playbackLead {
			return nil
		}
		var err error
		if playback, err = open(4, 0, 0, 0); err != nil {
			return err
		}
		for _, pcm := range waiting {
			if _, err = playback.process(pcm); err != nil {
				return err
			}
		}
		waiting = nil
		return nil
	}
	// 缺包時保留播放裝置：重開會丟棄已排入的聲音，並使後續每包都可能中斷。
	fill := func(missing uint64) error {
		if decoder == nil || missing == 0 {
			return nil
		}
		if c, ok := decoder.(concealer); ok && missing <= maxConcealed {
			for range missing {
				pcm, err := c.conceal()
				if err == nil {
					err = play(pcm)
				}
				if err != nil {
					return err
				}
			}
			return nil
		}
		// 避免 AAC 濾波歷史影響缺口後的聲音。
		decoder.close()
		decoder = nil
		return nil
	}
	ticker := time.NewTicker(receiverPoll)
	defer ticker.Stop()
	for {
		var wire []byte
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case wire = <-inbox:
		}
		wanted := settings()
		if wanted != current {
			stop()
			current = wanted
			failed = false
			publish(Status{Generation: current.Generation})
		}
		if !current.Enabled || failed {
			continue
		}
		if len(wire) == 0 {
			if playback != nil && time.Since(lastPacket) > playbackIdle {
				stop()
			}
			continue
		}
		p, err := Parse(wire)
		if err != nil || p.Generation != current.Generation || p.Codec != current.WireCodec() || p.Sequence <= sequence {
			continue
		}
		if sequence > 0 {
			err = fill(p.Sequence - sequence - 1)
		}
		sequence = p.Sequence
		lastPacket = time.Now()
		if err == nil && decoder == nil {
			decoder, err = open(2, int(p.Codec), current.Bitrate(), 1)
		}
		var pcm []byte
		if err == nil {
			pcm, err = decoder.process(p.Data)
		}
		if err != nil && decoder != nil && decoder.hardware() {
			decoder.close()
			decoder, err = open(2, int(p.Codec), current.Bitrate(), 0)
			if err == nil {
				pcm, err = decoder.process(p.Data)
			}
		}
		if err == nil {
			err = play(pcm)
		}
		if err != nil {
			stop()
			failed = true
			publish(Status{Generation: current.Generation, Error: err.Error()})
			report(err.Error())
		} else if decoder != nil {
			publish(Status{Generation: current.Generation, Enabled: true, Codec: current.Codec, Bitrate: current.Bitrate(), Hardware: decoder.hardware()})
		}
	}
}
