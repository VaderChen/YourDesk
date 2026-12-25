//go:build (!darwin && !windows) || !cgo

package main

func nativeFullscreenRequested() bool { return false }

func nativeRestoresWindowFrame() bool { return false }

func nativeTitlebarControls() bool { return false }

func nativeConfigureTitlebar() {}

func nativeTitlebarAction() int { return 0 }

func nativeSetTitlebarMode(int) {}

func nativeSetDisplays(int, int, bool) {}
func nativeCloseTitlebar()             {}

func nativeSetTraffic(float64, float64, float64, bool) {}

func nativeSetQuality(int) {}

func nativeToggleFullscreen() bool        { return false }
func nativeFullscreenTransitioning() bool { return false }

func nativeTitlebarOverlay() bool { return false }
func nativeTitlebarVisible() bool { return false }

func nativeSetLanguage(string, string) {}
func nativeSetHintsHidden(bool)        {}
func nativeSetTheme(string)            {}

func nativeSetCodecStatus(string, string, string) {}
func nativeSetAudioStatus(audioDisplayStatus)     {}

func nativeVirtualKeyboardPointerOver() bool { return false }
func nativeTitlebarPopupOpen() bool          { return false }

func nativePrepareViewerWindow() {}
func nativeWindowVisible() bool  { return true }

func nativeSetEnhancementStatus(enhancementDisplayStatus) {}

func nativeSetCrop(int, string) {}

func nativeConfirmCrop()                    {}
func nativeShowVirtualKeyboard(string) bool { return false }

func nativeShowSystemShortcut(string, bool, bool) bool { return false }
func nativeCancelSystemShortcut()                      {}

func nativeShowInputNotice(string) {}
