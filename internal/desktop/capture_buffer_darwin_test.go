//go:build darwin && cgo

package desktop

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestNativeCaptureBufferOwnership(t *testing.T) {
	runNativeTest(t, "capture_buffer_darwin.m")
}

// 備用截圖須保留螢幕的數值、輸出不透明，並且不遺留任何繪圖資源。
func TestScreenshotDrawsWithoutLeaving(t *testing.T) {
	runNativeTest(t, "capture_display_darwin.m")
}

func runNativeTest(t *testing.T, source string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute) // 包含編譯；電腦忙碌時可能超過 30 秒。
	defer cancel()
	binary := filepath.Join(t.TempDir(), "capture-buffer-test")
	cmd := exec.CommandContext(ctx, "xcrun", "clang", filepath.Join("testdata", source), "-o", binary,
		"-framework", "Foundation", "-framework", "ScreenCaptureKit", "-framework", "CoreMedia",
		"-framework", "CoreVideo", "-framework", "CoreGraphics")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("編譯原生測試：%v\n%s", err, output)
	}
	if output, err := exec.CommandContext(ctx, binary).CombinedOutput(); err != nil {
		t.Fatalf("原生測試：%v\n%s", err, output)
	}
}
