//go:build darwin

package main

/*
#cgo CFLAGS: -fobjc-arc
#include <stdlib.h>
#include "compose_darwin.h"
*/
import "C"

import "unsafe"

// 语泡输入框的 macOS 面板（compose_darwin.m），逻辑在 compose.go。

func nativeComposeIsOpen() bool { return C.compose_is_open() == 1 }

func nativeComposeOpen(x, y float64, prefill, title string, pid int, targetLabel string) {
	c, ca, ct := C.CString(prefill), C.CString(title), C.CString(targetLabel)
	defer C.free(unsafe.Pointer(c))
	defer C.free(unsafe.Pointer(ca))
	defer C.free(unsafe.Pointer(ct))
	C.compose_open(C.double(x), C.double(y), c, ca, C.int(pid), ct)
}

func nativeComposeClose() { C.compose_close() }

func nativeComposeSnapshot() (text string, caret int, box, caretRect Rect, ok bool) {
	var cc C.int
	var bx, by, bw, bh, cx, cy, cw, ch C.double
	p := C.compose_snapshot(&cc, &bx, &by, &bw, &bh, &cx, &cy, &cw, &ch)
	if p == nil {
		return "", 0, Rect{}, Rect{}, false
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p), int(cc),
		Rect{X: float64(bx), Y: float64(by), W: float64(bw), H: float64(bh)},
		Rect{X: float64(cx), Y: float64(cy), W: float64(cw), H: float64(ch)}, true
}

func nativeComposeReplace(loc, n int, expect, text string) bool {
	ce, ct := C.CString(expect), C.CString(text)
	defer C.free(unsafe.Pointer(ce))
	defer C.free(unsafe.Pointer(ct))
	return C.compose_replace(C.int(loc), C.int(n), ce, ct) == 1
}

func nativeComposeSetTitle(title string, warn bool) {
	c := C.CString(title)
	defer C.free(unsafe.Pointer(c))
	C.compose_set_title(c, C.int(b2i(warn)))
}

// pasteOnly 粘贴到前台 App 的光标处（不先全选）。
func pasteOnly(text string) {
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	C.paste_only(c)
}

// composeTargetField：填回的目标。面板不激活语泡，前台一直是原 App，直接读它现在的焦点。
func composeTargetField() (Field, bool) { return readFocused() }

//export goComposeSubmit
func goComposeSubmit() { composeSubmit() }

//export goComposeCancel
func goComposeCancel() { closeCompose(true) }

//export goComposeChanged
func goComposeChanged() {} // 主循环每 200ms 取一次内容，这里不用做事
