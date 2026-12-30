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
	// 系統每 10～20 ms 才提供一批聲音，固定每 5 ms 檢查時大多沒有資料，喚醒執行緒的成本卻與編碼相當。
	// 因此送出一包後，等到足以湊滿下一包的那一批即將到達時才檢查，其後每隔這麼久檢查一次。
	captureStep = 2 * time.Millisecond
	// 檢查這麼多次仍未湊滿，表示系統暫時沒有提供聲音，改回 capturePoll。
	captureSteps = 5
	// 完全無聲這麼久後停止編碼與傳送。macOS 沒有聲音時仍持續提供全零資料，
	// Windows 則不提供；接收端 0.5 秒沒有封包就會釋放播放裝置，兩個平台因此行為一致。
	silenceHold = 3 * time.Second
	// 無聲期間放慢檢查；最多晚這麼久送出第一包，擷取緩衝足以保留期間的聲音。
	silentPoll = 20 * time.Millisecond

	// 擷取途中失效（例如音效裝置移除、螢幕關閉）時立即重新開啟；仍失敗則由此間隔起逐次加倍。
	captureRetry      = time.Second
	captureRetryLimit = 30 * time.Second
	// 開啟後運作不到這麼久又失效，視為連續失敗。
	captureStable = 10 * time.Second

	playbackIdle = 500 * time.Millisecond
	// 播放途中失效時，系統可能需要一點時間才切換到另一個輸出裝置；在 playbackRecover 內持續重試。
	playbackRetry   = 300 * time.Millisecond
	playbackRecover = 5 * time.Second
	// 封包到達時就會套用設定；此間隔只負責發現沒有封包時的變更與釋放播放裝置。
	receiverPoll = 250 * time.Millisecond

	// 開始播放前先累積這麼多包（約 60 ms），吸收網路抖動；太少會在開頭反覆中斷。
	playbackLead = 3
	// 不足 playbackLead 而後續沒有封包時，等待這麼久就播放；很短的提示音才不會遺失。
	playbackSettle = 100 * time.Millisecond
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

// pcmDuration 是這麼多位元組的聲音長度。
func pcmDuration(size int) time.Duration {
	return time.Duration(size/(2*Channels)) * time.Second / SampleRate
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
	var opened, retryAt time.Time
	var retry time.Duration
	poll, steps := capturePoll, 0
	batch, expected := 0, 0 // 系統每批提供的位元組數，尚未得知時為 0；下次檢查時最多應取得的量。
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
		emptyFrames, steps, batch, expected = 0, 0, 0, 0
	}
	defer stop()
	ticker := time.NewTicker(capturePoll)
	defer ticker.Stop()
	ticker.Stop()
	start := func() error {
		pref := 1
		if applied.Codec == "aac-software" {
			pref = 0
		}
		var err error
		encoder, err = open(1, int(applied.WireCodec()), applied.Bitrate(), pref)
		if err == nil {
			capture, err = open(3, 0, 0, 0)
		}
		if err != nil {
			stop()
			return err
		}
		opened = time.Now()
		heard, poll = opened, capturePoll
		ticker.Reset(poll)
		s.publish(Status{Generation: applied.Generation, Enabled: true, Codec: applied.Codec, Bitrate: applied.Bitrate(), Hardware: encoder.hardware()})
		return nil
	}
	postpone := func(cause error) {
		retry = min(max(captureRetry, retry*2), captureRetryLimit)
		retryAt = time.Now().Add(retry)
		s.publish(Status{Generation: applied.Generation, Error: cause.Error()})
	}
	// broken 處理運作途中的失效。序號延續，同一世代的接收端才會接受重新開啟後的聲音。
	broken := func(cause error) {
		stop()
		if time.Since(opened) >= captureStable {
			retry = 0
			if start() == nil {
				return
			}
		}
		postpone(cause)
	}
	s.mu.Lock()
	if s.changed == nil {
		s.changed = make(chan struct{}, 1)
	}
	changed := s.changed
	s.mu.Unlock()
	for {
		renewed := false
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-changed:
			renewed = true
		}
		wanted := s.snapshot()
		if wanted != applied {
			stop()
			ticker.Stop()
			applied = wanted
			sequence = 0
			retry, retryAt = 0, time.Time{}
			status := Status{Generation: wanted.Generation, Codec: wanted.Codec, Bitrate: wanted.Bitrate()}
			if !wanted.Enabled {
				s.publish(status)
			} else if err := start(); err != nil {
				// 一開始就無法開啟，通常是權限或裝置問題，重試沒有幫助。
				status.Error = err.Error()
				s.publish(status)
			}
		} else if capture == nil && !retryAt.IsZero() && !time.Now().Before(retryAt) {
			// 檢視端每秒更新租約，藉此喚醒並重試。
			if err := start(); err != nil {
				postpone(err)
			}
		}
		if capture == nil || encoder == nil {
			ticker.Stop()
			continue
		}
		data, err := capture.process(nil)
		if err != nil {
			broken(err)
			continue
		}
		if len(data) > 0 && poll <= capturePoll {
			batch = len(data) // 檢查間隔比一批短，取得的就是一批。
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
				broken(e)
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
		if capture != nil && (consumed > 0 || !renewed) { // 更新租約不改變檢查聲音的時間。
			next := capturePoll
			if consumed > 0 {
				steps = 0
			}
			// 停頓後一次取得數批，無從得知下一批何時到達；改以短間隔檢查，同時重新量測每批的長度。
			backlog := len(data) > expected
			expected = batch
			switch {
			case time.Since(heard) > silenceHold:
				next = silentPoll
			case consumed > 0 && batch > 0 && !backlog:
				expected = (frameBytes - len(pending) + batch - 1) / batch * batch
				next = max(captureStep, pcmDuration(expected)-captureStep)
			case steps < captureSteps:
				steps++
				next = captureStep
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
	var waiting [][]byte // 開始播放或用盡後重新開始前累積的聲音。
	var pace pacer
	var opened, broken, reopenAt time.Time // 播放裝置開啟、失效及可再次嘗試的時間。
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
		pace = pacer{}
		broken, reopenAt = time.Time{}, time.Time{}
		sequence = 0
		publish(Status{Generation: current.Generation})
	}
	defer stop()
	// reopen 判斷失效後是否稍後再試；一開始就無法播放，或持續失敗太久時回報錯誤。
	reopen := func(err error) error {
		if broken.IsZero() || time.Since(broken) > playbackRecover {
			return err
		}
		reopenAt = time.Now().Add(playbackRetry)
		return nil
	}
	output := func(pcm []byte) error {
		_, err := playback.process(pace.apply(pcm))
		if err == nil {
			return nil
		}
		playback.close()
		playback = nil
		waiting, pace = nil, pacer{}
		if time.Since(opened) > playbackRecover {
			broken, reopenAt = time.Now(), time.Time{} // 正常運作後失效：由後續的聲音立即重新開啟。
			return nil
		}
		return reopen(err)
	}
	flush := func() error {
		ready := waiting
		waiting = nil
		if playback == nil {
			if time.Now().Before(reopenAt) {
				return nil
			}
			device, err := open(4, 0, 0, 0)
			if err != nil {
				return reopen(err)
			}
			playback, opened = device, time.Now()
		}
		for _, pcm := range ready {
			if err := output(pcm); err != nil || playback == nil {
				return err
			}
		}
		return nil
	}
	play := func(pcm []byte) error {
		if len(pcm) == 0 {
			return nil
		}
		if playback != nil && len(waiting) == 0 {
			depth, known := time.Duration(0), false
			if q, ok := playback.(queuer); ok {
				depth, known = q.queued()
			}
			if !known || depth > 0 {
				if known {
					pace.observe(depth, time.Now())
				}
				return output(pcm)
			}
			// 已經用盡。立即播放這一包仍沒有餘裕，之後每包都可能中斷，因此重新累積。
			pace.drained()
		}
		if waiting = append(waiting, pcm); len(waiting) < playbackLead {
			return nil
		}
		return flush()
	}
	fail := func(err error) {
		stop()
		failed = true
		publish(Status{Generation: current.Generation, Error: err.Error()})
		report(err.Error())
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
	poll := receiverPoll
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		next := receiverPoll
		if len(waiting) > 0 {
			next = playbackSettle
		}
		if next != poll {
			poll = next
			ticker.Reset(poll)
		}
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
			} else if len(waiting) > 0 {
				if err := flush(); err != nil {
					fail(err)
				}
			} else if playback == nil && time.Since(lastPacket) > playbackIdle {
				// 播放裝置失效後，網路也中斷：被控端的租約到期後會從頭編號，不可再與先前的序號比較。
				sequence = 0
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
			fail(err)
		} else if decoder != nil {
			publish(Status{Generation: current.Generation, Enabled: true, Codec: current.Codec, Bitrate: current.Bitrate(), Hardware: decoder.hardware()})
		}
	}
}
