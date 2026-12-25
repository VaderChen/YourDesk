//go:build darwin && cgo && arm64

package superres

import (
	"image"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestModelsLoadOnlyWhenPrepared(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	loads[0].once, loads[0].ready = sync.Once{}, atomic.Bool{} // 同一程序重複執行測試時重新載入。
	for _, model := range Models() {
		if !model.Available || model.Reason != "" {
			t.Fatalf("%+v", model)
		}
	}
	if !Capabilities()[1].Available {
		t.Fatal("Core ML 應列為可使用")
	}
	time.Sleep(50 * time.Millisecond)
	src := image.NewRGBA(image.Rect(0, 0, 300, 200))
	for i := range src.Pix {
		src.Pix[i] = 120
		if i%4 == 3 {
			src.Pix[i] = 255
		}
	}
	if _, err := Enhance(0, src, nil); Ready(0) || err == nil {
		t.Fatal("尚未選用就載入了模型")
	}
	Prepare(-1)
	Prepare(len(models))
	Prepare(0)
	for deadline := time.Now().Add(30 * time.Second); !Ready(0); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("模型沒有載入")
		}
	}
	if Ready(1) {
		t.Fatal("載入了未選用的模型")
	}
	out, err := Enhance(0, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := Enhance(0, src, out); err != nil || again != out {
		t.Fatal("尺寸相符時沒有重用影格", err)
	}
	if out.Bounds() != image.Rect(0, 0, 600, 400) {
		t.Fatal(out.Bounds())
	}
	if c := out.RGBAAt(300, 200); c.A != 255 || c.R < 110 || c.R > 130 || c.G < 110 || c.G > 130 || c.B < 110 || c.B > 130 {
		t.Fatal(c)
	}
}
