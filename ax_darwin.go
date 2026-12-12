//go:build darwin

package main

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework ApplicationServices -framework Carbon -framework QuartzCore
#include <stdlib.h>
#include "ax_darwin.h"
*/
import "C"

import "unsafe"

func axTrusted() bool {
	return C.ax_is_trusted() == 1
}

func axRequestTrust() {
	C.ax_request_trust()
}

// readSelection 读前台 App 里选中的文字；读不到返回 ok=false（Selection 里仍带 App、角色和错误码，诊断用）。
func readSelection() (Selection, bool) {
	var cs C.AxSelection
	C.ax_read_selection(&cs)
	defer C.ax_free_selection(&cs)
	if cs.err != 0 {
		return Selection{App: C.GoString(cs.appName), BundleID: C.GoString(cs.bundleID), Role: C.GoString(cs.role), Err: int(cs.err)}, false
	}
	return Selection{
		Role:     C.GoString(cs.role),
		Text:     C.GoString(cs.text),
		App:      C.GoString(cs.appName),
		BundleID: C.GoString(cs.bundleID),
		Pid:      int(cs.pid),
		Editable: cs.editable == 1,
		HasRect:  cs.hasRect == 1,
		Rect:     Rect{X: float64(cs.x), Y: float64(cs.y), W: float64(cs.w), H: float64(cs.h)},
	}, true
}

// copySelection 用 ⌘C 取选中的文字（AX 读不到时的兜底，只在用户按快捷键时用），取完恢复剪贴板。
func copySelection() string {
	p := C.ax_copy_selection()
	if p == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}

// copyAll 用 ⌘A ⌘C 取输入框全部内容（读不到输入框的 App 手动检查用）。
func copyAll() string {
	p := C.ax_copy_all()
	if p == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}

// pasteReplaceAll 用 ⌘A + 粘贴替换输入框全部内容。
func pasteReplaceAll(text string) {
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	C.paste_replace_all(c)
}

// textEndRect 返回焦点输入框里最后一段实际文字末尾的矩形（光标不可信时当作光标）。
func textEndRect() (Rect, bool) {
	var x, y, w, h C.double
	if C.ax_text_end_rect(&x, &y, &w, &h) == 0 {
		return Rect{}, false
	}
	return Rect{X: float64(x), Y: float64(y), W: float64(w), H: float64(h)}, true
}

// frontWindowRect 返回前台窗口的矩形（AX 坐标）。
func frontWindowRect() (Rect, bool) {
	var x, y, w, h C.double
	if C.ax_front_window_rect(&x, &y, &w, &h) == 0 {
		return Rect{}, false
	}
	return Rect{X: float64(x), Y: float64(y), W: float64(w), H: float64(h)}, true
}

func setPasteboard(text string) {
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	C.pasteboard_set(c)
}

// axEnableWeb 让 Electron 程序（飞书等）公开输入框的无障碍信息，每个进程一次。
func axEnableWeb(pid int) { C.ax_enable_web_accessibility(C.int(pid)) }

// axDump 返回焦点输入框的全部属性，排查兼容问题用。
func axDump() string {
	p := C.ax_dump_focused()
	if p == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}

// axDumpApp 返回 App 的无障碍树概况（诊断读不到焦点元素的 App 用）。
func axDumpApp(pid int) string {
	p := C.ax_dump_app(C.int(pid))
	if p == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}

// axReplace 把焦点输入框里 [loc, loc+n)（UTF-16）替换成 text，见 ax_darwin.h 的返回值说明。
func axReplace(pid, loc, n int, expect, text string) int {
	ce, ct := C.CString(expect), C.CString(text)
	defer C.free(unsafe.Pointer(ce))
	defer C.free(unsafe.Pointer(ct))
	return int(C.ax_replace(C.int(pid), C.int(loc), C.int(n), ce, ct))
}

// readFocused 读取当前前台 App 的焦点输入框；读不到时 ok=false。
func readFocused() (Field, bool) {
	var cf C.AxField
	C.ax_read_focused(&cf)
	defer C.ax_free_field(&cf)

	if cf.err != 0 {
		// 读不到输入框也带上前台 App，菜单和 ⌃⌥E 要用；Err 给诊断看。
		return Field{App: C.GoString(cf.appName), BundleID: C.GoString(cf.bundleID), Pid: int(cf.pid), Err: int(cf.err)}, false
	}
	f := Field{
		App:          C.GoString(cf.appName),
		BundleID:     C.GoString(cf.bundleID),
		Pid:          int(cf.pid),
		Role:         C.GoString(cf.role),
		Subrole:      C.GoString(cf.subrole),
		Title:        C.GoString(cf.title),
		Value:        C.GoString(cf.value),
		ValueBase:    int(cf.valueBase),
		ValueLen:     int(cf.valueLen),
		CaretLoc:     int(cf.caretLoc),
		CaretLen:     int(cf.caretLen),
		HasRect:      cf.hasRect == 1,
		Box:          Rect{X: float64(cf.x), Y: float64(cf.y), W: float64(cf.w), H: float64(cf.h)},
		HasCaretRect: cf.hasCaretRect == 1,
		Caret:        Rect{X: float64(cf.cx), Y: float64(cf.cy), W: float64(cf.cw), H: float64(cf.ch)},
		Secure:       cf.secure == 1,
		SecureInput:  cf.secureInput == 1,
		IMECJK:       cf.imeCJK == 1,
		Editable:     cf.editable == 1,
		Placeholder:  cf.placeholder == 1,
		RawValue:     C.GoString(cf.rawValue),
	}
	return f, true
}
