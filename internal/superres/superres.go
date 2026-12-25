// Package superres 管理 遠端顯示 超解析度後端；載入與推論都在背景執行。
package superres

import (
	"fmt"
	"image"
	"log/slog"
	"runtime"
	"sync"
	"sync/atomic"
)

type Capability struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
}

var inferenceMu sync.Mutex
var models = []Capability{
	{ID: "quicksrnet-small", Name: "QuickSRNet Small 2×"},
	{ID: "sesr-m5", Name: "SESR M5 2×"},
}
var loads = make([]struct {
	once  sync.Once
	ready atomic.Bool
}, len(models))

// Prepare 在背景載入模型。只在使用者選用後呼叫；載入須占用記憶體與處理器，未選用者不必付出。
func Prepare(id int) {
	if id < 0 || id >= len(models) {
		return
	}
	loads[id].once.Do(func() {
		go func() {
			if err := loadModel(id); err != nil {
				slog.Warn("Core ML 模型無法載入，使用 FSR 1", "model", models[id].ID, "error", err)
				return
			}
			loads[id].ready.Store(true)
		}()
	})
}

// Models 只依平台判斷能否使用，不載入模型；模型內嵌在程式中，所有支援的 macOS 都能執行。
func Models() []Capability {
	entries := append([]Capability(nil), models...)
	for i := range entries {
		entries[i].Available = runtime.GOOS == "darwin" && runtime.GOARCH == "arm64"
		if !entries[i].Available {
			entries[i].Reason = "僅支援 Apple Silicon Mac"
		}
	}
	return entries
}
func Capabilities() []Capability {
	model := Models()[0]
	return []Capability{{ID: "fsr1", Name: "FSR 1 · EASU + RCAS", Available: true}, {ID: "coreml", Name: "Core ML", Available: model.Available, Reason: model.Reason}}
}
func ModelName(id int) string {
	if id < 0 || id >= len(models) {
		return "Core ML"
	}
	return models[id].Name
}
func Ready(id int) bool { return id >= 0 && id < len(loads) && loads[id].ready.Load() }

// Enhance 將影像放大兩倍。reuse 尺寸相符時直接寫入並返回，否則另外配置；呼叫端須確定它已沒有讀取者。
func Enhance(id int, src, reuse *image.RGBA) (*image.RGBA, error) {
	if !Ready(id) {
		return nil, fmt.Errorf("Core ML 模型尚未就緒")
	}
	inferenceMu.Lock()
	defer inferenceMu.Unlock()
	return predict(id, src, reuse)
}
