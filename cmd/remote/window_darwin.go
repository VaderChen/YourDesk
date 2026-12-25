//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework Cocoa -framework WebKit
int yd_fullscreen_requested(void);
void yd_toggle_fullscreen(void);
int yd_fullscreen_transitioning(void);
void yd_confirm_crop(void);
void yd_virtual_keyboard(const char *json);
void yd_input_notice(const char *json);
void yd_system_shortcut(const char *label, int secure, int remote);
void yd_cancel_system_shortcut(void);
void yd_set_crop(int state, const char *message);
int yd_titlebar_overlay(void);
int yd_titlebar_visible(void);
void yd_prepare_window(void);
int yd_window_visible(void);
void yd_configure_titlebar(const char *html);
void yd_set_displays(int index, int count, int pending);
#include <stdlib.h>
int yd_titlebar_action(void);
int yd_virtual_keyboard_hit(void);
void yd_set_titlebar_mode(int mode);
void yd_set_codec_status(const char *codec,const char *source,const char *receiver);
void yd_set_audio_status(const char *json);
void yd_set_traffic(double tx, double rx, double fps, int render);
void yd_set_quality(int quality);
void yd_set_enhancement_status(const char *json);
void yd_set_language(const char *dictionary, const char *language);
void yd_set_hints_hidden(int hidden);
void yd_set_theme(int theme);
*/
import "C"
import (
	"encoding/json"
	"unsafe"
)

var titlebarPage = C.CString(viewerTitlebarHTML())

func nativeFullscreenRequested() bool { return C.yd_fullscreen_requested() != 0 }

func nativeToggleFullscreen() bool        { C.yd_toggle_fullscreen(); return true }
func nativeFullscreenTransitioning() bool { return C.yd_fullscreen_transitioning() != 0 }

func nativeRestoresWindowFrame() bool { return true }

func nativeTitlebarControls() bool { return true }

func nativeConfigureTitlebar() { C.yd_configure_titlebar(titlebarPage) }

func nativeTitlebarAction() int { return int(C.yd_titlebar_action()) }

func nativeSetTitlebarMode(mode int) { C.yd_set_titlebar_mode(C.int(mode)) }

func nativeSetDisplays(index, count int, pending bool) {
	p := 0
	if pending {
		p = 1
	}
	C.yd_set_displays(C.int(index), C.int(count), C.int(p))
}
func nativeCloseTitlebar() { C.free(unsafe.Pointer(titlebarPage)) }

func nativeSetTraffic(tx, rx, fps float64, render bool) {
	flag := C.int(0)
	if render {
		flag = 1
	}
	C.yd_set_traffic(C.double(tx), C.double(rx), C.double(fps), flag)
}

func nativeSetQuality(quality int) { C.yd_set_quality(C.int(quality)) }

func nativeTitlebarOverlay() bool { return C.yd_titlebar_overlay() != 0 }
func nativeTitlebarVisible() bool { return C.yd_titlebar_visible() != 0 }

func nativeSetLanguage(dictionary, language string) {
	data, lang := C.CString(dictionary), C.CString(language)
	defer C.free(unsafe.Pointer(data))
	defer C.free(unsafe.Pointer(lang))
	C.yd_set_language(data, lang)
}

func nativeSetHintsHidden(hidden bool) {
	flag := C.int(0)
	if hidden {
		flag = 1
	}
	C.yd_set_hints_hidden(flag)
}

func nativeSetTheme(theme string) {
	C.yd_set_theme(C.int(map[string]int{"light": 1, "dark": 2}[theme]))
}

func nativeSetCodecStatus(codec, source, receiver string) {
	c, s, r := C.CString(codec), C.CString(source), C.CString(receiver)
	defer C.free(unsafe.Pointer(c))
	defer C.free(unsafe.Pointer(s))
	defer C.free(unsafe.Pointer(r))
	C.yd_set_codec_status(c, s, r)
}

func nativeSetAudioStatus(status audioDisplayStatus) {
	data, err := json.Marshal(status)
	if err != nil {
		return
	}
	value := C.CString(string(data))
	defer C.free(unsafe.Pointer(value))
	C.yd_set_audio_status(value)
}

func nativeVirtualKeyboardPointerOver() bool { return C.yd_virtual_keyboard_hit() != 0 }
func nativeTitlebarPopupOpen() bool          { return false }

func nativePrepareViewerWindow() { C.yd_prepare_window() }
func nativeWindowVisible() bool  { return C.yd_window_visible() != 0 }

func nativeSetEnhancementStatus(status enhancementDisplayStatus) {
	data, err := json.Marshal(status)
	if err != nil {
		return
	}
	value := C.CString(string(data))
	defer C.free(unsafe.Pointer(value))
	C.yd_set_enhancement_status(value)
}

func nativeSetCrop(state int, message string) {
	p := C.CString(message)
	defer C.free(unsafe.Pointer(p))
	C.yd_set_crop(C.int(state), p)
}

func nativeConfirmCrop() { C.yd_confirm_crop() }

func nativeShowVirtualKeyboard(payload string) bool {
	value := C.CString(payload)
	defer C.free(unsafe.Pointer(value))
	C.yd_virtual_keyboard(value)
	return true
}

func nativeShowSystemShortcut(label string, secure, remote bool) bool {
	value := C.CString(label)
	defer C.free(unsafe.Pointer(value))
	flag := C.int(0)
	if secure {
		flag = 1
	}
	available := C.int(0)
	if remote {
		available = 1
	}
	C.yd_system_shortcut(value, flag, available)
	return true
}
func nativeCancelSystemShortcut() { C.yd_cancel_system_shortcut() }

func nativeShowInputNotice(message string) {
	data, _ := json.Marshal(message)
	value := C.CString(string(data))
	defer C.free(unsafe.Pointer(value))
	C.yd_input_notice(value)
}
