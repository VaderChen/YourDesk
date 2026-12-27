package streamconfig

import "testing"

func TestTransmitLimit(t *testing.T) {
	r := Compose("standard", 800, 600, false)
	if r.TransmitLimit() != DefaultTransmitLimit {
		t.Fatal("沒有指定目標時應使用預設上限")
	}
	r.Source.Rate = Rate{Mode: "cbr", TargetBps: 3_000_000}
	if r.TransmitLimit() != 3_000_000 {
		t.Fatal("沒有採用指定的目標碼率")
	}
}

func TestKeepsEncoder(t *testing.T) {
	base := Compose("standard", 800, 600, false)
	base.Source.FPS = FPS{Mode: "limit", Limit: 20}
	base.Source.Rate = Rate{Mode: "cbr", TargetBps: 12_000_000}
	for name, test := range map[string]struct {
		change func(*Request)
		want   bool
	}{
		"相同":        {func(*Request) {}, true},
		"FPS 與碼率":   {func(r *Request) { r.Source.FPS.Limit, r.Source.Rate.TargetBps = 5, 3_000_000 }, true},
		"取消 FPS 上限": {func(r *Request) { r.Source.FPS = FPS{Mode: "inherit"} }, true},
		"視窗大小":      {func(r *Request) { r.ViewWidth = 400 }, true}, // 影像尺寸改變時另行處理。
		"取消目標碼率":    {func(r *Request) { r.Source.Rate = Rate{Mode: "quality"} }, false},
		"解析度":       {func(r *Request) { r.Source.Resolution = Resolution{Mode: "scale", ScalePercent: 50} }, false},
		"完整影格間隔":    {func(r *Request) { r.Source.KeyframeInterval = 30 }, true},
		"畫質":        {func(r *Request) { r.Source.Quality = 60 }, false},
		"畫質模式":      {func(r *Request) { r.Profile = "high" }, false},
	} {
		r := base
		test.change(&r)
		if r.KeepsEncoder(base) != test.want {
			t.Errorf("%s：應為 %t", name, test.want)
		}
	}
	// 連線端的第一份設定會指定流量上限，不應因此重送整張畫面。
	if initial := Compose("standard", 8192, 8192, false); !base.KeepsEncoder(initial) || initial.KeepsEncoder(base) {
		t.Error("只有取消目標碼率時才需要重建")
	}
}
