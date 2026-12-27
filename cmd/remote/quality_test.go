package main

import (
	"testing"
	"time"
	"yourdesk/internal/streamconfig"
)

func TestStreamSlowsOnlyAfterWindowStaysHidden(t *testing.T) {
	now := time.Now()
	g := &game{}
	after := func(d time.Duration) bool { return g.streamUnwatched(now.Add(d)) }
	if after(0) || after(time.Hour) {
		t.Fatal("看得到視窗時不應放慢")
	}
	g.redraw.hidden = true
	if after(0) || after(unwatchedDelay-time.Millisecond) {
		t.Fatal("短暫遮住就放慢")
	}
	if !after(unwatchedDelay) || !after(time.Hour) {
		t.Fatal("一直看不到時沒有放慢")
	}
	g.redraw.hidden = false
	if after(time.Hour) {
		t.Fatal("重新看到時沒有立即恢復")
	}
	g.redraw.hidden = true
	if after(time.Hour) || !after(time.Hour+unwatchedDelay) {
		t.Fatal("再次遮住時沒有重新計時")
	}
	// 背景操作與自動調校需要即時畫面。
	g.agentUsedAt = now.Add(2 * time.Hour)
	if after(2*time.Hour + agentWatches - time.Millisecond) {
		t.Fatal("背景操作期間放慢")
	}
	if after(2*time.Hour+agentWatches) || !after(2*time.Hour+agentWatches+unwatchedDelay) {
		t.Fatal("背景操作結束後沒有恢復節省")
	}
	fpsProbeUntil.Store(now.Add(4 * time.Hour).UnixMilli())
	defer fpsProbeUntil.Store(0)
	if after(3 * time.Hour) {
		t.Fatal("自動調校期間放慢，會量到錯誤的張數")
	}
	fpsProbeUntil.Store(0)
	g.agentHeadless = true
	if after(5*time.Hour) || after(6*time.Hour) {
		t.Fatal("沒有視窗的背景連線不適用")
	}
}

func TestUnwatchedLimitNeverRaisesSettings(t *testing.T) {
	limit := func(n int) streamconfig.FPS { return streamconfig.FPS{Mode: "limit", Limit: n} }
	cbr := func(n int) streamconfig.Rate { return streamconfig.Rate{Mode: "cbr", TargetBps: n} }
	inherit := streamconfig.Rate{Mode: "inherit"}
	for name, test := range map[string]struct {
		fps, wantFPS   streamconfig.FPS
		rate, wantRate streamconfig.Rate
	}{
		"預設":      {limit(20), limit(5), cbr(12_000_000), cbr(1_500_000)},
		"沒有張數上限":  {streamconfig.FPS{Mode: "inherit"}, limit(5), inherit, inherit},
		"原本就較低":   {limit(3), limit(3), cbr(500_000), cbr(500_000)},
		"不低於一百萬":  {limit(5), limit(5), cbr(4_000_000), cbr(1_000_000)},
		"較高的流量上限": {limit(60), limit(5), cbr(64_000_000), cbr(8_000_000)},
	} {
		r := streamconfig.Compose("standard", 800, 600, false)
		r.Source.FPS, r.Source.Rate = test.fps, test.rate
		old := r
		applyUnwatchedLimit(&old, &streamconfig.Capabilities{})
		if old.Source.FPS != test.fps || old.Source.Rate != test.rate {
			t.Errorf("%s：不支援立即恢復的舊版被控端也被調整", name)
		}
		applyUnwatchedLimit(&r, streamconfig.Advertise("s"))
		if r.Source.FPS != test.wantFPS || r.Source.Rate != test.wantRate || r.Validate() != nil {
			t.Errorf("%s：%+v %+v %v", name, r.Source.FPS, r.Source.Rate, r.Validate())
		}
	}
}
