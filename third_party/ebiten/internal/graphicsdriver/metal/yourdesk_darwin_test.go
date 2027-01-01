package metal

import (
	"bytes"
	"image"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/hajimehoshi/ebiten/v2/internal/cocoa"
	_ "github.com/hajimehoshi/ebiten/v2/internal/glfw" // 帶入 Cocoa 與 CoreVideo 的連結設定。
	"github.com/hajimehoshi/ebiten/v2/internal/graphics"
	"github.com/hajimehoshi/ebiten/v2/internal/graphicsdriver"
	"github.com/hajimehoshi/ebiten/v2/internal/graphicsdriver/metal/ca"
)

// 一個程序只能建立一次。
var sharedGraphics = sync.OnceValues(func() (graphicsdriver.Graphics, error) {
	g, err := NewGraphics(graphicsdriver.ColorSpaceDefault)
	if err == nil {
		err = g.Initialize()
	}
	return g, err
})

func newTestGraphics(t *testing.T) *Graphics {
	t.Helper()
	if systemDefaultDeviceErr != nil {
		t.Skip("這台電腦沒有可用的 Metal 裝置：", systemDefaultDeviceErr)
	}
	runtime.LockOSThread() // 自動釋放池須由同一條執行緒建立與釋放，引擎也固定在一條執行緒上繪製。
	t.Cleanup(runtime.UnlockOSThread)
	g, err := sharedGraphics()
	if err != nil {
		t.Fatal(err)
	}
	return g.(*Graphics)
}

func newTestImage(t *testing.T, g *Graphics, width, height int) *Image {
	t.Helper()
	i, err := g.NewImage(width, height)
	if err != nil {
		t.Fatal(err)
	}
	return i.(*Image)
}

// 在一張畫面內執行 f。
func inFrame(t *testing.T, g *Graphics, f func() error) {
	t.Helper()
	if err := g.Begin(); err != nil {
		t.Fatal(err)
	}
	if err := f(); err != nil {
		t.Fatal(err)
	}
	if err := g.End(true); err != nil {
		t.Fatal(err)
	}
}

func readImage(t *testing.T, g *Graphics, i *Image) *image.RGBA {
	t.Helper()
	got := image.NewRGBA(image.Rect(0, 0, i.width, i.height))
	inFrame(t, g, func() error {
		return i.ReadPixels([]graphicsdriver.PixelsArgs{{Pixels: got.Pix, Region: got.Rect}})
	})
	return got
}

// 影像只配置實際需要的大小；放大到 2 的次方時，5K 的影像會占用 134 MB 而不是 59 MB。
func TestImageUsesOnlyNeededMemory(t *testing.T) {
	g := newTestGraphics(t)
	for _, size := range []image.Point{{1920, 1080}, {2560, 1440}, {4935, 2776}, {5120, 2880}} {
		i := newTestImage(t, g, size.X, size.Y)
		w, h := i.texture.Width(), i.texture.Height()
		if w < size.X || h < size.Y {
			t.Errorf("%v 的貼圖太小：%d×%d", size, w, h)
		}
		if used, needed := w*h, size.X*size.Y; used*100 > needed*102 {
			t.Errorf("%v 的貼圖是 %d×%d，為所需的 %d%%", size, w, h, used*100/needed)
		}
		i.Dispose()
	}
}

// 每次上傳任意多塊、任意位置的範圍後，貼圖都必須逐位元組相同，未涵蓋的部分維持不變。
func TestUploadMatchesPixels(t *testing.T) {
	g := newTestGraphics(t)
	random := rand.New(rand.NewPCG(1, 2))
	lent := 0
	for _, size := range []image.Point{{1, 1}, {16, 16}, {300, 7}, {1921, 1081}} {
		i := newTestImage(t, g, size.X, size.Y)
		want := image.NewRGBA(image.Rectangle{Max: size})
		for v := range want.Pix { // 涵蓋每個數值，確認換算沒有誤差。
			want.Pix[v] = byte(v*7 + v/1024)
		}
		inFrame(t, g, func() error {
			return i.WritePixels([]graphicsdriver.PixelsArgs{{Pixels: want.Pix, Region: want.Rect}})
		})
		for range 30 {
			var release []func() // 引擎在畫面結束時歸還。
			inFrame(t, g, func() error {
				for range 1 + random.IntN(3) { // 同一張畫面可能上傳多次。
					var args []graphicsdriver.PixelsArgs
					for range 1 + random.IntN(4) {
						x, y := random.IntN(size.X), random.IntN(size.Y)
						r := image.Rect(x, y, x+1+random.IntN(size.X-x), y+1+random.IntN(size.Y-y))
						pixels := make([]byte, 4*r.Dx()*r.Dy())
						for v := 0; v < len(pixels); v += 4 {
							c := random.Uint32()
							pixels[v], pixels[v+1], pixels[v+2], pixels[v+3] = byte(c), byte(c>>8), byte(c>>16), byte(c>>24)
						}
						for row := range r.Dy() {
							copy(want.Pix[want.PixOffset(r.Min.X, r.Min.Y+row):], pixels[4*r.Dx()*row:][:4*r.Dx()])
						}
						if random.IntN(2) == 0 {
							var f func()
							pixels, f = managedBytes(pixels)
							release = append(release, f)
							if isLent(g, pixels) {
								lent++
							}
						}
						args = append(args, graphicsdriver.PixelsArgs{Pixels: pixels, Region: r})
					}
					if err := i.WritePixels(args); err != nil {
						return err
					}
				}
				return nil
			})
			for _, f := range release {
				f()
			}
			if random.IntN(4) == 0 && !bytes.Equal(readImage(t, g, i).Pix, want.Pix) {
				t.Fatalf("%v：貼圖與上傳的像素不同", size)
			}
		}
		if !bytes.Equal(readImage(t, g, i).Pix, want.Pix) {
			t.Fatalf("%v：貼圖與上傳的像素不同", size)
		}
		i.Dispose()
	}
	if lent < 20 {
		t.Fatalf("只有 %d 塊經由借出的緩衝，沒有測到", lent)
	}
}

// managedBytes 以引擎的方式複製像素，傳回送往繪圖後端的內容與畫面結束時的歸還函式。
func managedBytes(pixels []byte) ([]byte, func()) {
	return graphics.NewManagedBytes(len(pixels), func(b []byte) { copy(b, pixels) }).GetAndRelease()
}

func isLent(g *Graphics, pixels []byte) bool {
	g.uploader.m.Lock()
	defer g.uploader.m.Unlock()
	return g.uploader.lentBuffer(pixels) != nil
}

// 引擎在另一條執行緒準備下一張影格時，GPU 可能還在讀取上一張；內容不可互相覆蓋。
func TestLentBuffersAreNotOverwritten(t *testing.T) {
	g := newTestGraphics(t)
	const width, rows, bands, frames = 1920, 96, 12, 120
	i := newTestImage(t, g, width, rows*bands)
	defer i.Dispose()
	upload := func(args []graphicsdriver.PixelsArgs) {
		inFrame(t, g, func() error { return i.WritePixels(args) })
	}
	upload([]graphicsdriver.PixelsArgs{{Pixels: make([]byte, 4), Region: image.Rect(0, 0, 1, 1)}}) // 第一次上傳後才會借出。

	type picture struct {
		value   byte
		args    []graphicsdriver.PixelsArgs
		release []func()
	}
	next := make(chan picture, 1)
	go func() {
		defer close(next)
		for f := range frames {
			p := picture{value: byte(f + 1)}
			for b := range bands {
				pixels, release := graphics.NewManagedBytes(4*width*rows, func(bs []byte) {
					for v := range bs {
						bs[v] = p.value
					}
				}).GetAndRelease()
				p.args = append(p.args, graphicsdriver.PixelsArgs{Pixels: pixels, Region: image.Rect(0, rows*b, width, rows*(b+1))})
				p.release = append(p.release, release)
			}
			next <- p
		}
	}()
	for p := range next {
		if !isLent(g, p.args[0].Pixels) {
			t.Fatal("大塊像素沒有直接寫入 GPU 讀取的緩衝")
		}
		upload(p.args)
		for _, f := range p.release { // 與引擎相同：指令已送出，但 GPU 不一定執行完。
			f()
		}
		if p.value%7 != 0 {
			continue
		}
		for n, v := range readImage(t, g, i).Pix {
			if v != p.value {
				t.Fatalf("第 %d 張第 %d 個位元組是 %d", p.value, n, v)
			}
		}
	}
	g.uploader.m.Lock()
	defer g.uploader.m.Unlock()
	// 每 7 張等 GPU 完成一次，另有 2 張正在準備或等待上傳；GPU 較慢時最多 10 張同時使用緩衝。
	if n := len(g.uploader.buffers); n > 10*bands+1 {
		t.Errorf("每張 %d 塊，卻累積了 %d 塊緩衝", bands, n)
	}
}

// 著色器的參數結構含矩陣，長度必為 16 位元組的倍數；補上的內容為零，原有內容不變。
func TestUniformsFillWholeStructure(t *testing.T) {
	for n := range 60 {
		values := make([]uint32, n)
		for i := range values {
			values[i] = uint32(i + 1)
		}
		got := padUniforms(slices.Clone(values))
		if len(got)%4 != 0 || len(got)-n > 3 || !slices.Equal(got[:n], values) || slices.ContainsFunc(got[n:], func(v uint32) bool { return v != 0 }) {
			t.Errorf("%d 個參數補成 %v", n, got)
		}
	}
}

// 重複上傳時沿用緩衝，範圍逐漸變大時不累積，改成較小的範圍或閒置後釋放。
func TestUploadBuffersAreReusedAndReleased(t *testing.T) {
	g := newTestGraphics(t)
	i := newTestImage(t, g, 2560, 1440)
	defer i.Dispose()
	pixels := make([]byte, 4*2560*1440)
	u := &g.uploader
	buffers := func() []uploadBuffer { // 計時器會在其他執行緒釋放。
		u.m.Lock()
		defer u.m.Unlock()
		var all []uploadBuffer
		for _, b := range u.buffers {
			all = append(all, *b)
		}
		return all
	}
	upload := func(rows int, lend bool) {
		t.Helper()
		content, release := pixels[:4*2560*rows], func() {}
		if lend {
			content, release = managedBytes(content)
		}
		inFrame(t, g, func() error {
			return i.WritePixels([]graphicsdriver.PixelsArgs{{Pixels: content, Region: image.Rect(0, 0, 2560, rows)}})
		})
		release()
		readImage(t, g, i) // 等 GPU 用完，結果才固定。
	}
	held := func() (total int) {
		for _, b := range buffers() {
			total += len(b.contents)
		}
		return total
	}
	released := func(what string) {
		t.Helper()
		for deadline := time.Now().Add(4 * uploadIdle); held() != 0; time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s：仍保留 %d KB", what, held()>>10)
			}
		}
	}
	released("先前的測試結束後")

	for rows := 96; rows <= 1440; rows += 96 {
		upload(rows, false)
	}
	if got, limit := held(), 3*len(pixels); got > limit { // 1、2、4、8、16 MB 各一塊。
		t.Errorf("範圍逐漸變大後保留 %d KB，最多應為 %d KB", got>>10, limit>>10)
	}
	released("閒置後")
	for range 5 {
		upload(1440, true)
		upload(1440, false)
	}
	if b := buffers(); len(b) != 1 && len(b) != 2 {
		t.Errorf("沒有沿用緩衝，目前有 %d 塊", len(b))
	}

	// 改成較小的範圍後，用不到的大緩衝要釋放，不可一直沿用。
	for start := time.Now(); time.Since(start) < 3*uploadIdle; time.Sleep(20 * time.Millisecond) {
		upload(96, true)
	}
	if got, limit := held(), 2*4*2560*96; got > limit {
		t.Errorf("改成較小的範圍後仍保留 %d KB，最多應為 %d KB", got>>10, limit>>10)
	}

	// 借出中或 GPU 還沒用完的緩衝不可沿用或釋放。
	const length = 1 << 20
	first, giveBack := u.lend(length)
	busy := func(when string) {
		t.Helper()
		u.m.Lock()
		u.drop(0)
		u.m.Unlock()
		second, f := u.lend(length)
		defer f(second)
		if &second[0] == &first[0] {
			t.Errorf("%s就沿用了緩衝", when)
		}
	}
	busy("還沒歸還")
	if err := g.Begin(); err != nil {
		t.Fatal(err)
	}
	if err := i.WritePixels([]graphicsdriver.PixelsArgs{{Pixels: first, Region: image.Rect(0, 0, 512, 512)}}); err != nil {
		t.Fatal(err)
	}
	giveBack(first)
	busy("GPU 還沒用完")
	if err := g.End(true); err != nil {
		t.Fatal(err)
	}
	readImage(t, g, i)
	// 之後不再繪製（視窗縮到 Dock）也要釋放。
	graphics.NewManagedBytes(1<<10, func([]byte) {}).Release()
	released("閒置後")
	for deadline := time.Now().Add(4 * uploadIdle); graphics.DropIdleBytes(time.Hour); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("閒置後仍保留像素緩衝池")
		}
	}
	upload(96, true) // 釋放後可以再次使用，並再次釋放。
	if held() == 0 {
		t.Error("沒有配置緩衝")
	}
	released("第二次閒置後")
}

// testSurface 是測試用的 IOSurface；內容為 BGRA，透明度刻意不是 255。
type testSurface struct {
	id     objc.ID
	pixels []byte
	stride int
}

func newTestSurface(t *testing.T, img *image.RGBA) testSurface {
	t.Helper()
	if _, err := purego.Dlopen("/System/Library/Frameworks/IOSurface.framework/IOSurface", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
		t.Fatal(err)
	}
	properties := objc.ID(objc.GetClass("NSMutableDictionary")).Send(objc.RegisterName("new"))
	defer properties.Send(objc.RegisterName("release"))
	for key, value := range map[string]int{"IOSurfaceWidth": img.Rect.Dx(), "IOSurfaceHeight": img.Rect.Dy(), "IOSurfaceBytesPerElement": 4, "IOSurfacePixelFormat": 'B'<<24 | 'G'<<16 | 'R'<<8 | 'A'} {
		number := objc.ID(objc.GetClass("NSNumber")).Send(objc.RegisterName("numberWithInt:"), value)
		properties.Send(objc.RegisterName("setObject:forKey:"), number, cocoa.NSString_alloc().InitWithUTF8String(key).ID)
	}
	id := objc.ID(objc.GetClass("IOSurface")).Send(objc.RegisterName("alloc")).Send(objc.RegisterName("initWithProperties:"), properties)
	if id == 0 {
		t.Fatal("無法建立 IOSurface")
	}
	stride := int(id.Send(objc.RegisterName("bytesPerRow")))
	base := objc.Send[unsafe.Pointer](id, objc.RegisterName("baseAddress"))
	s := testSurface{id: id, pixels: unsafe.Slice((*byte)(base), stride*img.Rect.Dy()), stride: stride}
	for y := range img.Rect.Dy() {
		for x := range img.Rect.Dx() {
			from, to := img.Pix[y*img.Stride+4*x:], s.pixels[y*stride+4*x:]
			to[0], to[1], to[2], to[3] = from[2], from[1], from[0], byte(x*y)
		}
	}
	return s
}

// 直接採用系統影像緩衝後，無論接著讀回、部分寫入、再次採用或釋放，內容都必須正確，且每塊緩衝都會歸還一次。
func TestImagesAdoptSurfaces(t *testing.T) {
	if runtime.GOARCH != "arm64" {
		t.Skip("Intel 的 Mac 仍由 CPU 複製")
	}
	g := newTestGraphics(t)
	random := rand.New(rand.NewPCG(6, 7))
	var opened, returned atomic.Int32
	adopted := 0
	for _, size := range []image.Point{{16, 16}, {17, 33}, {801, 603}, {1920, 1080}} {
		i := newTestImage(t, g, size.X, size.Y)
		want := image.NewRGBA(image.Rectangle{Max: size})
		inFrame(t, g, func() error {
			return i.WritePixels([]graphicsdriver.PixelsArgs{{Pixels: want.Pix, Region: want.Rect}})
		})
		for step := range 40 {
			var args []graphicsdriver.PixelsArgs
			var surfaces []*graphics.Surface
			for range 1 + random.IntN(3) { // 同一次寫入可能混合兩種來源。
				if random.IntN(2) == 0 {
					for v := range want.Pix {
						if want.Pix[v] = byte(v*step + v>>9); v%4 == 3 {
							want.Pix[v] = 255
						}
					}
					source := newTestSurface(t, want)
					opened.Add(1)
					s := graphics.OpenSurface(uintptr(source.id), size.X, size.Y, func() {
						returned.Add(1)
						source.id.Send(objc.RegisterName("release"))
					})
					if s == nil {
						t.Fatal("無法由 IOSurface 建立貼圖")
					}
					surfaces = append(surfaces, s)
					args = append(args, graphicsdriver.PixelsArgs{Region: want.Rect, Surface: s})
					continue
				}
				x, y := random.IntN(size.X), random.IntN(size.Y)
				r := image.Rect(x, y, x+1+random.IntN(size.X-x), y+1+random.IntN(size.Y-y))
				pixels := make([]byte, 4*r.Dx()*r.Dy())
				for v := range pixels {
					pixels[v] = byte(random.Uint32())
				}
				for row := range r.Dy() {
					copy(want.Pix[want.PixOffset(r.Min.X, r.Min.Y+row):], pixels[4*row*r.Dx():4*(row+1)*r.Dx()])
				}
				args = append(args, graphicsdriver.PixelsArgs{Pixels: pixels, Region: r})
			}
			inFrame(t, g, func() error { return i.WritePixels(args) })
			for _, s := range surfaces { // 與引擎相同：指令送出後就歸還自己的參考。
				s.Release()
			}
			if i.surface != nil {
				adopted++
			}
			if random.IntN(2) == 0 {
				continue
			}
			if got := readImage(t, g, i); !bytes.Equal(got.Pix, want.Pix) {
				t.Fatalf("%v 第 %d 步：內容不同", size, step)
			}
			if i.surface != nil {
				t.Fatal("讀回後仍使用系統影像緩衝；格式不同，不可作為繪製的目的地")
			}
		}
		inFrame(t, g, func() error { i.Dispose(); return nil })
	}
	if adopted < 20 {
		t.Errorf("只有 %d 次直接採用", adopted)
	}
	for deadline := time.Now().Add(5 * uploadIdle); returned.Load() != opened.Load() && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
	if returned.Load() != opened.Load() {
		t.Errorf("使用 %d 塊，只歸還 %d 塊", opened.Load(), returned.Load())
	}
	if graphics.OpenSurface(1, 8, 40, nil) != nil {
		t.Error("貼圖尺寸與影像不同時仍直接採用")
	}
}

// fakeDisplayLinkUpdate 是只有 drawable 的假更新；內容由 drawable 決定，可為 0。
var fakeDisplayLinkUpdate = sync.OnceValues(func() (objc.ID, error) {
	class, err := objc.RegisterClass("YourDeskFakeDisplayLinkUpdate", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{{
		Cmd: objc.RegisterName("drawable"),
		Fn:  func(objc.ID, objc.SEL) objc.ID { return objc.ID(fakeDrawable.Load()) },
	}})
	return objc.ID(class).Send(objc.RegisterName("new")), err
})

var fakeDrawable atomic.Uintptr

// offMainThread 在主執行緒以外執行 f：goroutine 也可能排到主執行緒，而主執行緒收到的更新會直接略過。
func offMainThread(f func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !objc.Send[bool](objc.ID(objc.GetClass("NSThread")), objc.RegisterName("isMainThread")) {
		f()
		return
	}
	finished := make(chan struct{})
	go func() { // 這裡占住主執行緒，新的 goroutine 必定在其他執行緒。
		defer close(finished)
		offMainThread(f)
	}()
	<-finished
}

func newTestDrawables(t *testing.T) (d *displayLinkDrawables, update func(drawable objc.ID) <-chan struct{}) {
	t.Helper()
	d, err := newDisplayLinkDrawables()
	if err != nil {
		t.Skip("這個系統沒有 CAMetalDisplayLink：", err)
	}
	fake, err := fakeDisplayLinkUpdate()
	if err != nil {
		t.Fatal(err)
	}
	return d, func(drawable objc.ID) <-chan struct{} {
		returned := make(chan struct{})
		fakeDrawable.Store(uintptr(drawable))
		go offMainThread(func() {
			objc.ID(uintptr(d.delegate)).Send(objc.RegisterName("metalDisplayLink:needsUpdate:"), objc.ID(0), fake)
			close(returned)
		})
		return returned
	}
}

func TestDisplayLinkWaitsUntilDrawableIsDone(t *testing.T) {
	d, update := newTestDrawables(t)
	object := objc.ID(objc.GetClass("NSObject")).Send(objc.RegisterName("new"))
	for range 200 {
		returned := update(object)
		if got := d.next(10 * time.Second); got != ca.MetalDisplayLinkDrawable(object) {
			t.Fatalf("取得 %v，應為 %v", got, object)
		}
		select {
		case <-returned:
			t.Fatal("還在使用 drawable，回呼就先結束")
		default:
		}
		d.done()
		select {
		case <-returned:
		case <-time.After(10 * time.Second):
			t.Fatal("歸還之後回呼沒有結束")
		}
	}
}

func TestDisplayLinkKeepsDrawableAfterTimeout(t *testing.T) {
	d, update := newTestDrawables(t)
	if got := d.next(20 * time.Millisecond); got != (ca.MetalDrawable{}) {
		t.Fatal("沒有更新時不應取得 drawable")
	}
	object := objc.ID(objc.GetClass("NSObject")).Send(objc.RegisterName("new"))
	returned := update(object)
	time.Sleep(50 * time.Millisecond) // 逾時之後才到達，此時沒有人在等。
	if got := d.next(10 * time.Second); got != ca.MetalDisplayLinkDrawable(object) {
		t.Fatal("逾時後到達的 drawable 應留給下一次")
	}
	d.done()
	<-returned
	if got := d.next(20 * time.Millisecond); got != (ca.MetalDrawable{}) {
		t.Fatal("同一張 drawable 不應取得兩次")
	}
}

func TestDisplayLinkSkipsMissingDrawable(t *testing.T) {
	d, update := newTestDrawables(t)
	select {
	case <-update(0):
	case <-time.After(10 * time.Second):
		t.Fatal("系統沒有提供 drawable 時，回呼應直接結束")
	}
	if got := d.next(20 * time.Millisecond); got != (ca.MetalDrawable{}) {
		t.Fatal("沒有 drawable 時不應通知")
	}
}
