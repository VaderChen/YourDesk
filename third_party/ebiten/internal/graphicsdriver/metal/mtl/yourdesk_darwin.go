package mtl

import "github.com/ebitengine/purego/objc"

var (
	sel_newTextureWithDescriptor_iosurface_plane = objc.RegisterName("newTextureWithDescriptor:iosurface:plane:")
	sel_setSwizzle                               = objc.RegisterName("setSwizzle:")
)

// opaqueSwizzle 是 MTLTextureSwizzleChannels{Red, Green, Blue, One}；四個位元組的結構以一個暫存器傳遞。
const opaqueSwizzle = 2 | 3<<8 | 4<<16 | 1<<24

// NewTextureWithSurface 建立直接讀取 IOSurface 第一個平面的貼圖，不複製內容，並視為不透明（YourDesk）。失敗時傳回零值。
func (d Device) NewTextureWithSurface(td TextureDescriptor, surface uintptr) Texture {
	descriptor := objc.ID(class_MTLTextureDescriptor).Send(sel_new)
	defer descriptor.Send(sel_release)
	descriptor.Send(sel_setTextureType, uintptr(td.TextureType))
	descriptor.Send(sel_setPixelFormat, uintptr(td.PixelFormat))
	descriptor.Send(sel_setWidth, uintptr(td.Width))
	descriptor.Send(sel_setHeight, uintptr(td.Height))
	descriptor.Send(sel_setStorageMode, uintptr(td.StorageMode))
	descriptor.Send(sel_setUsage, uintptr(td.Usage))
	descriptor.Send(sel_setSwizzle, uintptr(opaqueSwizzle))
	return Texture{texture: d.device.Send(sel_newTextureWithDescriptor_iosurface_plane, descriptor, surface, 0)}
}

// Handle 傳回貼圖物件，TextureFromHandle 可還原；參考計數不變。
func (t Texture) Handle() uintptr { return uintptr(t.texture) }

func TextureFromHandle(h uintptr) Texture { return Texture{texture: objc.ID(h)} }
