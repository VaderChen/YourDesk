//go:build darwin && cgo

package superres

/*
#cgo LDFLAGS: -framework Foundation -framework CoreML -framework CoreVideo
#include <stdlib.h>
int yd_sr_load(int modelID, const char *path, char *error, int capacity);
int yd_sr_predict(int modelID, const unsigned char *src,int width,int height,int stride,unsigned char *dst,char *error,int capacity);
*/
import "C"
import (
	"embed"
	"fmt"
	"image"
	"unsafe"
	"yourdesk/internal/modelcache"
)

// QuickSRNet Small 與 SESR M5 2×（BSD-3-Clause），FP16 Core ML 部署模型。
//
//go:embed QuickSRNetSmall_2x.mlpackage SESR_M5_2x.mlpackage
var modelFiles embed.FS

func loadModel(id int) error {
	name := []string{"QuickSRNetSmall_2x.mlpackage", "SESR_M5_2x.mlpackage"}[id]
	return modelcache.Load(modelFiles, name, func(compiled string) error {
		path := C.CString(compiled)
		defer C.free(unsafe.Pointer(path))
		var message [1024]C.char
		if C.yd_sr_load(C.int(id), path, &message[0], 1024) == 0 {
			return fmt.Errorf("%s", C.GoString(&message[0]))
		}
		return nil
	})
}
func predict(id int, src, out *image.RGBA) (*image.RGBA, error) {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if w < 1 || h < 1 || w > 4096 || h > 4096 {
		return nil, fmt.Errorf("Core ML 輸入尺寸超出限制")
	}
	if bounds := image.Rect(0, 0, w*2, h*2); out == nil || out.Rect != bounds || out.Stride != w*8 || len(out.Pix) != w*h*16 {
		out = image.NewRGBA(bounds)
	}
	var message [1024]C.char
	if C.yd_sr_predict(C.int(id), (*C.uchar)(unsafe.Pointer(&src.Pix[0])), C.int(w), C.int(h), C.int(src.Stride), (*C.uchar)(unsafe.Pointer(&out.Pix[0])), &message[0], 1024) == 0 {
		return nil, fmt.Errorf("%s", C.GoString(&message[0]))
	}
	return out, nil
}
