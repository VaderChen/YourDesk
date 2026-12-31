package ebiten

// 本目錄是 Ebitengine v2.9.11，只保留檢視端用到的套件，不含測試與範例。YourDesk 的修改只影響 macOS：
// 檔名以 yourdesk 開頭的檔案，以及 internal/graphics/{bytes,math}.go、
// internal/graphicscommand/command.go、internal/graphicsdriver/graphics.go、
// internal/graphicsdriver/metal/graphics_darwin.go、internal/graphicsdriver/metal/mtl/mtl_darwin.go、
// internal/ui/{context,input_glfw,ui_glfw,window_glfw}.go 中標示 YourDesk 的部分。原因與量測見
// docs/VIEWER-REDRAW-2026-12-25.md（引擎的貼圖與上傳、靜止時等待系統事件、播放時的 CPU、直接顯示解碼結果）。
