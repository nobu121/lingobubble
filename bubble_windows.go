package main

// Windows 版气泡：置顶、不抢焦点的分层窗口，用 GDI 画胶囊。对应 bubble_darwin.m 的气泡部分。
//
// 主循环给的位置是 560×220 透明面板的左上角（和 macOS 一样，胶囊在面板里贴顶或贴底），
// 这里的窗口只有胶囊那么大：按面板位置和 above 换算出窗口位置。

import (
	"math"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

const (
	colText   = 0x1d1d1f
	colGrey   = 0x8e8e93
	colOrange = 0xff9500
	colGreen  = 0x34c759
	colBorder = 0xd8d8dc
	colBg     = 0xffffff
)

var bub struct {
	hwnd uintptr

	// 内容
	text, hint string
	issues     [][3]string
	dot        int
	dim        bool
	loading    bool
	wrap       int
	opacity    float64

	// 位置：面板左上角（逻辑像素）
	px, py  int
	above   bool
	visible bool

	// 排版结果（物理像素）
	w, h  int
	pills []rect // 0 = 主胶囊，之后是纠错
	multi bool
	phase int // 加载动画

	drag struct {
		down, moving bool
		sx, sy       int32 // 按下时的鼠标位置
		wx, wy       int32 // 按下时的窗口位置
	}

	fMain, fHint, fIssue, fIssueBold, fIssueStrike, fReason, fMark uintptr
	measureDC                                                      uintptr
}

func sc(v float64) int32 { return int32(math.Round(v * uiScale)) }

func mkFont(size float64, weight int, strike bool) uintptr {
	f, _, _ := pCreateFontW.Call(uintptr(int32ToPtr(-int(sc(size)))), 0, 0, 0, uintptr(weight), 0, 0, uintptr(b2i(strike)),
		1 /*DEFAULT_CHARSET*/, 0, 0, 5 /*CLEARTYPE_QUALITY*/, 0, uintptr(unsafe.Pointer(u16("Microsoft YaHei UI"))))
	return f
}

func bubbleInit() {
	cur, _, _ := pLoadCursorW.Call(0, idcHand)
	cls := wndClassEx{
		Size: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: syscall.NewCallback(bubbleProc),
		Instance: hInst, ClassName: u16("LingoBubbleBubble"), Cursor: cur,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&cls)))
	bub.hwnd, _, _ = pCreateWindowExW.Call(wsExLayered|wsExTopmost|wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(cls.ClassName)), 0, wsPopup, 0, 0, 10, 10, 0, 0, hInst, 0)
	bub.opacity, bub.wrap = 0.95, 1
	pSetLayeredWindowAttributes.Call(bub.hwnd, 0, uintptr(255*bub.opacity), lwaAlpha)
	bub.fMain = mkFont(14, 400, false)
	bub.fHint = mkFont(12, 400, false)
	bub.fIssue = mkFont(12.5, 400, false)
	bub.fIssueBold = mkFont(12.5, 600, false)
	bub.fIssueStrike = mkFont(12.5, 400, true)
	bub.fReason = mkFont(11.5, 400, false)
	bub.fMark = mkFont(13, 700, false)
	screen, _, _ := pGetDC.Call(0)
	bub.measureDC, _, _ = pCreateCompatibleDC.Call(screen)
	pReleaseDC.Call(0, screen)
}

// ── 主循环调用的接口（任意线程） ─────────────────────────

func bubbleSet(text, issues, hint string, dot int, dim, loading bool) {
	var is [][3]string
	if issues != "" {
		for _, line := range strings.Split(issues, "\n") {
			f := strings.SplitN(line, "\t", 3)
			if len(f) == 1 {
				f = []string{"", "", "", f[0]}[1:] // 只有一段：普通灰字（划词翻译单词时的释义），放在第三格、前两格空
			}
			for len(f) < 3 {
				f = append(f, "")
			}
			is = append(is, [3]string{f[0], f[1], f[2]})
		}
	}
	onUI(func() {
		bub.text, bub.issues, bub.hint, bub.dot, bub.dim, bub.loading = text, is, hint, dot, dim, loading
		bubbleLayout()
	})
}

func bubbleSetWrap(lines int) {
	onUI(func() { bub.wrap = max(1, lines); bubbleLayout() })
}

func bubbleMove(x, y int, above bool) {
	onUI(func() { bub.px, bub.py, bub.above = x, y, above; bubblePlace() })
}

func bubbleShow() {
	bubbleVisible.Store(true)
	onUI(func() {
		bub.visible = true
		bubblePlace()
		pShowWindow.Call(bub.hwnd, swShowNoActivate)
		bubbleTimer()
	})
}

func bubbleHide() {
	bubbleVisible.Store(false)
	onUI(func() {
		bub.visible = false
		bub.drag.down, bub.drag.moving = false, false
		pShowWindow.Call(bub.hwnd, swHide)
		bubbleTimer()
	})
}

func setOpacity(v float64) {
	onUI(func() {
		bub.opacity = v
		menuState.opacity = v
		pSetLayeredWindowAttributes.Call(bub.hwnd, 0, uintptr(math.Round(255*clamp(v, 0.3, 1))), lwaAlpha)
	})
}

// ── 排版 ─────────────────────────────────────────────────

func textWidth(font uintptr, s string) int32 {
	if s == "" {
		return 0
	}
	pSelectObject.Call(bub.measureDC, font)
	a := utf16.Encode([]rune(s))
	var sz struct{ CX, CY int32 }
	pGetTextExtentPoint32W.Call(bub.measureDC, uintptr(unsafe.Pointer(&a[0])), uintptr(len(a)), uintptr(unsafe.Pointer(&sz)))
	return sz.CX
}

// textHeight：按宽度 w 折行后的高度。
func textHeight(font uintptr, s string, w int32) int32 {
	pSelectObject.Call(bub.measureDC, font)
	r := rect{0, 0, w, 0}
	a := u16z(s)
	pDrawTextW.Call(bub.measureDC, uintptr(unsafe.Pointer(&a[0])), ^uintptr(0), uintptr(unsafe.Pointer(&r)),
		dtCalcRect|dtWordBreak|dtNoPrefix|dtEditControl)
	return r.Bottom
}

// 主胶囊：左右内边距、状态灯直径和它后面的间距、提示前的间距
func padX() int32    { return sc(14) }
func dotD() int32    { return sc(8) }
func dotGap() int32  { return sc(8) }
func hintGap() int32 { return sc(12) }

func maxPillW() int32 { return sc(bubbleW - 2*panelMargin) }

func bubbleLayout() {
	maxW := maxPillW()
	lead := padX() + dotD() + dotGap()
	var mainW, mainH int32
	bub.multi = false
	switch {
	case bub.loading:
		mainW, mainH = lead+sc(30)+padX(), sc(mainPillH)
	case bub.wrap > 1:
		inner := maxW - lead - padX()
		tw := textWidth(bub.fMain, bub.text)
		if tw <= inner && !strings.Contains(bub.text, "\n") {
			mainW = lead + tw + padX()
			if bub.hint != "" {
				mainW += hintGap() + textWidth(bub.fHint, bub.hint)
			}
			mainW, mainH = min(mainW, maxW), sc(mainPillH)
			break
		}
		bub.multi = true
		th := min(textHeight(bub.fMain, bub.text, inner), sc(12*20))
		mainW, mainH = maxW, th+sc(14)
		if bub.hint != "" {
			mainH += sc(18)
		}
	default:
		mainW = lead + textWidth(bub.fMain, bub.text) + padX()
		if bub.hint != "" {
			mainW += hintGap() + textWidth(bub.fHint, bub.hint)
		}
		mainW, mainH = min(mainW, maxW), sc(mainPillH)
	}
	bub.pills = []rect{{0, 0, mainW, mainH}}
	w, y := mainW, mainH
	for _, is := range bub.issues {
		iw := sc(12) + textWidth(bub.fIssueStrike, is[0]) + textWidth(bub.fIssue, "  →  ") + textWidth(bub.fIssueBold, is[1]) + sc(12)
		if plainRow(is) {
			iw = sc(24) + textWidth(bub.fIssue, is[2])
		} else if is[2] != "" {
			iw += textWidth(bub.fReason, "   "+is[2])
		}
		iw = min(iw, maxW)
		y += sc(pillGap)
		bub.pills = append(bub.pills, rect{0, y, iw, y + sc(issuePillH)})
		y += sc(issuePillH)
		w = max(w, iw)
	}
	bub.w, bub.h = int(w), int(y)

	// 窗口形状：几个圆角胶囊拼起来
	rgn, _, _ := pCreateRectRgn.Call(0, 0, 0, 0)
	for i, p := range bub.pills {
		rad := p.Bottom - p.Top
		if i == 0 && bub.multi {
			rad = sc(28)
		}
		r, _, _ := pCreateRoundRectRgn.Call(uintptr(p.Left), uintptr(p.Top), uintptr(p.Right+1), uintptr(p.Bottom+1), uintptr(rad), uintptr(rad))
		pCombineRgn.Call(rgn, rgn, r, rgnOr)
		pDeleteObject.Call(r)
	}
	pSetWindowRgn.Call(bub.hwnd, rgn, 1) // 区域归系统管，不用再删
	bubblePlace()
	pInvalidateRect.Call(bub.hwnd, 0, 0)
	bubbleTimer()
}

// bubblePlace 按面板位置摆窗口：above 时胶囊贴面板底边，否则贴顶边。
func bubblePlace() {
	x := sc(float64(bub.px) + panelMargin)
	y := sc(float64(bub.py) + panelMargin)
	if bub.above {
		y = sc(float64(bub.py)+bubbleH-panelMargin) - int32(bub.h)
	}
	pSetWindowPos.Call(bub.hwnd, hwndTopmost, uintptr(x), uintptr(y), uintptr(bub.w), uintptr(bub.h), swpNoActivate)
}

// 加载中（三个跳动的点）时开定时器重画。
func bubbleTimer() {
	if bub.visible && bub.loading {
		pSetTimer.Call(bub.hwnd, 1, 300, 0)
	} else {
		pKillTimer.Call(bub.hwnd, 1)
	}
}

// ── 绘制 ─────────────────────────────────────────────────

func bubbleProc(hwnd, m, wp, lp uintptr) uintptr {
	switch uint32(m) {
	case wmPaint:
		bubblePaint(hwnd)
		return 0
	case wmMouseActivate:
		return maNoActivate // 点气泡不抢输入框的焦点
	case wmTimer:
		bub.phase++
		pInvalidateRect.Call(hwnd, 0, 0)
		return 0
	case wmLButtonDown:
		var pt point
		pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		var wr rect
		pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
		bub.drag.down, bub.drag.moving = true, false
		bub.drag.sx, bub.drag.sy, bub.drag.wx, bub.drag.wy = pt.X, pt.Y, wr.Left, wr.Top
		pSetCapture.Call(hwnd)
		return 0
	case wmMouseMove:
		if !bub.drag.down {
			return 0
		}
		var pt point
		pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		dx, dy := pt.X-bub.drag.sx, pt.Y-bub.drag.sy
		if !bub.drag.moving && dx*dx+dy*dy > sc(4)*sc(4) {
			bub.drag.moving = true
		}
		if bub.drag.moving {
			pSetWindowPos.Call(hwnd, hwndTopmost, uintptr(bub.drag.wx+dx), uintptr(bub.drag.wy+dy), 0, 0, swpNoActivate|swpNoSize)
		}
		return 0
	case wmLButtonUp:
		if !bub.drag.down {
			return 0
		}
		bub.drag.down = false
		pReleaseCapture.Call()
		if bub.drag.moving {
			bub.drag.moving = false
			bubbleDragged(hwnd)
			return 0
		}
		x, y := int32(loword(lp)), int32(hiword(lp))
		for i, p := range bub.pills {
			if x >= p.Left && x < p.Right && y >= p.Top && y < p.Bottom {
				onAdopt(i) // 0 = 主胶囊（整句），1… = 第几条纠错
				break
			}
		}
		return 0
	case wmCaptureChange:
		bub.drag.down, bub.drag.moving = false, false
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, m, wp, lp)
	return r
}

// bubbleDragged：拖完后换算回面板左上角，记住这个 App 的气泡位置。
func bubbleDragged(hwnd uintptr) {
	var wr rect
	pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
	x := float64(wr.Left)/uiScale - panelMargin
	y := float64(wr.Top)/uiScale - panelMargin
	if bub.above {
		y = float64(wr.Top+int32(bub.h))/uiScale + panelMargin - bubbleH
	}
	bub.px, bub.py = int(math.Round(x)), int(math.Round(y))
	onBubbleDragged(bub.px, bub.py)
}

func bubblePaint(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	defer pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	w, h := int32(bub.w), int32(bub.h)
	if w <= 0 || h <= 0 {
		return
	}
	// 先画在内存里再贴上去，免得闪
	mdc, _, _ := pCreateCompatibleDC.Call(hdc)
	bmp, _, _ := pCreateCompatibleBmp.Call(hdc, uintptr(w), uintptr(h))
	old, _, _ := pSelectObject.Call(mdc, bmp)
	defer func() {
		pSelectObject.Call(mdc, old)
		pDeleteObject.Call(bmp)
		pDeleteDC.Call(mdc)
	}()
	bg, _, _ := pCreateSolidBrush.Call(rgbColor(colBg))
	full := rect{0, 0, w, h}
	pFillRect.Call(mdc, uintptr(unsafe.Pointer(&full)), bg)
	pen, _, _ := pCreatePen.Call(0, uintptr(max(1, sc(1))), rgbColor(colBorder))
	oldPen, _, _ := pSelectObject.Call(mdc, pen)
	oldBrush, _, _ := pSelectObject.Call(mdc, bg)
	for i, p := range bub.pills {
		rad := p.Bottom - p.Top
		if i == 0 && bub.multi {
			rad = sc(28)
		}
		pRoundRect.Call(mdc, uintptr(p.Left), uintptr(p.Top), uintptr(p.Right), uintptr(p.Bottom), uintptr(rad), uintptr(rad))
	}
	pSelectObject.Call(mdc, oldPen)
	pSelectObject.Call(mdc, oldBrush)
	pDeleteObject.Call(pen)
	pDeleteObject.Call(bg)
	pSetBkMode.Call(mdc, transparentBk)

	paintMain(mdc, bub.pills[0])
	for i, is := range bub.issues {
		if i+1 < len(bub.pills) {
			paintIssue(mdc, bub.pills[i+1], is)
		}
	}
	pBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), mdc, 0, 0, 0x00CC0020) // SRCCOPY
}

func fillCircle(dc uintptr, cx, cy, d int32, color uint32) {
	br, _, _ := pCreateSolidBrush.Call(rgbColor(color))
	pen, _, _ := pCreatePen.Call(0, 1, rgbColor(color))
	ob, _, _ := pSelectObject.Call(dc, br)
	op, _, _ := pSelectObject.Call(dc, pen)
	pEllipse.Call(dc, uintptr(cx-d/2), uintptr(cy-d/2), uintptr(cx-d/2+d), uintptr(cy-d/2+d))
	pSelectObject.Call(dc, ob)
	pSelectObject.Call(dc, op)
	pDeleteObject.Call(br)
	pDeleteObject.Call(pen)
}

func drawText(dc, font uintptr, color uint32, s string, r rect, flags uintptr) {
	if s == "" {
		return
	}
	pSelectObject.Call(dc, font)
	pSetTextColor.Call(dc, rgbColor(color))
	a := u16z(s)
	pDrawTextW.Call(dc, uintptr(unsafe.Pointer(&a[0])), ^uintptr(0), uintptr(unsafe.Pointer(&r)), flags|dtNoPrefix)
}

func paintMain(dc uintptr, p rect) {
	lineMid := p.Top + sc(mainPillH)/2
	if bub.multi {
		lineMid = p.Top + sc(7) + sc(10)
	}
	x := p.Left + padX()
	switch bub.dot {
	case dotPraise:
		drawText(dc, bub.fMark, colGreen, "✓", rect{x - sc(2), lineMid - sc(10), x + dotD() + sc(4), lineMid + sc(10)}, dtSingleLine|dtVCenter)
	default:
		c := uint32(colGrey)
		switch bub.dot {
		case dotWait:
			c = colOrange
		case dotReady:
			c = colGreen
		}
		fillCircle(dc, x+dotD()/2, lineMid, dotD(), c)
	}
	x += dotD() + dotGap()
	textCol := uint32(colText)
	if bub.dim {
		textCol = colGrey
	}
	if bub.loading {
		for i := int32(0); i < 3; i++ {
			c := uint32(0xc7c7cc)
			if int32(bub.phase%3) == i {
				c = colGrey
			}
			fillCircle(dc, x+sc(4)+i*sc(10), lineMid, sc(5), c)
		}
		return
	}
	right := p.Right - padX()
	if bub.multi {
		tr := rect{x, p.Top + sc(7), right, p.Bottom - sc(7)}
		if bub.hint != "" {
			tr.Bottom -= sc(18)
			drawText(dc, bub.fHint, colGrey, bub.hint, rect{x, tr.Bottom, right, p.Bottom - sc(5)}, dtSingleLine|dtVCenter)
		}
		drawText(dc, bub.fMain, textCol, bub.text, tr, dtWordBreak|dtEditControl|dtEndEllipsis)
		return
	}
	if bub.hint != "" {
		hw := textWidth(bub.fHint, bub.hint)
		drawText(dc, bub.fHint, colGrey, bub.hint, rect{right - hw, p.Top, right, p.Bottom}, dtSingleLine|dtVCenter)
		right -= hw + hintGap()
	}
	drawText(dc, bub.fMain, textCol, bub.text, rect{x, p.Top, right, p.Bottom}, dtSingleLine|dtVCenter|dtEndEllipsis)
}

// plainRow：只有一段文字的行（没有原文和建议），画成普通灰字。
func plainRow(is [3]string) bool { return is[0] == "" && is[1] == "" }

// paintIssue：原文（灰、删除线）→ 建议（加粗）  原因（灰），放不下时末尾省略。
func paintIssue(dc uintptr, p rect, is [3]string) {
	x, right := p.Left+sc(12), p.Right-sc(12)
	if plainRow(is) {
		drawText(dc, bub.fIssue, colGrey, is[2], rect{x, p.Top, right, p.Bottom}, dtSingleLine|dtVCenter|dtEndEllipsis)
		return
	}
	segs := []struct {
		font  uintptr
		color uint32
		s     string
	}{
		{bub.fIssueStrike, colGrey, is[0]},
		{bub.fIssue, colOrange, "  →  "},
		{bub.fIssueBold, colText, is[1]},
	}
	if is[2] != "" {
		segs = append(segs, struct {
			font  uintptr
			color uint32
			s     string
		}{bub.fReason, colGrey, "   " + is[2]})
	}
	for _, s := range segs {
		if x >= right {
			break
		}
		w := textWidth(s.font, s.s)
		drawText(dc, s.font, s.color, s.s, rect{x, p.Top, right, p.Bottom}, dtSingleLine|dtVCenter|dtEndEllipsis)
		x += w
	}
}
