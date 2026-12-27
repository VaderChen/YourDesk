package hostsession

import (
	"context"
	"crypto/rand"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
	"yourdesk/internal/p2p"
	"yourdesk/internal/streamconfig"
	"yourdesk/internal/video"
)

// viewerSettings 是連線端公告的解碼能力與要求的串流設定。
// 由訊息處理端寫入，編碼與傳送階段讀取。
type viewerSettings struct {
	session string                     // 只接受屬於這次連線的設定。
	reply   func(*streamconfig.Result) // 回覆設定是否採用。
	pending chan streamconfig.Request  // 尚未套用的最新設定。

	codecs, hardwareCodecs atomic.Uint32 // 以格式編號為位元位置。
	references             atomic.Bool   // 能解碼需要參考先前影格的串流。
	announced              chan struct{} // 收到第一次能力公告後關閉。
	announceOnce           sync.Once
	limit                  atomic.Int64 // 收到設定就更新，排隊中與傳送中的影格立即採用。

	versioned atomic.Bool // 已收到新版設定，之後忽略舊版格式。
	revision  atomic.Uint64
	result    atomic.Pointer[streamconfig.Result]
}

func newViewerSettings(reply func(*streamconfig.Result)) *viewerSettings {
	s := &viewerSettings{session: rand.Text(), reply: reply, pending: make(chan streamconfig.Request, 1), announced: make(chan struct{})}
	s.limit.Store(streamconfig.DefaultTransmitLimit)
	return s
}

func codecMask(codecs []byte) (mask uint32) {
	for _, codec := range codecs {
		if codec == byte(video.WireH264) || codec == byte(video.WireHEVC) || codec == byte(video.WireAV1) {
			mask |= 1 << codec
		}
	}
	return mask
}

// announce 處理解碼能力公告。
func (s *viewerSettings) announce(c p2p.Control) {
	s.references.Store(c.KeyframeInterval == 10)
	mask := codecMask(c.Codecs)
	s.hardwareCodecs.Store(codecMask(c.HardwareDecodeCodecs) & mask)
	s.codecs.Store(mask)
	s.announceOnce.Do(func() { close(s.announced) })
}

// awaitCodecs 等待第一次能力公告。不等待就會先送一張完整 JPEG，隨即又以影片格式重送同一個畫面。
// 新版連線端的公告隨交握送達，此時立即返回；舊版在通道開啟後才公告，因此開啟後才開始計時，
// 不公告能力的更舊版本最多再等待 limit。
func (s *viewerSettings) awaitCodecs(ctx context.Context, opened, ended <-chan struct{}, limit time.Duration) {
	select {
	case <-s.announced:
		return
	case <-opened:
	case <-ended:
		return
	case <-ctx.Done():
		return
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-s.announced:
	case <-timer.C:
	case <-ended:
	case <-ctx.Done():
	}
}

// configure 處理新版與舊版的串流設定。
func (s *viewerSettings) configure(c p2p.Control) {
	var request streamconfig.Request
	if c.Type == "stream-config" {
		if c.StreamConfig == nil {
			return
		}
		request = *c.StreamConfig
		err := request.Validate()
		if request.SessionID != s.session || request.Revision == 0 {
			err = fmt.Errorf("串流設定工作階段或序號無效")
		}
		if err != nil {
			s.reply(&streamconfig.Result{SessionID: s.session, Revision: request.Revision, Error: err.Error()})
			return
		}
		if request.Revision <= s.revision.Load() {
			if result := s.result.Load(); result != nil && result.Revision == request.Revision {
				s.reply(result)
			}
			return
		}
		s.versioned.Store(true)
		s.revision.Store(request.Revision)
	} else {
		if s.versioned.Load() {
			return
		}
		request = streamconfig.ComposeLegacy(c.Profile, c.ViewWidth, c.ViewHeight, c.ImageEnhancement)
		if request.Validate() != nil {
			return
		}
	}
	s.limit.Store(int64(request.TransmitLimit()))
	select {
	case <-s.pending:
	default:
	}
	select {
	case s.pending <- request:
	default:
	}
}

// applied 回覆實際採用的設定；內容相同時不重複傳送。
func (s *viewerSettings) applied(result *streamconfig.Result) {
	result.SessionID, result.Accepted = s.session, true
	if previous := s.result.Load(); previous == nil || *previous != *result {
		s.result.Store(result)
		s.reply(result)
	}
}

func (s *viewerSettings) transmitLimit() int { return int(s.limit.Load()) }
