package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"math/rand/v2"
	"testing"

	"yourdesk/internal/agentremote"
	"yourdesk/internal/agentvideo"
	"yourdesk/internal/p2p"
	"yourdesk/internal/video"
)

// modelFrame 是模擬被控端送出的一張影格，與套用後應有的畫面。
type modelFrame struct {
	p2p.Frame
	image     *image.RGBA // 影格本身的內容；JPEG 相依影格只有變動的區塊。
	after     string      // 套用後的完整畫面。
	reference uint64      // 影片的相依影格參照的序號。
}

// modelDecoder 以序號代替真正的編碼內容；參照不連續時不回報錯誤，而是如同真正的解碼器輸出錯亂的畫面。
type modelDecoder struct {
	frames []modelFrame
	last   uint64
	codec  video.WireCodec
	usable bool
	random *rand.Rand
}

func (d *modelDecoder) lookup(payload []byte) modelFrame {
	return d.frames[binary.LittleEndian.Uint64(payload)-1]
}

func cloned(source *image.RGBA) *image.RGBA {
	copied := *source
	copied.Pix = append([]byte(nil), source.Pix...)
	return &copied
}

type modelJPEG struct{ *modelDecoder }

func (d modelJPEG) Decode(payload []byte) (image.Image, error) {
	if d.random.IntN(40) == 0 {
		return nil, errors.New("模擬解碼失敗")
	}
	return cloned(d.lookup(payload).image), nil
}
func (modelJPEG) Backend() string { return "model" }
func (modelJPEG) Hardware() bool  { return false }
func (modelJPEG) Close() error    { return nil }

type modelVideo struct{ *modelDecoder }

func (d modelVideo) Decode(codec video.WireCodec, payload []byte) (image.Image, error) {
	frame := d.lookup(payload)
	if (!d.usable || d.codec != codec) && !frame.Keyframe {
		return nil, video.ErrNeedKeyframe
	}
	if d.random.IntN(40) == 0 {
		d.usable = false
		return nil, errors.New("模擬解碼失敗")
	}
	d.usable, d.codec = true, codec
	picture := cloned(frame.image)
	if !frame.Keyframe && frame.reference != d.last {
		clear(picture.Pix)
	}
	d.last = frame.Sequence
	return picture, nil
}
func (d modelVideo) Interrupt()         { d.usable = false }
func (d modelVideo) Close()             { d.usable = false }
func (modelVideo) Backend() string      { return "model" }
func (modelVideo) DecodingMode() string { return "software" }

// modelHost 依照被控端的規則送出影格與螢幕資訊。
type modelHost struct {
	pictures [2]*image.RGBA
	selected int
	request  uint64
	view     uint64
	paused   bool
	codec    byte
	keyframe bool
	decoder  *modelDecoder
	random   *rand.Rand
	frames   []p2p.Frame
	controls []p2p.Control
	valid    map[string]bool // 曾經送出的畫面。
}

func pictureKey(display int, view uint64, picture *image.RGBA) string {
	return fmt.Sprintf("%d/%d/%v/%x", display, view, picture.Bounds().Size(), picture.Pix)
}

func (h *modelHost) current() string {
	return pictureKey(h.selected, h.view, h.pictures[h.selected])
}

func (h *modelHost) emit(img *image.RGBA, x, y int, keyframe bool) {
	size := h.pictures[h.selected].Bounds().Size()
	sequence := uint64(len(h.decoder.frames) + 1)
	frame := p2p.Frame{ViewID: h.view, Sequence: sequence, Display: h.selected, Codec: h.codec, Width: uint32(size.X), Height: uint32(size.Y), X: uint32(x), Y: uint32(y), Keyframe: keyframe, JPEG: binary.LittleEndian.AppendUint64(nil, sequence)}
	h.decoder.frames = append(h.decoder.frames, modelFrame{Frame: frame, image: cloned(img), after: h.current(), reference: sequence - 1})
	h.valid[h.current()] = true
	h.frames = append(h.frames, frame)
}

// capture 送出一次擷取；changes 為 0 時桌面靜止，只有需要完整影格時才送。
func (h *modelHost) capture(changes int) {
	if h.paused {
		return
	}
	picture := h.pictures[h.selected]
	size := picture.Bounds().Size()
	keyframe := h.keyframe
	h.keyframe = false
	for range changes {
		x, y := h.random.IntN(size.X), h.random.IntN(size.Y)
		at := picture.PixOffset(x, y)
		binary.LittleEndian.PutUint32(picture.Pix[at:], h.random.Uint32()|1)
		if h.codec == 0 && !keyframe {
			tile := image.NewRGBA(image.Rect(0, 0, 1, 1))
			copy(tile.Pix, picture.Pix[at:at+4])
			h.emit(tile, x, y, false)
		}
	}
	if keyframe || h.codec != 0 && changes > 0 {
		h.emit(picture, 0, 0, keyframe)
	}
}

func (h *modelHost) announce() {
	display := h.selected
	h.controls = append(h.controls, p2p.Control{Type: "displays", Display: &display, DisplayCount: len(h.pictures), DisplayRequest: h.request})
}

func (h *modelHost) show(display int) {
	h.selected, h.keyframe = display, true
	h.announce()
}

// 任意順序的遺失、佇列滿載、切換螢幕、切換視野與解碼失敗下，畫面必須始終是對方送過的完整畫面；
// 網路恢復且桌面靜止後，必須與對方目前的畫面相同。
func TestFrameDecoderNeverShowsWrongPicture(t *testing.T) {
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	defer slog.SetDefault(previous)
	rounds := 10000
	if testing.Short() {
		rounds = 400
	}
	for round := range rounds {
		if message := decoderRound(uint64(round)); message != "" {
			t.Fatalf("第 %d 輪：%s", round, message)
		}
	}
}

func decoderRound(seed uint64) string {
	random := rand.New(rand.NewPCG(seed, 1))
	model := &modelDecoder{random: random}
	host := &modelHost{decoder: model, random: random, keyframe: true, valid: map[string]bool{}}
	for i := range host.pictures {
		host.pictures[i] = image.NewRGBA(image.Rect(0, 0, 2+i, 2))
		for at := range host.pictures[i].Pix {
			host.pictures[i].Pix[at] = byte(random.Uint32()) | 1
		}
	}
	host.announce()
	g := &game{}
	decoder := newFrameDecoder(context.Background(), g, modelJPEG{model}, func() {})
	decoder.video = modelVideo{model}
	var queue []receivedFrame
	var viewReply func()
	var log []string
	note := func(format string, args ...any) { log = append(log, fmt.Sprintf(format, args...)) }
	submit := func(f receivedFrame) bool {
		if len(queue) >= 4 {
			return false
		}
		queue = append(queue, f)
		return true
	}
	deliver := func(lose bool) {
		if len(host.frames) == 0 {
			return
		}
		f := host.frames[0]
		host.frames = host.frames[1:]
		if lose {
			note("遺失 %d", f.Sequence)
			host.keyframe = true // 被控端由序號回報得知後補送。
			return
		}
		note("收到 %d 完整=%v 排入=%v", f.Sequence, f.Keyframe, decoder.recovery.submit(f, submit))
	}
	decode := func() string {
		if len(queue) == 0 {
			return ""
		}
		f := queue[0]
		queue = queue[1:]
		decoder.decode(f)
		note("解碼 %d 待補=%v", f.Sequence, decoder.recovery.pending())
		if g.frame != nil && !host.valid[pictureKey(int(g.frameDisplay), g.frameViewID, g.frame)] {
			return "顯示了對方沒有送過的畫面"
		}
		return ""
	}
	control := func() {
		if len(host.controls) > 0 {
			if g.receiveDisplays(host.controls[0]) {
				decoder.recovery.request()
			}
			host.controls = host.controls[1:]
		}
	}
	// 對應 openViewerConnection 中 recovery.run 的要求，與影片無法解碼後重新公告的格式。
	repair := func(lost bool) {
		if decoder.videoFailed.Load() && host.codec != 0 {
			host.codec, host.keyframe = 0, true
		}
		if decoder.recovery.pending() && !g.agentPaused && !g.agentViewChanging && !lost {
			host.keyframe = true
		}
	}
	changeView := func(mode string, fail bool) {
		if g.agentViewChanging {
			return
		}
		g.agentViewChanging = true
		note("切換視野 %q 失敗=%v", mode, fail)
		result := agentVideoResult{local: true, state: agentvideo.State{ViewID: host.view, Mode: mode, Region: agentvideo.Full()}}
		if fail {
			result.out.Error = "模擬失敗"
		} else {
			host.view++
			host.paused, host.keyframe = mode == "paused", true
			result.state.ViewID = host.view
		}
		viewReply = func() {
			g.applyAgentVideo(result)
			// applyAgentVideo 在恢復串流時會要求一次完整影格，可能逾時；模型沒有真正的連線，在此代替。
			host.keyframe = host.keyframe || !fail && !g.agentPaused && random.IntN(3) != 0
			viewReply = nil
		}
	}
	selectDisplay := func(display int) {
		// 對應 changeDisplay；被控端在收到後回覆。
		if !g.displayKnown || g.displayPending || g.display == display {
			return
		}
		g.displayRequest++
		g.display, g.displayPending = display, true
		host.request = g.displayRequest
		note("選擇螢幕 %d", display)
		host.show(display)
	}
	for range 30 + random.IntN(90) {
		switch random.IntN(16) {
		case 0, 1, 2:
			host.capture(1 + random.IntN(3))
		case 3, 4, 5, 6:
			deliver(random.IntN(12) == 0)
		case 7, 8, 9, 10:
			if message := decode(); message != "" {
				return fmt.Sprintf("%s %v", message, log)
			}
		case 11:
			control()
		case 12:
			repair(random.IntN(4) == 0)
		case 13:
			if random.IntN(2) == 0 {
				selectDisplay(random.IntN(2))
			} else if random.IntN(3) == 0 {
				note("對方改為螢幕 %d", 1-host.selected)
				host.show(1 - host.selected)
			}
		case 14:
			if viewReply != nil {
				viewReply()
			} else if random.IntN(3) == 0 {
				changeView([]string{"", "", "paused"}[random.IntN(3)], random.IntN(2) == 0)
			}
		case 15:
			if next := byte(random.IntN(3)); next != host.codec && !decoder.videoFailed.Load() {
				host.codec, host.keyframe = next, true
			}
		}
	}
	// 網路恢復、桌面靜止；暫停的視野先恢復。
	if viewReply != nil {
		viewReply()
	}
	if g.agentPaused {
		changeView("", false)
		viewReply()
	}
	note("靜止")
	for range 60 {
		host.capture(0)
		for len(host.controls) > 0 {
			control()
		}
		for len(host.frames) > 0 || len(queue) > 0 {
			deliver(false)
			if message := decode(); message != "" {
				return fmt.Sprintf("%s %v", message, log)
			}
		}
		repair(false)
	}
	switch {
	case g.frame == nil:
		return fmt.Sprintf("沒有畫面 %v", log)
	case pictureKey(int(g.frameDisplay), g.frameViewID, g.frame) != host.current():
		return fmt.Sprintf("停在舊畫面：螢幕 %d／%d，視野 %d／%d，待補 %v %v", g.frameDisplay, host.selected, g.frameViewID, host.view, decoder.recovery.pending(), log)
	case g.displayPending || decoder.recovery.pending():
		return fmt.Sprintf("仍在等待：螢幕 %v 畫面 %v %v", g.displayPending, decoder.recovery.pending(), log)
	}
	return ""
}

// 控制訊息可能比影格先到或後到；略過的影格不可遺忘，也不可在缺少它的畫面上繼續疊加。
func TestFrameDecoderRecoversSkippedFrames(t *testing.T) {
	setup := func() (*frameDecoder, *modelHost, func(int)) {
		model := &modelDecoder{random: rand.New(rand.NewPCG(1, 1))}
		host := &modelHost{decoder: model, random: model.random, valid: map[string]bool{}, keyframe: true}
		for i := range host.pictures {
			host.pictures[i] = image.NewRGBA(image.Rect(0, 0, 2, 2))
		}
		decoder := newFrameDecoder(context.Background(), &game{}, modelJPEG{model}, func() {})
		return decoder, host, func(display int) {
			if decoder.game.receiveDisplays(p2p.Control{Type: "displays", Display: &display, DisplayCount: 2}) {
				decoder.recovery.request()
			}
		}
	}
	run := func(d *frameDecoder, h *modelHost) {
		for _, f := range h.frames {
			d.decode(receivedFrame{Frame: f, recoveryEpoch: d.recovery.epoch()})
		}
		h.frames = nil
	}
	t.Run("完整影格早於切換通知", func(t *testing.T) {
		d, h, notify := setup()
		notify(0)
		h.capture(0)
		run(d, h)
		h.show(1)
		h.capture(0)
		run(d, h)
		if notify(1); !d.recovery.pending() {
			t.Error("沒有要求補送新螢幕的畫面")
		}
		h.keyframe = true
		h.capture(0)
		run(d, h)
		if notify(1); d.recovery.pending() || d.game.displayPending || d.game.frameDisplay != 1 {
			t.Error("顯示新螢幕後仍在等待")
		}
	})
	t.Run("短暫切換又切回", func(t *testing.T) {
		d, h, notify := setup()
		notify(0)
		h.capture(0)
		run(d, h)
		h.capture(1)
		notify(1)
		run(d, h)
		// 網路端已收到通知、尚未要求補送時，解碼工作者可能先處理下一塊。
		display := 0
		d.game.receiveDisplays(p2p.Control{Type: "displays", Display: &display, DisplayCount: 2})
		before := fmt.Sprint(d.game.frame.Pix)
		h.capture(1)
		run(d, h)
		if fmt.Sprint(d.game.frame.Pix) != before || !d.recovery.pending() {
			t.Error("缺少一塊仍繼續疊加")
		}
	})
	t.Run("顯示新螢幕後忘記先前略過的影格", func(t *testing.T) {
		d, h, notify := setup()
		notify(0)
		h.capture(0)
		run(d, h)
		h.capture(1)
		notify(1)
		h.show(1)
		h.capture(0)
		run(d, h)
		if notify(0); d.recovery.pending() {
			t.Error("正常切換回原螢幕時多要求了一次完整影格")
		}
	})
	t.Run("切換視野失敗", func(t *testing.T) {
		d, h, _ := setup()
		h.capture(0)
		run(d, h)
		h.capture(1)
		d.game.agentViewChanging = true
		run(d, h)
		d.game.applyAgentVideo(agentVideoResult{local: true, out: agentremote.Response{Error: "逾時"}})
		if !d.recovery.pending() {
			t.Error("沒有要求補送切換期間略過的影格")
		}
	})
}
