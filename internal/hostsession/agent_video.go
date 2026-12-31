package hostsession

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"golang.org/x/image/draw"
	"image"
	"image/png"
	"sync"
	"time"
	"yourdesk/internal/agentvideo"
	"yourdesk/internal/framepool"
)

// gate 與送影格階段共用，暫停確認後不再排入影格；已在途影格由 ViewID 丟棄。
// view 由 desktopView 的鎖保護，截圖快取由 gate 保護。
type agentVideo struct {
	gate    sync.Mutex
	sendMu  sync.Mutex
	stop    context.CancelFunc // 傳送中影格的取消函式；切換視野時不必等它送完。
	pending int                // 等待變更視野的命令數。
	view    agentvideo.State
	data    []byte
	token   string
	expires time.Time
}

func newAgentVideo() *agentVideo {
	return &agentVideo{view: agentvideo.State{Mode: "streaming", Region: agentvideo.Full()}}
}

// beginSend 取得 gate。若有視野變更正在等候，返回的 context 已取消。
func (v *agentVideo) beginSend(parent context.Context) (context.Context, func()) {
	v.gate.Lock()
	ctx, cancel := context.WithCancel(parent)
	v.sendMu.Lock()
	v.stop = cancel
	if v.pending > 0 {
		cancel()
	}
	v.sendMu.Unlock()
	return ctx, func() {
		v.sendMu.Lock()
		v.stop = nil
		v.sendMu.Unlock()
		cancel()
		v.gate.Unlock()
	}
}

// lockForChange 先中止傳送中的影格；視野變更後它本來就會作廢，慢速網路上
// 等它送完可能超過命令期限。
func (v *agentVideo) lockForChange() {
	v.sendMu.Lock()
	v.pending++
	if v.stop != nil {
		v.stop()
	}
	v.sendMu.Unlock()
	v.gate.Lock()
	v.sendMu.Lock()
	v.pending--
	v.sendMu.Unlock()
}

type videoCommandRegistrar interface {
	RegisterCommandParams(string, func(context.Context, json.RawMessage) (any, error)) error
}

func (v *agentVideo) register(peer videoCommandRegistrar, configure func(context.Context, agentvideo.Request) (agentvideo.State, error), capture func(context.Context, agentvideo.State) (image.Image, error), allowed func() bool) {
	apply := func(snapshot bool) func(context.Context, json.RawMessage) (any, error) {
		return func(ctx context.Context, params json.RawMessage) (any, error) {
			var request agentvideo.Request
			if len(params) > 0 {
				if err := json.Unmarshal(params, &request); err != nil {
					return nil, err
				}
			}
			if err := request.Validate(); err != nil {
				return nil, err
			}
			v.lockForChange()
			defer v.gate.Unlock()
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !allowed() {
				return nil, fmt.Errorf("工作階段已結束")
			}
			state, err := configure(ctx, request)
			if err != nil {
				return nil, err
			}
			v.data = nil
			if !snapshot {
				return state, nil
			}
			img, err := capture(ctx, state)
			if err != nil {
				return nil, err
			}
			full := img
			img = state.Region.Crop(full)
			framepool.Put(full) // 裁切結果是另一份像素；系統緩衝區不等回收才釋放。
			if _, pixels := full.(*image.RGBA); !pixels || state.Mode == "paused" {
				framepool.Drain() // 沒有串流會重用整張像素；串流使用系統緩衝區時也是如此。
			}
			w, h := img.Bounds().Dx(), img.Bounds().Dy()
			if max(w, h) > 1280 {
				scale := 1280.0 / float64(max(w, h))
				w = max(1, int(float64(w)*scale))
				h = max(1, int(float64(h)*scale))
				small := image.NewRGBA(image.Rect(0, 0, w, h))
				draw.ApproxBiLinear.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
				img = small
			}
			var data bytes.Buffer
			if err = png.Encode(&data, img); err != nil {
				return nil, err
			}
			if err = ctx.Err(); err != nil {
				return nil, err
			}
			if data.Len() > agentvideo.MaxBytes {
				return nil, fmt.Errorf("截圖超過傳輸上限")
			}
			state.Width, state.Height, state.Bytes, state.Token = w, h, data.Len(), rand.Text()
			v.data = data.Bytes()
			v.expires = time.Now().Add(35 * time.Second)
			// 快取只供本連線讀取，不落地保存。
			v.token = state.Token
			return state, nil
		}
	}
	_ = peer.RegisterCommandParams("video.stream", apply(false))
	_ = peer.RegisterCommandParams("video.snapshot", apply(true))
	_ = peer.RegisterCommandParams("video.snapshot.read", func(ctx context.Context, params json.RawMessage) (any, error) {
		var r agentvideo.Read
		if err := json.Unmarshal(params, &r); err != nil {
			return nil, err
		}
		v.gate.Lock()
		defer v.gate.Unlock()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !allowed() {
			return nil, fmt.Errorf("工作階段已結束")
		}
		if time.Now().After(v.expires) {
			v.data = nil
		}
		if r.Token == "" || r.Token != v.token || r.Offset < 0 || r.Offset >= len(v.data) {
			return nil, fmt.Errorf("截圖已過期或讀取範圍無效")
		}
		return append([]byte(nil), v.data[r.Offset:min(r.Offset+agentvideo.ChunkSize, len(v.data))]...), nil
	})
	_ = peer.RegisterCommandParams("video.snapshot.close", func(ctx context.Context, params json.RawMessage) (any, error) {
		var r agentvideo.Read
		if err := json.Unmarshal(params, &r); err != nil {
			return nil, err
		}
		v.gate.Lock()
		defer v.gate.Unlock()
		if r.Token != "" && r.Token == v.token {
			v.data = nil
		}
		return map[string]bool{"closed": true}, nil
	})
}
