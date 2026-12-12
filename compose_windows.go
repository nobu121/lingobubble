package main

// 语泡输入框的 Windows 窗口：置顶的小窗口，里面一个多行 Edit 控件（输入法、撤销都是系统自带的）。
// 和 macOS 不同，Windows 上要占前台才能打字：打开时记下原来的前台窗口，填回 / 关闭时把前台还给它。
// 逻辑（草稿、填回、检查）在 compose.go。
//
//  ┌──────────────────────────────────────────────┐
//  │ 写给 微信                              → 英语  │  ← 顶栏，可拖动
//  │ 正文                                          │
//  │                Enter 填入 · Shift+Enter 换行 · Esc 关闭 │
//  └──────────────────────────────────────────────┘

import (
	"strings"
	"sync/atomic"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	pSetWindowLongPtrW    = user32.NewProc("SetWindowLongPtrW")
	pCallWindowProcW      = user32.NewProc("CallWindowProcW")
	pGetWindowTextLengthW = user32.NewProc("GetWindowTextLengthW")
	pSetWindowTextW       = user32.NewProc("SetWindowTextW")
	pSetFocus             = user32.NewProc("SetFocus")
	pGetCaretPos          = user32.NewProc("GetCaretPos")
	pIsWindow             = user32.NewProc("IsWindow")
	pAttachThreadInput    = user32.NewProc("AttachThreadInput")
	pGetKeyState          = user32.NewProc("GetKeyState")
	pBringWindowToTop     = user32.NewProc("BringWindowToTop")
)

const (
	cmpW      = 520.0 // 逻辑像素
	cmpPad    = 14.0
	cmpTitleH = 30.0
	cmpEditH  = 110.0
	cmpFootH  = 26.0

	emGetSel     = 0x00B0
	emSetSel     = 0x00B1
	emScrollCar  = 0x00B7
	emReplaceSel = 0x00C2
	wmSetFont    = 0x0030
	wmKeyDown    = 0x0100
	wmChar       = 0x0102
	wmActivate   = 0x0006
	wmNcHitTest  = 0x0084
	wsChild      = 0x40000000
	wsVisible    = 0x10000000
	esMultiline  = 0x0004
	esAutoVS     = 0x0040
	esWantReturn = 0x1000
	vkReturn     = 0x0D
	vkEscape     = 0x1B
	htCaption    = 2
	colWarn      = 0xe8590c
)

var composeOpen atomic.Bool

var cmp struct {
	hwnd, edit, oldProc uintptr
	prev                uintptr // 打开前的前台窗口
	title, target       string
	warn                bool
	fEdit, fSmall       uintptr
}

func composeInit() {
	cur, _, _ := pLoadCursorW.Call(0, idcArrow)
	cls := wndClassEx{
		Size: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: syscall.NewCallback(composeProc),
		Instance: hInst, ClassName: u16("LingoBubbleCompose"), Cursor: cur,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&cls)))
	w, h := sc(cmpW), sc(cmpPad+cmpTitleH+cmpEditH+cmpFootH)
	cmp.hwnd, _, _ = pCreateWindowExW.Call(wsExTopmost|wsExToolWindow, uintptr(unsafe.Pointer(cls.ClassName)),
		uintptr(unsafe.Pointer(u16("语泡输入框"))), wsPopup, 0, 0, uintptr(w), uintptr(h), 0, 0, hInst, 0)
	rgn, _, _ := pCreateRoundRectRgn.Call(0, 0, uintptr(w+1), uintptr(h+1), uintptr(sc(20)), uintptr(sc(20)))
	pSetWindowRgn.Call(cmp.hwnd, rgn, 0)
	cmp.edit, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("EDIT"))), 0,
		wsChild|wsVisible|esMultiline|esAutoVS|esWantReturn,
		uintptr(sc(cmpPad)), uintptr(sc(cmpTitleH)), uintptr(w-2*sc(cmpPad)), uintptr(sc(cmpEditH)), cmp.hwnd, 0, hInst, 0)
	cmp.fEdit = mkFont(15, 400, false)
	cmp.fSmall = mkFont(12, 400, false)
	pSendMessageW.Call(cmp.edit, wmSetFont, cmp.fEdit, 0)
	// 换掉 Edit 的窗口过程：Enter 填入、Esc 关闭、Ctrl+A 全选（多行 Edit 本身不认 Ctrl+A）
	cmp.oldProc, _, _ = pSetWindowLongPtrW.Call(cmp.edit, ^uintptr(3) /* GWLP_WNDPROC = -4 */, syscall.NewCallback(composeEditProc))
}

func keyDown(vk uintptr) bool {
	s, _, _ := pGetKeyState.Call(vk)
	return s&0x8000 != 0
}

func composeEditProc(hwnd, m, wp, lp uintptr) uintptr {
	switch uint32(m) {
	case wmKeyDown:
		switch wp {
		case vkReturn:
			if !keyDown(vkShift) {
				composeSubmit()
				return 0
			}
		case vkEscape:
			closeCompose(true)
			return 0
		}
	case wmChar:
		switch wp {
		case '\r':
			if !keyDown(vkShift) {
				return 0 // Enter 已经在按下时处理了，别再插一个换行
			}
		case 27:
			return 0
		case 1: // Ctrl+A
			pSendMessageW.Call(hwnd, emSetSel, 0, ^uintptr(0))
			return 0
		}
	}
	r, _, _ := pCallWindowProcW.Call(cmp.oldProc, hwnd, m, wp, lp)
	return r
}

func composeProc(hwnd, m, wp, lp uintptr) uintptr {
	switch uint32(m) {
	case wmPaint:
		composePaint(hwnd)
		return 0
	case wmNcHitTest:
		// 顶栏可以拖动
		var pt point
		pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		var wr rect
		pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
		if pt.Y-wr.Top < sc(cmpTitleH) {
			return htCaption
		}
	case wmActivate:
		// 点了别处：关掉，草稿留着（不把前台抢回原窗口）
		if wp&0xffff == 0 && composeOpen.Load() {
			cmp.prev = 0
			closeCompose(true)
		} else if wp&0xffff != 0 {
			pSetFocus.Call(cmp.edit)
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, m, wp, lp)
	return r
}

func composePaint(hwnd uintptr) {
	var ps paintStruct
	dc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	defer pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	w, h := sc(cmpW), sc(cmpPad+cmpTitleH+cmpEditH+cmpFootH)
	bg, _, _ := pCreateSolidBrush.Call(rgbColor(colBg))
	pen, _, _ := pCreatePen.Call(0, uintptr(max(1, sc(1))), rgbColor(colBorder))
	ob, _, _ := pSelectObject.Call(dc, bg)
	op, _, _ := pSelectObject.Call(dc, pen)
	pRoundRect.Call(dc, 0, 0, uintptr(w), uintptr(h), uintptr(sc(20)), uintptr(sc(20)))
	pSelectObject.Call(dc, ob)
	pSelectObject.Call(dc, op)
	pDeleteObject.Call(bg)
	pDeleteObject.Call(pen)
	pSetBkMode.Call(dc, transparentBk)
	pad := sc(cmpPad)
	titleCol := uint32(colGrey)
	if cmp.warn {
		titleCol = colWarn
	}
	right := w - pad
	if cmp.target != "" {
		t := "→ " + cmp.target
		tw := textWidth(cmp.fSmall, t)
		drawText(dc, cmp.fSmall, colGrey, t, rect{right - tw, 0, right, sc(cmpTitleH)}, dtSingleLine|dtVCenter)
		right -= tw + sc(12)
	}
	drawText(dc, cmp.fSmall, titleCol, cmp.title, rect{pad, 0, right, sc(cmpTitleH)}, dtSingleLine|dtVCenter|dtEndEllipsis)
	hint := "Enter 填入 · Shift+Enter 换行 · Esc 关闭"
	hw := textWidth(cmp.fSmall, hint)
	drawText(dc, cmp.fSmall, colGrey, hint, rect{w - pad - hw, h - sc(cmpFootH), w - pad, h - sc(4)}, dtSingleLine|dtVCenter)
}

// ── compose.go 用的接口 ──────────────────────────────────

func nativeComposeIsOpen() bool { return composeOpen.Load() }

func nativeComposeOpen(x, y float64, prefill, title string, pid int, targetLabel string) {
	prev := foregroundWindow()
	onUISync(func() {
		cmp.prev, cmp.title, cmp.target, cmp.warn = prev, title, targetLabel, false
		// 草稿里的换行统一成 Edit 控件要的 \r\n
		text := strings.ReplaceAll(strings.ReplaceAll(prefill, "\r\n", "\n"), "\n", "\r\n")
		pSetWindowTextW.Call(cmp.edit, uintptr(unsafe.Pointer(u16(text))))
		n := len(utf16.Encode([]rune(text)))
		pSendMessageW.Call(cmp.edit, emSetSel, uintptr(n), uintptr(n))

		// 顶边贴在锚点上方一点，裁进锚点所在屏幕
		w, h := cmpW, cmpPad+cmpTitleH+cmpEditH+cmpFootH
		left, top := x-24, y-cmpTitleH-12
		if wa, ok := screenFor(workAreas(), x, y); ok {
			left = clamp(left, wa.X+8, wa.X+wa.W-w-8)
			top = clamp(top, wa.Y+8, wa.Y+wa.H-h-8)
		}
		pSetWindowPos.Call(cmp.hwnd, hwndTopmost, uintptr(sc(left)), uintptr(sc(top)), 0, 0, swpNoSize|swpShowWindow)
		composeOpen.Store(true)
		pInvalidateRect.Call(cmp.hwnd, 0, 1)
		takeForeground(cmp.hwnd)
		pSetFocus.Call(cmp.edit)
	})
}

// takeForeground：把窗口切到前台。刚收到快捷键时系统通常允许；不允许时临时挂到前台线程的输入队列上再切。
func takeForeground(h uintptr) {
	pSetForegroundWindow.Call(h)
	if foregroundWindow() == h {
		return
	}
	_, fgTid := windowPid(foregroundWindow())
	me := currentThreadID()
	pAttachThreadInput.Call(uintptr(fgTid), uintptr(me), 1)
	pBringWindowToTop.Call(h)
	pSetForegroundWindow.Call(h)
	pAttachThreadInput.Call(uintptr(fgTid), uintptr(me), 0)
}

func nativeComposeClose() {
	onUISync(func() {
		if !composeOpen.Swap(false) {
			return
		}
		prev := cmp.prev
		cmp.prev = 0
		pShowWindow.Call(cmp.hwnd, swHide)
		// 把前台还给原来的窗口（填回时要粘贴到它的输入框里）
		if prev != 0 {
			if ok, _, _ := pIsWindow.Call(prev); ok != 0 {
				pSetForegroundWindow.Call(prev)
			}
		}
	})
}

func nativeComposeSetTitle(title string, warn bool) {
	onUI(func() {
		cmp.title, cmp.warn = title, warn
		pInvalidateRect.Call(cmp.hwnd, 0, 1)
	})
}

func editText() string {
	n, _, _ := pGetWindowTextLengthW.Call(cmp.edit)
	buf := make([]uint16, n+1)
	pGetWindowTextW.Call(cmp.edit, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func nativeComposeSnapshot() (text string, caret int, box, caretRect Rect, ok bool) {
	if !composeOpen.Load() {
		return "", 0, Rect{}, Rect{}, false
	}
	onUISync(func() {
		text = editText()
		var a, b uint32
		pSendMessageW.Call(cmp.edit, emGetSel, uintptr(unsafe.Pointer(&a)), uintptr(unsafe.Pointer(&b)))
		caret = int(b)
		// 输入框矩形按整个窗口算：气泡在窗口上方，不挡顶栏
		var wr rect
		pGetWindowRect.Call(cmp.hwnd, uintptr(unsafe.Pointer(&wr)))
		box = toLogical(wr)
		var p point
		pGetCaretPos.Call(uintptr(unsafe.Pointer(&p)))
		pClientToScreen.Call(cmp.edit, uintptr(unsafe.Pointer(&p)))
		caretRect = toLogical(rect{p.X, p.Y, p.X + 1, p.Y + sc(20)})
		ok = true
	})
	return
}

func nativeComposeReplace(loc, n int, expect, text string) bool {
	done := false
	onUISync(func() {
		all := utf16.Encode([]rune(editText()))
		want := utf16.Encode([]rune(expect))
		if loc < 0 || loc+len(want) > len(all) || string(utf16.Decode(all[loc:loc+len(want)])) != expect {
			return
		}
		pSendMessageW.Call(cmp.edit, emSetSel, uintptr(loc), uintptr(loc+len(want)))
		pSendMessageW.Call(cmp.edit, emReplaceSel, 1, uintptr(unsafe.Pointer(u16(text)))) // 1 = 可撤销
		pSendMessageW.Call(cmp.edit, emScrollCar, 0, 0)
		done = true
	})
	return done
}

// composeTargetField：填回的目标是按 ⌃⌥W 时读到的原输入框（现在前台是语泡输入框自己）。
func composeTargetField() (Field, bool) {
	composeMu.Lock()
	defer composeMu.Unlock()
	return composeOrig, composeOrigOK
}

func pasteOnly(text string) { pasteText(text, false) }
