package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"yourdesk/internal/p2p"
)

//go:embed fixtures/video-*-1080.json
var videoFixtures embed.FS

type videoPacket struct {
	Keyframe bool   `json:"keyframe"`
	Data     []byte `json:"data"`
}
type videoFixture struct {
	Codec  byte          `json:"codec"`
	Width  int           `json:"width"`
	Height int           `json:"height"`
	Frames []videoPacket `json:"frames"`
}

// 在真實 P2P 上重播包含 IDR／相依幀的合成 GOP；只供 androidTest 使用。
type videoSmoke struct {
	mu             sync.Mutex
	fixtures       map[byte]videoFixture
	codec          byte
	index          int
	drop, paused   bool
	burst          bool
	held           []p2p.Frame
	sent, requests uint64
	reported       time.Time // 上次送出螢幕狀態；只由傳送影格的執行緒使用。
}

func newVideoSmoke() *videoSmoke {
	v := &videoSmoke{fixtures: make(map[byte]videoFixture)}
	for _, name := range []string{"h264", "hevc"} {
		data, err := videoFixtures.ReadFile("fixtures/video-" + name + "-1080.json")
		if err != nil {
			panic(err)
		}
		var f videoFixture
		if err := json.Unmarshal(data, &f); err != nil {
			panic(err)
		}
		if len(f.Frames) != 60 || !f.Frames[0].Keyframe || f.Frames[1].Keyframe {
			panic("無效合成 GOP")
		}
		v.fixtures[f.Codec] = f
	}
	return v
}

func (v *videoSmoke) control(c p2p.Control) {
	if c.Type != "video-capabilities" {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.codec == 0 {
		return
	}
	for _, codec := range c.Codecs {
		if codec == v.codec {
			return
		}
	}
	v.codec, v.index = 0, 0
}

func (v *videoSmoke) attach(peer *p2p.Peer) {
	register := func(name string, run func() any) {
		if err := peer.RegisterCommand(name, func(context.Context) (any, error) {
			v.mu.Lock()
			defer v.mu.Unlock()
			return run(), nil
		}); err != nil {
			panic(err)
		}
	}
	for codec, name := range map[byte]string{0: "jpeg", 1: "h264", 2: "hevc"} {
		register("smoke.video."+name, func() any {
			v.codec, v.index, v.drop, v.paused = codec, 0, false, false
			v.burst, v.held = false, nil
			v.sent, v.requests = 0, 0
			return map[string]byte{"codec": codec}
		})
	}
	register("smoke.video.drop", func() any { v.drop = true; return nil })
	register("smoke.video.burst", func() any { v.burst = true; return nil })
	register("smoke.video.pause", func() any { v.paused = true; return nil }) // 桌面靜止：保留編碼但不送影格。
	register("smoke.video.status", func() any {
		return map[string]any{"codec": v.codec, "sent": v.sent, "keyframeRequests": v.requests}
	})
	register("video.keyframe", func() any {
		v.index = 0
		v.requests++
		return map[string]bool{"accepted": true}
	})
}

func (v *videoSmoke) send(peer *p2p.Peer, sequence uint64) bool {
	v.mu.Lock()
	if v.codec == 0 {
		v.mu.Unlock()
		return false
	}
	if v.paused {
		v.mu.Unlock()
		return true
	}
	f := v.fixtures[v.codec]
	p := f.Frames[v.index]
	v.index = (v.index + 1) % len(f.Frames)
	skip := v.drop && !p.Keyframe
	if skip {
		v.drop = false
	}
	frame := p2p.Frame{Sequence: sequence, Display: 0, Codec: f.Codec,
		Width: uint32(f.Width), Height: uint32(f.Height), Keyframe: p.Keyframe, JPEG: p.Data}
	frames := []p2p.Frame{frame}
	if v.burst && !skip {
		// 無線網路定期切換頻道（例如 macOS 的 AWDL）時，影格會停頓後一次送達。
		if v.held = append(v.held, frame); time.Now().UnixMilli()%524 < 110 {
			v.mu.Unlock()
			return true
		}
		frames, v.held = v.held, nil
	}
	v.mu.Unlock()
	if skip {
		return true
	} // 留下序號缺口，驗證接收端要求 IDR 並恢復。
	if now := time.Now(); now.Sub(v.reported) >= time.Second { // 與正式被控端相同，不隨每張影格送出。
		v.reported = now
		current := 0
		_ = peer.SendControl(p2p.Control{Type: "displays", Display: &current, DisplayCount: 1})
	}
	// 與正式被控端相同，未確認的資料太多時先等待，量到的停頓才有代表性。
	var err error
	for _, frame := range frames {
		if err = peer.SendFrameLimited(context.Background(), frame, func() int { return 12_000_000 }); err != nil {
			break
		}
	}
	v.mu.Lock()
	if err == nil {
		v.sent += uint64(len(frames))
	} else {
		v.index = 0
	}
	v.mu.Unlock()
	return true
}

func (v *videoSmoke) String() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return fmt.Sprintf("codec=%d sent=%d keyframeRequests=%d", v.codec, v.sent, v.requests)
}
