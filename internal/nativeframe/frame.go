// Package nativeframe 讓擷取端把系統影像緩衝區直接交給硬體編碼器。
//
// 桌面影像在 macOS 本來就是編碼器可直接讀取的 BGRA IOSurface；先轉成 Go 的 RGBA
// 再轉回去，每張畫面要整張讀寫數次。Frame 只在確實需要 CPU 像素時才轉換一次。
package nativeframe

import "image"

// cpuImage 由各平台的原生影格實作。
type cpuImage interface {
	image.Image
	// RGBA 回傳的像素只在影格釋放前有效。
	RGBA() *image.RGBA
}

// Share 讓背景工作者持有自己的緩衝區參考，逾時後仍可安全讀取而不必複製像素。
// 非原生影格返回 nil，呼叫端須自行複製；release 必須在工作者用完後呼叫。
func Share(img image.Image) (shared image.Image, release func()) {
	if native, ok := img.(interface {
		share() (image.Image, func())
	}); ok {
		return native.share()
	}
	return nil, nil
}

// Pixels 供必須以 CPU 讀取像素的使用者（JPEG、軟體編碼、裁切）在入口呼叫；
// 非原生影格原樣返回。逐像素走 image.Image 介面也正確，但會慢上百倍。
func Pixels(img image.Image) image.Image {
	if native, ok := img.(cpuImage); ok {
		if rgba := native.RGBA(); rgba != nil {
			return rgba
		}
	}
	return img
}
