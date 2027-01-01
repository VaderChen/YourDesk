package main

import (
	"context"
	"flag"
	"fmt"
	"image"
	"image/color"
	"log/slog"
	"math"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"yourdesk/internal/agentremote"
	"yourdesk/internal/agentvideo"
	"yourdesk/internal/appwindow"
	"yourdesk/internal/authlog"
	"yourdesk/internal/branding"
	"yourdesk/internal/buildinfo"
	"yourdesk/internal/clipboard"
	"yourdesk/internal/commandsession"
	"yourdesk/internal/framepool"
	"yourdesk/internal/idleclose"
	"yourdesk/internal/p2p"
	"yourdesk/internal/parentlink"
	"yourdesk/internal/peertransport"
	"yourdesk/internal/rawkey"
	"yourdesk/internal/signaling"
	"yourdesk/internal/streamconfig"
	"yourdesk/internal/video"
)

type game struct {
	connection                                *viewerConnection
	reconnect                                 *viewerReconnect
	idleClose                                 idleclose.Monitor
	crop                                      cropEditor
	agentRegion                               agentvideo.Region // mu 保護
	agentViewID, frameViewID, displayedViewID uint64            // mu 保護
	agentPaused, agentViewChanging            bool              // mu 保護
	agentVideoBusy                            bool
	agentVideoResults                         chan agentVideoResult
	disconnected                              bool
	disconnectedChecked                       time.Time
	windowTitle                               string
	agentHeadless                             bool
	agentShow                                 bool
	agentDeadline                             time.Time
	agentButtons                              map[int]p2p.Control
	agentRequests                             <-chan agentremote.Request
	agentCommands                             chan struct{}
	remoteVersion                             atomic.Value
	windowFit                                 windowFitState
	localShortcut                             int
	systemShortcut                            *systemShortcutDialog
	enhancementIndicatorUntil                 time.Time
	renderedFrames                            atomic.Uint64
	lastRenderFrame                           *image.RGBA
	interpolationUsesML                       bool
	lastInputMLRevision                       uint64
	interpolation                             frameInterpolator
	streamCapabilities                        atomic.Pointer[streamconfig.Capabilities]
	streamResult                              atomic.Pointer[streamconfig.Result]
	streamRequest                             streamconfig.Request
	streamRevision                            uint64
	ml                                        *mlWorker
	superResolution                           int32
	mlApplied, mlNeeded                       bool
	// 每次詢問引擎都要往返主執行緒。系統事件只在每一輪開頭處理，同一輪共用一次結果。
	focused               bool
	deviceScale           float64
	pointer               pointerReport
	scroll                scrollReport
	remoteEnhancement     atomic.Pointer[p2p.EnhancementReport]
	lastEnhancementStatus enhancementDisplayStatus

	disableKeyMapping               bool
	preferences                     *viewerPreferenceStore
	restorePreferences              bool
	restoreDisplay                  bool
	preferenceSample                time.Time
	presentedFrames                 atomic.Uint64 // 有新遠端影像的繪製次數，不計算重畫同一影格。
	remoteKeyboardPlatform          atomic.Value
	rawSupported                    atomic.Bool
	rawActive                       bool
	rawHeld                         map[int]rawkey.Event
	audioQuality                    atomic.Int32
	quality                         int
	qualitySize                     [2]int
	qualityChangedAt, qualitySentAt time.Time
	hiddenSince, agentUsedAt        time.Time
	unwatchedSent                   bool // 最近一次送出的設定是否為看不到視窗時的設定。
	qualitySent                     int

	uiEvents, firstPresented       bool
	clipboard                      *clipboard.Sync
	displayRequest                 uint64
	display, displayCount          int
	displayKnown, displayPending   bool
	skippedDisplay                 int // 尚未收到切換通知就略過的影格，其螢幕編號加 1；0 表示沒有。
	frameDisplay, displayedDisplay int

	mode                         viewMode
	toolbarImage                 *ebiten.Image
	toolbarHover, toolbarCapture int
	toolbarDown                  bool

	finalTransform                  ebiten.GeoM
	finalWidth, finalHeight         int
	displayedWidth, displayedHeight int
	lastPixelMetrics                [6]int

	scaler                                      *imageScaler
	enhancer                                    *fsrScaler
	enhancementSupported                        atomic.Bool
	pixelScroll                                 atomic.Bool
	enhancementEnabled                          bool
	peer                                        *p2p.Peer
	mu                                          sync.RWMutex
	frame                                       *image.RGBA   // 最新影格的 CPU 像素；見 picture.go。
	picture                                     nativePicture // 最新影格仍在解碼器的緩衝時不是 nil，此時 frame 為 nil。
	surfacesFailed                              bool          // GPU 無法直接讀取解碼器的緩衝。
	texture                                     *ebiten.Image
	redraw                                      redrawGate
	dirty                                       bool
	changed                                     changedRows // 上次上傳後 frame 變動的列。
	textureFollows                              bool        // texture 是 frame 較早的內容，可只更新變動的列。
	width, height                               int
	lastButtons                                 map[ebiten.MouseButton]bool
	lastKeys                                    map[ebiten.Key]bool
	viewWidth, viewHeight                       int
	controlEnabled                              bool
	lastToggle                                  bool
	suppressFullscreenKey                       bool
	windowX, windowY, windowWidth, windowHeight int
}

func (g *game) isFullscreen() bool {
	if nativeTitlebarControls() {
		return nativeTitlebarOverlay()
	}
	return ebiten.IsFullscreen()
}

func (g *game) toggleFullscreen() {
	if nativeToggleFullscreen() {
		return
	}
	entering := !g.isFullscreen()
	if entering {
		g.windowWidth, g.windowHeight = ebiten.WindowSize()
		g.windowX, g.windowY = ebiten.WindowPosition()
	}
	ebiten.SetFullscreen(entering)
	// 使用引擎全螢幕的其他平台，在退出後還原視窗大小與位置。
	if !entering && !nativeRestoresWindowFrame() && g.windowWidth > 0 && g.windowHeight > 0 {
		ebiten.SetWindowSize(g.windowWidth, g.windowHeight)
		ebiten.SetWindowPosition(g.windowX, g.windowY)
	}
}

func (g *game) Update() (err error) {
	g.focused = ebiten.IsFocused()
	pollNativePointer()
	defer func() {
		connected := g.peer != nil && !g.disconnected && g.peer.Connected()
		if err == nil && g.idleClose.Expired(time.Now(), viewerCloseWhenIdle.Load(), connected) {
			slog.Info("遠端桌面連續 15 分鐘未操作，自動關閉")
			go g.peer.Close()
			err = ebiten.Termination
		}
	}()
	// 顯示／隱藏是本機視窗操作，不依賴新影格或仍存活的遠端連線。
	g.updateAgent()
	if g.peer != nil {
		select {
		case <-g.peer.Done():
			if !g.disconnected {
				g.cancelSystemShortcut()
				g.disconnected = true
				g.releaseRawKeys("遠端連線已結束")
				g.clipboard.CancelKeys("遠端連線已結束")
				parentlink.Emit("disconnected", g.peer.DisconnectReason())
				ebiten.SetWindowTitle(g.windowTitle + " · ⏹")
			}
			if time.Since(g.disconnectedChecked) > time.Second {
				refreshViewerLanguage("")
				g.disconnectedChecked = time.Now()
			}
			reconnecting := g.reconnect != nil && g.reconnect.running
			if !reconnecting && !g.firstPresented && g.peer.Refused() {
				return ebiten.Termination // 主介面正在等候第一張畫面，結束後立即顯示原因。
			}
			if viewerAutoReconnect.Load() || reconnecting {
				if action := g.windowShortcut(false); action != 0 {
					return g.executeWindowShortcut(action)
				}
				return g.updateReconnect()
			}
			if viewerCloseWindowOnDisconnect.Load() || !g.firstPresented {
				return ebiten.Termination
			}
			if action := g.windowShortcut(false); action != 0 {
				return g.executeWindowShortcut(action)
			}
			return nil
		default:
		}
	}
	g.updateWindowFit()
	if algorithm := viewerSuperResolution.Load(); algorithm != g.superResolution {
		g.superResolution = algorithm
		g.ml.reset()
	}
	enabled := viewerImageEnhancement.Load() && g.enhancementSupported.Load() && g.enhancer != nil
	if enabled != g.enhancementEnabled {
		g.enhancementEnabled = enabled
		g.ml.reset()
		slog.Info("畫面增強設定", "enabled", enabled, "backend", "FSR 1 EASU/RCAS", "interpolation", false)
		g.qualitySent = -1
		if g.enhancer != nil {
			g.enhancer.reset()
		}
	}
	if disabled := viewerDisableKeyMapping.Load(); disabled != g.disableKeyMapping {
		g.clipboard.CancelKeys("按鍵映射設定變更")
		clear(g.rawHeld)
		clear(g.lastKeys)
		g.disableKeyMapping = disabled
	}
	defer g.updatePreferences()
	toolbarHandled, toolbarErr := g.updateToolbar()
	if toolbarErr != nil {
		return toolbarErr
	}
	if blocked, err := g.updateSystemShortcut(); blocked {
		return err
	}
	virtualKeyboard := g.virtualKeyboardOpen()
	rawInput := g.updateRawKeys()
	if virtualKeyboard {
		rawInput = true
	} // 虛擬鍵盤只攔實體按鍵，滑鼠仍走既有流程。
	if g.updateCrop(toolbarHandled) {
		return nil
	}
	if !virtualKeyboard {
		if action := g.windowShortcut(rawInput); action != 0 {
			return g.executeWindowShortcut(action)
		}
	}
	if g.systemShortcut != nil && !virtualKeyboard {
		return nil
	}
	// 此組合鍵由本機處理，不把切換組合鍵傳到遠端。
	fullscreenKey := ebiten.IsKeyPressed(ebiten.KeyF)
	if !rawInput && g.focused && fullscreenKey && ebiten.IsKeyPressed(ebiten.KeyShift) && (ebiten.IsKeyPressed(ebiten.KeyControl) || ebiten.IsKeyPressed(ebiten.KeyMeta)) {
		if !g.suppressFullscreenKey {
			g.toggleFullscreen()
		}
		g.suppressFullscreenKey = true
	}
	if g.suppressFullscreenKey {
		for key, down := range g.lastKeys {
			if down && g.peer != nil {
				_ = g.sendControl(p2p.Control{Type: "key", Key: commonKeys[key], Down: false})
			}
			g.lastKeys[key] = false
		}
		if fullscreenKey {
			return nil
		}
		g.suppressFullscreenKey = false
	}

	if nativeFullscreenRequested() {
		g.toggleFullscreen()
	}
	// 持續套用本機游標可見狀態，避免輸入文字或焦點切換後被系統隱藏。
	// 即使 F12 暫停遠端控制，本機游標仍須保持可見。
	if g.focused {
		ebiten.SetCursorMode(ebiten.CursorModeVisible)
		showNativeCursor()
	}
	if g.peer == nil {
		return nil
	}
	// Only the focused Remote window may control the Host. This prevents a
	// same-machine smoke test from continuously fighting the local cursor.
	if !g.focused || nativeTitlebarPopupOpen() || (virtualKeyboard && nativeVirtualKeyboardPointerOver()) {
		mouseHeld := false
		for _, down := range g.lastButtons {
			mouseHeld = mouseHeld || down
		}
		if time.Now().After(g.agentDeadline) && (!virtualKeyboard || mouseHeld) {
			g.clipboard.CancelKeys("遠端顯示 失去焦點或開啟本機選單")
			clear(g.lastButtons)
		}
		return nil
	}
	// F12 is a local safety switch: release control so the local pointer can
	// be recovered during same-machine testing.
	toggle := !rawInput && ebiten.IsKeyPressed(ebiten.KeyF12)
	if toggle && !g.lastToggle {
		g.controlEnabled = !g.controlEnabled
		for k := range g.lastButtons {
			g.lastButtons[k] = false
		}
		for k := range g.lastKeys {
			g.lastKeys[k] = false
		}
	}
	g.lastToggle = toggle
	if !g.controlEnabled || !g.displayInputReady() {
		g.clipboard.CancelKeys("遠端控制暫停或切換螢幕")
		return nil
	}
	// 同一幀的鍵盤狀態先交接，讓滑鼠按鍵與拖曳沿用目前修飾鍵。
	if !rawInput {
		// 貼上屏障等待獨立剪貼簿通道完成，UI 不等待傳輸。
		if g.clipboard != nil && ebiten.IsKeyPressed(ebiten.KeyV) && !g.lastKeys[ebiten.KeyV] && (ebiten.IsKeyPressed(ebiten.KeyControl) || ebiten.IsKeyPressed(ebiten.KeyMeta)) {
			g.clipboard.Poll(true)
		}
		// 先按下修飾鍵、再送一般按鍵、最後放開修飾鍵，避免 map
		// 遍歷順序讓同一幀的 Ctrl／Cmd + V 變成單獨輸入 V。
		modifiers := []ebiten.Key{ebiten.KeyControl, ebiten.KeyMeta, ebiten.KeyShift, ebiten.KeyAlt}
		sendKey := func(key ebiten.Key) {
			down := ebiten.IsKeyPressed(key)
			if g.lastKeys[key] != down {
				_ = g.sendControl(p2p.Control{Type: "key", Key: commonKeys[key], Down: down})
				g.lastKeys[key] = down
			}
		}
		for _, key := range modifiers {
			if ebiten.IsKeyPressed(key) {
				sendKey(key)
			}
		}
		for key := range commonKeys {
			if key == ebiten.KeyControl || key == ebiten.KeyMeta || key == ebiten.KeyShift || key == ebiten.KeyAlt {
				continue
			}
			sendKey(key)
		}
		for _, key := range modifiers {
			if !ebiten.IsKeyPressed(key) {
				sendKey(key)
			}
		}

	}

	iw, ih := g.displayedWidth, g.displayedHeight
	px, py := g.pointerPosition()
	ox, oy, vw, vh := g.viewport(iw, ih)
	fx, fy := (px-ox)/vw, (py-oy)/vh
	inside := g.focused && !toolbarHandled && iw > 0 && ih > 0 && vw > 0 && vh > 0 && px >= ox && px <= ox+vw && py >= oy && py <= oy+vh && py >= float64(g.toolbarHeight()) && fx >= 0 && fx <= 1 && fy >= 0 && fy <= 1
	fx, fy = math.Max(0, math.Min(1, fx)), math.Max(0, math.Min(1, fy))
	wheelX, wheelY := ebiten.Wheel()
	mouseButtons := []ebiten.MouseButton{ebiten.MouseButton0, ebiten.MouseButton1, ebiten.MouseButton2}
	acting := wheelX != 0 || wheelY != 0 // 滾輪不帶位置；按住與放開的同一輪也先送目前位置。
	for _, b := range mouseButtons {
		acting = acting || g.lastButtons[b] || ebiten.IsMouseButtonPressed(b)
	}
	if inside && g.pointer.due(time.Now(), g.pointerTarget(fx, fy), acting) {
		_ = g.sendControl(p2p.Control{Type: "move", X: fx, Y: fy})
	}
	for _, b := range mouseButtons {
		down := ebiten.IsMouseButtonPressed(b)
		if g.lastButtons[b] != down && (!down || inside) {
			n := 1 // YourDesk protocol: 1=left, 2=right, 3=middle
			if b == ebiten.MouseButton1 {
				n = 3
			}
			if b == ebiten.MouseButton2 {
				n = 2
			}
			_ = g.sendControl(p2p.Control{Type: "button", Button: n, Down: down, X: fx, Y: fy})
			g.lastButtons[b] = down
		}
	}

	if inside {
		platform, _ := g.remoteKeyboardPlatform.Load().(string)
		if c, ok := g.scroll.control(time.Now(), wheelX, wheelY, preciseScroll(), g.pixelScroll.Load(), platform); ok {
			_ = g.sendControl(c)
		}
	}
	return nil
}

func (g *game) DrawFinalScreen(screen ebiten.FinalScreen, _ *ebiten.Image, geoM ebiten.GeoM) {
	g.finalTransform = geoM
	w, h := screen.Bounds().Dx(), screen.Bounds().Dy()
	if w < 1 || h < 1 {
		return
	}
	if g.redraw.hidden || g.redraw.repeated(image.Pt(w, h)) {
		return
	}
	g.redraw.started = true
	// Metal 回到 screen render pass 時會清除畫面。裁切圖層須先和影像
	// 合成，再一次提交最終畫布；一般串流保留直接繪製路徑。
	if g.crop.visible() {
		if g.crop.composite == nil || g.crop.composite.Bounds().Size() != image.Pt(w, h) {
			if g.crop.composite != nil {
				g.crop.composite.Dispose()
			}
			g.crop.composite = newLargeImage(w, h)
		}
		g.drawFrame(g.crop.composite)
		screen.DrawImage(g.crop.composite, &ebiten.DrawImageOptions{})
		return
	}
	if g.crop.composite != nil {
		g.crop.composite.Dispose()
		g.crop.composite = nil
	}
	// 直接提交最終畫布，避免視窗動畫期間反覆配置全尺寸 GPU 中間影像。
	g.drawFrame(screen)
}

// 共用實際繪圖路徑，允許以獨立 GPU 畫布驗證像素，無須建立連線。
type viewerCanvas interface {
	Bounds() image.Rectangle
	Fill(color.Color)
	DrawImage(*ebiten.Image, *ebiten.DrawImageOptions)
}

func (g *game) drawFrame(screen viewerCanvas) {
	g.finalWidth, g.finalHeight = screen.Bounds().Dx(), screen.Bounds().Dy()
	defer g.drawToolbar(screen)
	defer g.drawCrop(screen)
	applied := false
	g.mlApplied = false
	var renderWidth, renderHeight int
	defer func() { g.publishEnhancementStatus(applied, renderWidth, renderHeight) }()
	screen.Fill(color.Black)
	g.mu.Lock()
	dirty := g.dirty
	iw, ih := 0, 0
	g.mlNeeded = false
	if g.hasFrame() {
		size := g.frameSize()
		iw, ih = size.X, size.Y
		_, _, vw, vh := g.viewport(iw, ih)
		g.mlNeeded = g.enhancementEnabled && g.superResolution > 0 && (int(vw) > iw || int(vh) > ih)
	}
	if g.mlNeeded && (dirty || !g.ml.initialized) {
		if frame := g.pixels(); frame != nil {
			g.ml.submit(frame, g.frameDisplay, int(g.superResolution)-1)
		}
	} else if !g.mlNeeded && g.ml.initialized {
		g.ml.reset() // 放大兩倍再縮小沒有益處；釋放放大後的影格。
	}
	mlReady := g.ml.current()
	useML := g.mlNeeded && mlReady && !nativeFullscreenTransitioning()
	// 縮放與畫面增強由 GPU 處理，不需要 CPU 像素。
	held := g.picture != nil && !g.mlNeeded && !viewerInterpolation.Load()
	if !held {
		g.pixels()
	}
	baseFrame, baseDirty := g.frame, dirty
	if useML {
		baseFrame = g.ml.frame
		baseDirty = g.ml.revision != g.lastInputMLRevision
	}
	if useML != g.interpolationUsesML {
		g.interpolation.reset()
		baseDirty = true
	}
	g.interpolationUsesML = useML
	g.lastInputMLRevision = g.ml.revision
	// Core ML 只放大真實影格，再交給所選補幀方式；生成幀不再被另一個非同步佇列覆蓋。
	renderFrame, visualDirty := g.interpolation.frame(baseFrame, g.frameDisplay, baseDirty, viewerInterpolation.Load())
	if visualDirty && held && !g.uploadPicture() {
		held, renderFrame = false, g.pixels()
	}
	if visualDirty && (held || renderFrame != nil) {
		if !held {
			g.uploadFrame(renderFrame)
		}
		g.displayedDisplay = g.frameDisplay
		g.displayedViewID = g.frameViewID
	}
	g.dirty = false
	img := g.texture
	g.mu.Unlock()
	if img == nil || iw == 0 || ih == 0 {
		return
	}
	op := &ebiten.DrawImageOptions{Filter: ebiten.FilterNearest}
	enhancing, shrinking := false, false
	g.displayedWidth, g.displayedHeight = iw, ih
	ox, oy, vw, vh := g.viewport(iw, ih)
	renderWidth, renderHeight = int(vw), int(vh)
	metrics := [6]int{iw, ih, g.finalWidth, g.finalHeight, int(vw), int(vh)}
	if metrics != g.lastPixelMetrics {
		g.lastPixelMetrics = metrics
		slog.Info("遠端顯示 像素對應", "來源", fmt.Sprintf("%dx%d", iw, ih),
			"最終畫布", fmt.Sprintf("%dx%d", g.finalWidth, g.finalHeight),
			"顯示", fmt.Sprintf("%dx%d", int(vw), int(vh)), "點對點", int(vw) == iw && int(vh) == ih)
	}
	if useML {
		g.mlApplied = true
		applied = true
		op.Filter = ebiten.FilterLinear
		op.GeoM.Scale(vw/float64(img.Bounds().Dx()), vh/float64(img.Bounds().Dy()))
	} else if g.enhancementEnabled && int(vw) >= iw && int(vh) >= ih && !nativeFullscreenTransitioning() {
		enhancing = true
		img = g.enhancer.Scale(img, int(vw), int(vh), visualDirty)
		applied = img == g.enhancer.output
		op.Filter = ebiten.FilterLinear
		op.GeoM.Scale(vw/float64(img.Bounds().Dx()), vh/float64(img.Bounds().Dy()))
	} else if g.scaler != nil && g.scaler.ready(img, int(vw), int(vh), visualDirty) {
		img = g.scaler.Scale(img, int(vw), int(vh), visualDirty)
		shrinking = img != g.texture // 一比一時直接使用原圖。
	} else {
		// 尺寸變動期間與放大模式直接取樣原圖，維持畫面更新。
		op.Filter = ebiten.FilterLinear
		op.DisableMipmaps = true
		op.GeoM.Scale(vw/float64(img.Bounds().Dx()), vh/float64(img.Bounds().Dy()))
	}
	op.GeoM.Translate(ox, oy)
	screen.DrawImage(img, op)
	// 視窗放大或遠端改變解析度後，另一種縮放方式的中間影像不再使用；4K 時合計可達數十 MB。
	if !nativeFullscreenTransitioning() {
		if !enhancing && !g.mlNeeded && g.enhancer != nil { // Core ML 來不及時會暫時改用增強，須保留。
			g.enhancer.reset()
		}
		if !shrinking && g.scaler != nil {
			g.scaler.release()
		}
	}
	newPresentation := visualDirty
	if viewerInterpolation.Load() {
		// 真實影格的緩衝會重用，指標相同仍可能是新畫面。
		newPresentation = visualDirty || renderFrame != g.lastRenderFrame
	}
	if newPresentation {
		g.renderedFrames.Add(1)
	}
	g.lastRenderFrame = renderFrame
	if dirty {
		g.presentedFrames.Add(1)
	}
	g.announceFirstFrame()
}

// exitWhenAsked 在介面要求結束時先通知被控端再退出，不經繪圖迴圈：視窗可能正縮到 Dock、
// 尚未開啟或等待重連。介面在 2 秒後會強制終止。
func (g *game) exitWhenAsked(ctx context.Context, quit <-chan struct{}) {
	select {
	case <-quit:
	case <-ctx.Done(): // 系統的結束訊號只會關閉連線，視窗會留在斷線畫面；自動重新連線時則一直停在重連中。
	}
	// 與通知被控端同時進行；兩者依序執行，最壞會超過介面的時限而來不及卸載。
	go clipboard.ReleaseOffers()
	g.mu.RLock()
	connection := g.connection
	g.mu.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	if connection != nil {
		_ = connection.CloseAndWait(ctx)
	}
	clipboard.ReleaseOffers()
	os.Exit(0)
}

// 用戶端以第一個影格判斷連線完成；視窗被遮住時仍須回報。
func (g *game) announceFirstFrame() {
	if g.uiEvents && !g.firstPresented {
		g.firstPresented = true
		parentlink.Emit("frame", "")
	}
}

func (g *game) Layout(outW, outH int) (int, int) {
	w, h := g.LayoutF(float64(outW), float64(outH))
	return int(w), int(h)
}

func main() {
	authlog.Start(buildinfo.Current(), "viewer")
	defer nativeCloseTitlebar()
	signalURL := flag.String("signal", "wss://127.0.0.1:8080/ws", "rendezvous WebSocket URL")
	name := flag.String("name", "", "遠端顯示 顯示名稱")
	room := flag.String("room", "", "pairing room")
	secretStdin := flag.Bool("secret-stdin", false, "從標準輸入的私有管道讀取連線密碼")
	codec := flag.String("codec", "auto", "decoder mode: auto, hardware, software")
	interactiveAuth := flag.Bool("interactive-auth", false, "透過 Client UI 輸入配對密碼")
	flag.IntVar(&sourceFPSLimit, "source-fps", 20, "來源串流 FPS 上限（5～60）")
	mcpManaged := flag.Bool("mcp-managed", false, "由 MCP 管理的遠端連線")
	mcpPaused := flag.Bool("mcp-paused", false, "MCP 連線建立後立即暫停串流")
	mcpHidden := flag.Bool("mcp-hidden", false, "MCP 背景操作，直到使用者開啟遠端畫面")
	backgroundDiagnostic := flag.Bool("diagnostic", false, "背景串流診斷，不開啟 遠端顯示")
	transport := flag.String("transport", "", "虛擬傳輸模式：空白為原生 UDP，tailcat 為實驗性 Tailcat")
	terminalMode := flag.Bool("terminal", false, "互動式遠端終端機")
	filesMode := flag.Bool("file-transfer", false, "獨立檔案傳輸，不啟動桌面或命令列")
	flag.Parse()
	// Ebiten 已在主執行緒完成 AppKit 初始化。獨立啟動的 Viewer 保留自己的圖示。
	if *interactiveAuth || *mcpManaged {
		appwindow.UseAccessoryWindow()
	}
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "source-fps" {
			sourceFPSOverride = true
		}
	})
	if sourceFPSLimit < 5 || sourceFPSLimit > 60 {
		slog.Error("來源 FPS 上限必須為 5～60")
		os.Exit(2)
	}
	if *room == "" {
		fatal(fmt.Errorf("必須提供 -room"))
	}
	if !*secretStdin {
		fatal(fmt.Errorf("必須透過標準輸入提供連線密碼"))
	}
	if *filesMode && (*terminalMode || *backgroundDiagnostic) {
		fatal(fmt.Errorf("檔案傳輸不能與其他連線模式同時啟用"))
	}
	// 主介面改由主程式的執行檔負責這兩種連線；此處供更新前仍在執行的舊版主介面使用。
	if *filesMode || *terminalMode {
		if err := commandsession.Run(*signalURL, *room, peertransport.Mode(*transport), *filesMode); err != nil {
			fatal(err)
		}
		return
	}
	framepool.LimitGarbage()
	if *backgroundDiagnostic {
		if err := runBackgroundDiagnostic(*signalURL, *room, *codec, peertransport.Mode(*transport)); err != nil {
			fatal(err)
		}
		return
	}
	passwords := parentlink.NewInput()
	passwords.ProbeFPS = probeFPS
	passwords.Queued = ebiten.ScheduleFrame // 背景操作不等下一輪定時檢查。
	secret, err := passwords.Read(context.Background(), false)
	if err != nil {
		fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	connected := make(chan struct{})
	go func() {
		select {
		case <-passwords.Quit:
			stop()
		case <-connected:
		}
	}()
	// 撥號期間先偵測可解碼的格式，通道開啟時就能立即公告。
	if !softwareCodecOnly(*codec) {
		video.StartDecodeProbe()
	}
	var sig *signaling.Client
	if address, direct := signaling.DirectAddress(*room); direct {
		sig, err = signaling.DialDirect(ctx, address, secret)
	} else {
		sig, err = signaling.Dial(ctx, *signalURL, *room, signaling.RoleViewer, secret)
	}
	if err != nil {
		fatal(err)
	}
	defer sig.Close()
	if *interactiveAuth {
		resolve := passwords.Resolver()
		sig.ResolveSecret = func(ctx context.Context) ([]byte, error) {
			value, err := resolve(ctx)
			if err == nil {
				secret = append([]byte(nil), value...)
			}
			return value, err
		}
	}

	scaler, err := newImageScaler()
	if err != nil {
		fatal(fmt.Errorf("縮圖著色器初始化失敗：%w", err))
	}
	defer scaler.Close()
	ml := newMLWorker()
	defer ml.Close()
	enhancer, enhanceErr := newFSRScaler()
	if enhanceErr != nil {
		slog.Warn("FSR 1 shader 無法編譯，保留原始串流", "error", enhanceErr)
	}
	if enhancer != nil {
		defer enhancer.Close()
	}
	g := &game{agentViewChanging: *mcpPaused, agentHeadless: *mcpHidden, agentRequests: passwords.Requests, rawHeld: make(map[int]rawkey.Event), quality: 1, qualitySent: -1, uiEvents: *interactiveAuth, clipboard: clipboard.NewViewer(), scaler: scaler, ml: ml, enhancer: enhancer, lastButtons: make(map[ebiten.MouseButton]bool), lastKeys: make(map[ebiten.Key]bool), controlEnabled: true, redraw: redrawGate{arrived: make(chan struct{}, 1)}}
	setSleepInterrupt(g.redraw.arrived) // 新影格不等引擎休眠結束。
	defer g.interpolation.reset()
	handshakeCtx, cancelHandshake := context.WithTimeout(ctx, 90*time.Second)
	defer cancelHandshake()
	g.preferences = openViewerPreferences(*signalURL, *room)
	language := refreshViewerLanguage("")
	defer g.preferences.Close()
	g.mode = viewMode(g.preferences.current.Scale)
	g.quality = g.preferences.current.Quality
	g.audioQuality.Store(int32(g.quality))
	g.controlEnabled = g.preferences.current.Control
	g.restorePreferences, g.restoreDisplay = true, true
	connection, err := openViewerConnection(ctx, handshakeCtx, sig, g, *codec, peertransport.Mode(*transport), false)
	if err != nil {
		fatal(err)
	}
	g.mu.Lock()
	g.connection = connection
	g.peer = connection.peer
	g.clipboard = connection.clipboard
	g.mu.Unlock()
	close(connected)
	go g.exitWhenAsked(ctx, passwords.Quit)
	parentlink.Emit("authenticated", "")
	defer func() {
		g.mu.RLock()
		connection := g.connection
		g.mu.RUnlock()
		go clipboard.ReleaseOffers()
		if connection != nil {
			shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := connection.CloseAndWait(shutdown); err != nil {
				authlog.Stacks()
				slog.Warn("遠端顯示 結束清理逾時，停止等待背景工作", "error", err)
			}
		}
		clipboard.ReleaseOffers() // 等候上面的卸載，包含期間才掛載的清單；清理逾時也一樣。
	}()
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				language = refreshViewerLanguage(language)
			}
		}
	}()
	g.reconnect = newViewerReconnect(ctx, g, *signalURL, *room, secret, *codec, peertransport.Mode(*transport))
	defer g.reconnect.cancel()

	if *mcpPaused {
		if err := g.initializePausedVideo(ctx); err != nil {
			fatal(err)
			return
		}
		if g.agentPaused {
			parentlink.Emit("agent-ready", "")
		}
	}
	if *mcpHidden && !g.runAgentHidden(ctx) {
		return
	}
	displayName := strings.TrimSpace(*name)
	if displayName == "" {
		displayName = "YourDesk"
	}
	g.windowTitle = displayName + " / " + *room
	ebiten.SetWindowTitle(g.windowTitle)
	if runtime.GOOS != "darwin" { // macOS 的視窗沒有圖示，引擎會直接捨棄；不必花時間解碼。
		if icon := branding.Icon(); icon != nil {
			ebiten.SetWindowIcon([]image.Image{icon})
		}
	}
	ebiten.SetCursorMode(ebiten.CursorModeVisible)
	// Agent 由私有管道操作時，失焦仍須處理更新與回應。
	ebiten.SetRunnableOnUnfocused(true)
	// 沒有變化時由引擎略過繪製與送顯，見 game.Draw。
	ebiten.SetScreenClearedEveryFrame(!skipsUnchangedFrames)
	ebiten.SetWindowResizingMode(ebiten.WindowResizingModeEnabled)
	ebiten.SetWindowSizeLimits(640, 270, -1, -1)
	ebiten.SetWindowSize(g.preferences.current.Width, g.preferences.current.Height)
	nativePrepareViewerWindow()
	if err := ebiten.RunGame(g); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	if parentlink.QuitRequested() {
		clipboard.ReleaseOffers()
		os.Exit(0)
	}
	mode := flag.Lookup("transport")
	message := parentlink.Message(err, mode != nil && mode.Value.String() == string(peertransport.Tailcat))
	parentlink.Emit("error", message)
	fmt.Fprintln(os.Stderr, "yourdesk-remote:", err)
	clipboard.ReleaseOffers()
	os.Exit(1)
}

var commonKeys = map[ebiten.Key]string{
	ebiten.KeyA: "a", ebiten.KeyB: "b", ebiten.KeyC: "c", ebiten.KeyD: "d", ebiten.KeyE: "e",
	ebiten.KeyF: "f", ebiten.KeyG: "g", ebiten.KeyH: "h", ebiten.KeyI: "i", ebiten.KeyJ: "j",
	ebiten.KeyK: "k", ebiten.KeyL: "l", ebiten.KeyM: "m", ebiten.KeyN: "n", ebiten.KeyO: "o",
	ebiten.KeyP: "p", ebiten.KeyQ: "q", ebiten.KeyR: "r", ebiten.KeyS: "s", ebiten.KeyT: "t",
	ebiten.KeyU: "u", ebiten.KeyV: "v", ebiten.KeyW: "w", ebiten.KeyX: "x", ebiten.KeyY: "y",
	ebiten.KeyZ: "z", ebiten.KeyEnter: "enter", ebiten.KeyEscape: "escape", ebiten.KeySpace: "space",
	ebiten.KeyBackspace: "backspace", ebiten.KeyTab: "tab",
	ebiten.KeyDigit0: "0", ebiten.KeyDigit1: "1", ebiten.KeyDigit2: "2", ebiten.KeyDigit3: "3", ebiten.KeyDigit4: "4",
	ebiten.KeyDigit5: "5", ebiten.KeyDigit6: "6", ebiten.KeyDigit7: "7", ebiten.KeyDigit8: "8", ebiten.KeyDigit9: "9",
	ebiten.KeyArrowUp: "arrowup", ebiten.KeyArrowDown: "arrowdown", ebiten.KeyArrowLeft: "arrowleft", ebiten.KeyArrowRight: "arrowright",
	ebiten.KeyDelete: "delete", ebiten.KeyHome: "home", ebiten.KeyEnd: "end", ebiten.KeyPageUp: "pageup", ebiten.KeyPageDown: "pagedown",
	ebiten.KeyShift: "shift", ebiten.KeyControl: "control", ebiten.KeyAlt: "alt", ebiten.KeyMeta: "meta",
	ebiten.KeyF1: "f1", ebiten.KeyF2: "f2", ebiten.KeyF3: "f3", ebiten.KeyF4: "f4", ebiten.KeyF5: "f5", ebiten.KeyF6: "f6",
	ebiten.KeyF7: "f7", ebiten.KeyF8: "f8", ebiten.KeyF9: "f9", ebiten.KeyF10: "f10", ebiten.KeyF11: "f11", ebiten.KeyF12: "f12",
}

// 直接以目前螢幕的實體像素繪圖，避免 Retina 先縮小再放大。
// Ebitengine 同時將游標座標轉換至此座標空間，維持點擊與黑邊一致。
func (g *game) LayoutF(outW, outH float64) (float64, float64) {
	scale := ebiten.Monitor().DeviceScaleFactor()
	g.deviceScale = scale
	g.viewWidth = max(1, int(math.Ceil(outW*scale)))
	g.viewHeight = max(1, int(math.Ceil(outH*scale)))
	return float64(g.viewWidth), float64(g.viewHeight)
}
