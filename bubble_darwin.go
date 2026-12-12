//go:build darwin

package main

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework QuartzCore
#include <stdlib.h>
#include "bubble_darwin.h"
*/
import "C"

import (
	"fmt"
	"strings"
	"unsafe"
)

// 以下 go* 函数由菜单在主线程回调，不能做阻塞主线程的事。

//export goSetPaused
func goSetPaused(p C.int) {
	paused.Store(p != 0)
}

//export goToggleCurrentApp
func goToggleCurrentApp() { onToggleCurrentApp() }

func openGuide() { C.app_open_guide() }

//export goOpenSettings
func goOpenSettings() { openSettingsPage() }

//export goSetupModel
func goSetupModel() { setupModel() }

//export goUpdateClicked
func goUpdateClicked() { onUpdateClicked() }

func setUpdateItem(title string, enabled bool, tip string) {
	ct, ctip := C.CString(title), C.CString(tip)
	defer C.free(unsafe.Pointer(ct))
	defer C.free(unsafe.Pointer(ctip))
	C.app_set_update_item(ct, C.int(b2i(enabled)), ctip)
}

//export goWarningClicked
func goWarningClicked() { onWarningClicked() }

//export goCycleTarget
func goCycleTarget() { onCycleTarget() }

//export goResetPosition
func goResetPosition() { onResetPosition() }

// goBubbleDragged：用户拖完气泡，x/y 是面板左上角（AX 坐标）。
//
//export goBubbleDragged
func goBubbleDragged(x, y C.int) { onBubbleDragged(int(x), int(y)) }

func setTargetLabel(label string) {
	c := C.CString(label)
	defer C.free(unsafe.Pointer(c))
	C.app_set_target_label(c)
}

func setOpacity(v float64) { C.bubble_set_opacity(C.double(v)) }

// appInit / appRun 必须在主线程调用（main 包的 init 里锁了主线程）。
func appInit() { C.app_init() }
func appRun()  { C.app_run() }

func setWarning(tip string) {
	if tip == "" {
		C.app_set_warning(nil)
		return
	}
	c := C.CString(tip)
	defer C.free(unsafe.Pointer(c))
	C.app_set_warning(c)
}

// bubbleSet 设置主胶囊文字和纠错胶囊（issues 每行一条，字段用 \t 分隔）。
func bubbleSet(text, issues, hint string, dot int, dim, loading bool) {
	ct, ci, ch := C.CString(text), C.CString(issues), C.CString(hint)
	defer C.free(unsafe.Pointer(ct))
	defer C.free(unsafe.Pointer(ci))
	defer C.free(unsafe.Pointer(ch))
	C.bubble_set(ct, ci, ch, C.int(dot), C.int(b2i(dim)), C.int(b2i(loading)))
}

//export goInspect
func goInspect() { inspectorToggle() }

func setDevMenu(on bool, h Hotkey) {
	c := C.CString(h.MenuChar)
	defer C.free(unsafe.Pointer(c))
	C.app_set_dev_menu(C.int(b2i(on)), c, C.uint(h.Mods))
}

//export goHotKey
func goHotKey(id C.int) { onHotKey(int(id)) }

func hotkeyRegister(id int, h Hotkey) error {
	if st := C.hotkey_register(C.int(id), C.uint(h.KeyCode), C.uint(h.Mods)); st != 0 {
		return fmt.Errorf("注册 %s 失败（%d），可能被别的 App 占用", h.Display, int(st))
	}
	return nil
}

func hotkeyUnregister(id int) { C.hotkey_unregister(C.int(id)) }

//export goMouseDown
func goMouseDown() { onMouseDown() }

//export goMouseUp
func goMouseUp(x, y, clicks, dragged C.int) { onMouseUp(int(x), int(y), int(clicks), dragged != 0) }

//export goKeyDown
func goKeyDown() { onKeyDown() }

//export goSetModel
func goSetModel(p, m C.int) { onSetModel(int(p), int(m)) }

// setProfilesMenu 刷新「模型 ▸ 供应商 ▸ 模型」：providers[i] 的可选模型是 models[i]。
func setProfilesMenu(providers []string, models [][]string, curP, curM int) {
	lines := make([]string, len(providers))
	for i, p := range providers {
		lines[i] = strings.Join(append([]string{p}, models[i]...), "\t")
	}
	c := C.CString(strings.Join(lines, "\n"))
	defer C.free(unsafe.Pointer(c))
	C.app_set_profiles(c, C.int(curP), C.int(curM))
}

//export goSetTarget
func goSetTarget(i C.int) { onSetTarget(int(i)) }

func setTargetsMenu(labels []string, current int) {
	c := C.CString(strings.Join(labels, "\n"))
	defer C.free(unsafe.Pointer(c))
	C.app_set_targets(c, C.int(current))
}

//export goMenuWillOpen
func goMenuWillOpen() { onMenuWillOpen() }

//export goToggleSelection
func goToggleSelection() { onToggleSelection() }

func setSelectionMenu(on bool) { C.app_set_selection_on(C.int(b2i(on))) }

// setResetVisible：「恢复气泡默认位置」只在当前 App 拖过气泡时显示。
func setResetVisible(on bool) { C.app_set_reset_visible(C.int(b2i(on))) }

func setUsageMenu(today, month string) {
	ct, cm := C.CString(today), C.CString(month)
	defer C.free(unsafe.Pointer(ct))
	defer C.free(unsafe.Pointer(cm))
	C.app_set_usage(ct, cm)
}

func bubbleSetWrap(lines int) { C.bubble_set_wrap(C.int(lines)) }

// statusItemRect 返回菜单栏语泡图标的矩形（AX 坐标）。
func statusItemRect() (Rect, bool) {
	var x, y, w, h C.double
	if C.status_item_rect(&x, &y, &w, &h) == 0 {
		return Rect{}, false
	}
	return Rect{X: float64(x), Y: float64(y), W: float64(w), H: float64(h)}, true
}

func mouseLocation() (float64, float64) {
	var x, y C.double
	C.mouse_location(&x, &y)
	return float64(x), float64(y)
}

func setMenuShortcuts(toggle, cycle Hotkey) {
	ct, cc := C.CString(toggle.MenuChar), C.CString(cycle.MenuChar)
	defer C.free(unsafe.Pointer(ct))
	defer C.free(unsafe.Pointer(cc))
	C.app_set_menu_shortcuts(ct, C.uint(toggle.Mods), cc, C.uint(cycle.Mods))
}

// goBubbleClicked：0 = 主胶囊（整句采用），1…3 = 第几条纠错。
//
//export goBubbleClicked
func goBubbleClicked(index C.int) { onAdopt(int(index)) }

// setCurrentApp 更新菜单里「在 X 里启用」和菜单栏图标的状态灯；name 为空时隐藏。
func setCurrentApp(name string, enabled, readable bool) {
	if name == "" {
		C.app_set_current_app(nil, 0, 0)
		return
	}
	c := C.CString(name)
	defer C.free(unsafe.Pointer(c))
	C.app_set_current_app(c, C.int(b2i(enabled)), C.int(b2i(readable)))
}

func bubbleMove(x, y int, above bool) { C.bubble_move(C.int(x), C.int(y), C.int(b2i(above))) }

func bubbleShow() { bubbleVisible.Store(true); C.bubble_show() }
func bubbleHide() { bubbleVisible.Store(false); C.bubble_hide() }

func openAccessibilitySettings() { C.open_accessibility_settings() }

// workAreas 返回各屏去掉菜单栏和 Dock 后的区域（AX 坐标）。
func workAreas() []Rect {
	var buf [16]C.ScreenRect
	n := int(C.screens_work_areas(&buf[0], C.int(len(buf))))
	out := make([]Rect, 0, n)
	for i := 0; i < n; i++ {
		r := buf[i]
		out = append(out, Rect{X: float64(r.x), Y: float64(r.y), W: float64(r.w), H: float64(r.h)})
	}
	return out
}
