package main

// Windows 版的「读焦点输入框 / 替换文字 / 剪贴板」，对应 ax_darwin.m。
// 坐标：Windows 给的是物理像素，这里统一除以缩放比例换成逻辑像素（和气泡尺寸、place.go 的单位一致）。

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

// Windows 不需要单独授权就能读别的程序（以管理员身份运行的程序除外）。
func axTrusted() bool { return true }
func axRequestTrust() {}

var ownPid = os.Getpid()

func toLogical(r rect) Rect {
	s := uiScale
	return Rect{X: float64(r.Left) / s, Y: float64(r.Top) / s, W: float64(r.Right-r.Left) / s, H: float64(r.Bottom-r.Top) / s}
}

// ── 前台程序 ─────────────────────────────────────────────

func foregroundWindow() uintptr {
	h, _, _ := pGetForegroundWindow.Call()
	return h
}

func windowPid(h uintptr) (pid int, tid uint32) {
	var p uint32
	t, _, _ := pGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&p)))
	return int(p), uint32(t)
}

func windowClass(h uintptr) string {
	var buf [256]uint16
	pGetClassNameW.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:])
}

func windowTitle(h uintptr) string {
	var buf [256]uint16
	pGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:])
}

// 任务栏、托盘溢出区、桌面：点托盘图标时前台会变成它们，不能当成「当前 App」。
var shellClasses = map[string]bool{
	"Shell_TrayWnd": true, "Shell_SecondaryTrayWnd": true, "NotifyIconOverflowWindow": true,
	"TopLevelWindowForOverflowXamlIsland": true, "Progman": true, "WorkerW": true, "#32768": true,
	"Windows.UI.Core.CoreWindow": true, // 开始菜单、通知中心
}

// skipForeground：前台是语泡自己或系统外壳，这一拍当作没有输入框，也不改菜单里的「当前 App」。
func skipForeground(h uintptr) bool {
	if h == 0 {
		return true
	}
	pid, _ := windowPid(h)
	return pid == ownPid || shellClasses[windowClass(h)]
}

type procInfo struct{ name, id string }

var (
	procMu    sync.Mutex
	procCache = map[string]procInfo{}
)

// processInfo 返回程序的显示名（文件说明，比如「微信」「Google Chrome」）和标识（小写的 exe 名，存进启用列表）。
func processInfo(pid int) (name, id string) {
	h, _, _ := pOpenProcess.Call(processQueryLimit, 0, uintptr(pid))
	if h == 0 {
		return "", ""
	}
	defer pCloseHandle.Call(h)
	var buf [1024]uint16
	n := uint32(len(buf))
	if r, _, _ := pQueryFullProcessImageNameW.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r == 0 {
		return "", ""
	}
	path := syscall.UTF16ToString(buf[:n])
	procMu.Lock()
	defer procMu.Unlock()
	if p, ok := procCache[path]; ok {
		return p.name, p.id
	}
	base := filepath.Base(path)
	p := procInfo{name: fileDescription(path), id: strings.ToLower(base)}
	if p.name == "" {
		p.name = strings.TrimSuffix(base, filepath.Ext(base))
	}
	procCache[path] = p
	return p.name, p.id
}

// fileDescription 读 exe 版本信息里的「文件说明」。
func fileDescription(path string) string {
	p := u16(path)
	size, _, _ := pGetFileVersionInfoSizeW.Call(uintptr(unsafe.Pointer(p)), 0)
	if size == 0 {
		return ""
	}
	data := make([]byte, size)
	if r, _, _ := pGetFileVersionInfoW.Call(uintptr(unsafe.Pointer(p)), 0, size, uintptr(unsafe.Pointer(&data[0]))); r == 0 {
		return ""
	}
	var tr unsafe.Pointer
	var trLen uint32
	if r, _, _ := pVerQueryValueW.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(u16(`\VarFileInfo\Translation`))),
		uintptr(unsafe.Pointer(&tr)), uintptr(unsafe.Pointer(&trLen))); r == 0 || trLen < 4 {
		return ""
	}
	langs := unsafe.Slice((*uint16)(tr), trLen/2)
	for i := 0; i+1 < len(langs); i += 2 {
		key := fmt.Sprintf(`\StringFileInfo\%04x%04x\FileDescription`, langs[i], langs[i+1])
		var v *uint16
		var vLen uint32
		if r, _, _ := pVerQueryValueW.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(u16(key))),
			uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&vLen))); r != 0 && vLen > 0 {
			if s := strings.TrimSpace(fromU16(v)); s != "" {
				return s
			}
		}
	}
	return ""
}

// ── 读焦点输入框 ─────────────────────────────────────────

var lastDumped string // 诊断：上次记下的不可编辑元素（只在 UI Automation 线程里用）

const maxRead = 200000 // 最多读这么多 UTF-16 码元
const snippet = 4000   // 长文本只把光标附近这么多交给主循环

// 光标附近一段：前 2000、后 2000。
func clipAround(text []uint16, caret int) (base int, part []uint16) {
	if len(text) <= snippet {
		return 0, text
	}
	base = max(0, min(caret-snippet/2, len(text)-snippet))
	return base, text[base : base+snippet]
}

func readFocused() (Field, bool) {
	fg := foregroundWindow()
	if skipForeground(fg) {
		return Field{Err: -1}, false
	}
	pid, tid := windowPid(fg)
	f := Field{Pid: pid}
	f.App, f.BundleID = processInfo(pid)
	ok := false
	uiaDo(func() { ok = readFocusedUIA(&f, fg, tid) })
	return f, ok
}

func readFocusedUIA(f *Field, fg uintptr, tid uint32) bool {
	el := focusedElement()
	if !el.ok() {
		f.Err = -1
		return false
	}
	defer el.Release()
	if p := intOut(el, elProcessID); p != 0 && p != f.Pid && p != ownPid {
		// UWP 程序的窗口属于 ApplicationFrameHost，焦点元素才是真正的程序
		f.Pid = p
		f.App, f.BundleID = processInfo(p)
	}
	ct := intOut(el, elControlType)
	hwnd := ptrOut(el, elNativeWindowHandle)
	f.Role = fmt.Sprintf("%s/%d", bstrOut(el, elClassName), ct)
	f.Title = bstrOut(el, elName)
	// 焦点落在整个窗口上：多半是没公开无障碍信息的程序（和 macOS 读不到焦点元素一样处理）
	if (ct == ctWindow || ct == ctPane) && (hwnd == fg || hwnd == 0) {
		f.Err = -1
		return false
	}
	f.Secure = intOut(el, elIsPassword) != 0
	if r, ok := elRect(el); ok {
		f.HasRect, f.Box = true, toLogical(r)
	}

	vp := pattern(el, patValue, &iidValuePattern)
	defer vp.Release()
	tp := pattern(el, patText, &iidTextPattern)
	defer tp.Release()
	readOnly := vp.ok() && intOut(vp, vpIsReadOnly) != 0
	switch {
	case vp.ok() && !readOnly:
		f.Editable = true
	case tp.ok() && !vp.ok():
		// 只有文本模式：Word、新版记事本、网页里的 contenteditable（Chromium 报成 Group）。
		// 文字范围报了只读属性就按它（网页正文是只读的）；没报就只认编辑框和非浏览器的文档。
		ro, known := false, false
		if doc := comOut(tp, tpDocumentRange); doc.ok() {
			ro, known = rangeReadOnly(doc)
			doc.Release()
		}
		if known {
			f.Editable = !ro
		} else {
			f.Editable = (ct == ctEdit || ct == ctDocument) && !isBrowserPage(hwnd)
		}
	}
	if !f.Editable && debugFlag.Load() && f.Role != lastDumped {
		lastDumped = f.Role
		log.Printf("[lingo] 诊断 %s 焦点元素不可编辑：\n%s", f.App, dumpElement(el))
	}
	if !f.Editable || f.Secure {
		return true
	}

	var text []uint16
	caret, caretLen := -1, 0
	if tp.ok() {
		if doc := comOut(tp, tpDocumentRange); doc.ok() {
			text = utf16.Encode([]rune(rangeText(doc, maxRead)))
			if s := firstSelection(tp); s.ok() {
				caret = prefixLen(doc, s, epStart)
				caretLen = max(0, prefixLen(doc, s, epEnd)-caret)
				if r, ok := caretRect(s); ok {
					f.HasCaretRect, f.Caret = true, toLogical(r)
				}
				s.Release()
			}
			doc.Release()
		}
	}
	if text == nil && vp.ok() {
		text = utf16.Encode([]rune(bstrOut(vp, vpValue)))
	}
	if caret < 0 && hwnd != 0 && isEditClass(windowClass(hwnd)) {
		// 经典 Edit 控件：EM_GETSEL 跨进程也能用（返回值里放着起止位置）
		r, _, _ := pSendMessageW.Call(hwnd, 0x00B0, 0, 0)
		a, b := int(r&0xffff), int((r>>16)&0xffff)
		if a <= len(text) && b <= len(text) && b >= a {
			caret, caretLen = a, b-a
		}
	}
	if caret < 0 || caret > len(text) {
		caret = len(text) // 光标位置读不到：当作在末尾
	}
	if !f.HasCaretRect {
		if r, ok := guiCaretRect(tid); ok {
			f.HasCaretRect, f.Caret = true, r
		}
	}
	base, part := clipAround(text, caret)
	f.Value = string(utf16.Decode(part))
	f.ValueBase, f.ValueLen = base, len(text)
	f.CaretLoc, f.CaretLen = caret, caretLen
	return true
}

func isEditClass(c string) bool {
	c = strings.ToLower(c)
	return c == "edit" || strings.HasPrefix(c, "richedit") || strings.HasPrefix(c, "windowsforms10.edit")
}

// 浏览器的网页正文也是只有文本模式的 Document，但不能编辑；网页里的输入框会带值模式。
func isBrowserPage(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	c := windowClass(hwnd)
	return c == "Chrome_RenderWidgetHostHWND" || c == "Internet Explorer_Server" || strings.HasPrefix(c, "MozillaWindowClass")
}

// guiCaretRect：Win32 程序的系统光标位置（UI Automation 给不出光标矩形时用）。
func guiCaretRect(tid uint32) (Rect, bool) {
	gi := guiThreadInfo{Size: uint32(unsafe.Sizeof(guiThreadInfo{}))}
	if r, _, _ := pGetGUIThreadInfo.Call(uintptr(tid), uintptr(unsafe.Pointer(&gi))); r == 0 || gi.HwndCaret == 0 {
		return Rect{}, false
	}
	rc := gi.RcCaret
	if rc.Bottom <= rc.Top {
		return Rect{}, false
	}
	p := point{rc.Left, rc.Top}
	pClientToScreen.Call(gi.HwndCaret, uintptr(unsafe.Pointer(&p)))
	return toLogical(rect{p.X, p.Y, p.X + max(1, rc.Right-rc.Left), p.Y + rc.Bottom - rc.Top}), true
}

// ── 划词 ─────────────────────────────────────────────────

func readSelection() (Selection, bool) {
	fg := foregroundWindow()
	if skipForeground(fg) {
		return Selection{Err: -1}, false
	}
	pid, _ := windowPid(fg)
	s := Selection{Pid: pid}
	s.App, s.BundleID = processInfo(pid)
	ok := false
	uiaDo(func() {
		el := focusedElement()
		if !el.ok() {
			s.Err = -1
			return
		}
		defer el.Release()
		s.Role = fmt.Sprintf("%s/%d", bstrOut(el, elClassName), intOut(el, elControlType))
		if intOut(el, elIsPassword) != 0 {
			s.Err = -5
			return
		}
		vp := pattern(el, patValue, &iidValuePattern)
		s.Editable = vp.ok() && intOut(vp, vpIsReadOnly) == 0
		vp.Release()
		tp := pattern(el, patText, &iidTextPattern)
		if !tp.ok() {
			s.Err = -3
			return
		}
		defer tp.Release()
		r := firstSelection(tp)
		if !r.ok() {
			s.Err = -3
			return
		}
		defer r.Release()
		s.Text = rangeText(r, 20000)
		if strings.TrimSpace(s.Text) == "" {
			s.Err = -3
			return
		}
		if rs := rangeRects(r); len(rs) > 0 {
			u := rs[0]
			for _, x := range rs[1:] {
				u.Left, u.Top = min(u.Left, x.Left), min(u.Top, x.Top)
				u.Right, u.Bottom = max(u.Right, x.Right), max(u.Bottom, x.Bottom)
			}
			s.HasRect, s.Rect = true, toLogical(u)
		}
		ok = true
	})
	return s, ok
}

// ── 替换 ─────────────────────────────────────────────────

// axReplace 把焦点输入框里 [loc, loc+n)（UTF-16）换成 text。返回值同 ax_darwin.h：
// 0 直接改值成功；1 选中后粘贴；-1 焦点换了；-2 文字已改动；-3 选不中；-4 状态不明。
func axReplace(pid, loc, n int, expect, text string) int {
	fg := foregroundWindow()
	if skipForeground(fg) {
		return -1
	}
	code := -1
	paste := false
	uiaDo(func() { code, paste = replaceUIA(pid, fg, loc, n, expect, text) })
	if paste {
		pasteText(text, false)
	}
	return code
}

func replaceUIA(pid int, fg uintptr, loc, n int, expect, text string) (int, bool) {
	el := focusedElement()
	if !el.ok() {
		return -1, false
	}
	defer el.Release()
	if p := intOut(el, elProcessID); p != pid {
		return -1, false
	}
	want := utf16.Encode([]rune(expect))
	hwnd := ptrOut(el, elNativeWindowHandle)
	tp := pattern(el, patText, &iidTextPattern)
	defer tp.Release()
	vp := pattern(el, patValue, &iidValuePattern)
	defer vp.Release()

	if tp.ok() {
		doc := comOut(tp, tpDocumentRange)
		if !doc.ok() {
			return -3, false
		}
		defer doc.Release()
		all := utf16.Encode([]rune(rangeText(doc, maxRead)))
		at := locate(all, want, loc)
		if at < 0 {
			return -2, false
		}
		// 经典 Edit / RichEdit：直接按偏移选中，最准
		if hwnd != 0 && isEditClass(windowClass(hwnd)) {
			pSendMessageW.Call(hwnd, 0x00B1, uintptr(at), uintptr(at+len(want))) // EM_SETSEL
			return 1, true
		}
		r := findRange(doc, all, at, want)
		if !r.ok() {
			return -3, false
		}
		defer r.Release()
		if failed(r.call(trSelect)) {
			return -3, false
		}
		// 核对选中的就是要换的那段（Chromium 的选区是异步更新的，等一会儿）
		got := ""
		for i := 0; i < 10; i++ {
			if s := firstSelection(tp); s.ok() {
				got = rangeText(s, len(want)+10)
				s.Release()
			}
			if got == expect {
				return 1, true
			}
			time.Sleep(30 * time.Millisecond)
		}
		log.Printf("[lingo] 替换核对失败：选中 %q，要换 %q", got, expect)
		return -3, false
	}
	if vp.ok() && intOut(vp, vpIsReadOnly) == 0 {
		all := utf16.Encode([]rune(bstrOut(vp, vpValue)))
		at := locate(all, want, loc)
		if at < 0 {
			return -2, false
		}
		if hwnd != 0 && isEditClass(windowClass(hwnd)) {
			pSendMessageW.Call(hwnd, 0x00B1, uintptr(at), uintptr(at+len(want)))
			return 1, true
		}
		// 只有值模式：整段写回（这种控件通常不支持撤销）
		nv := string(utf16.Decode(all[:at])) + text + string(utf16.Decode(all[at+len(want):]))
		b, _, _ := pSysAllocString.Call(uintptr(unsafe.Pointer(u16(nv))))
		defer pSysFreeString.Call(b)
		if failed(vp.call(vpSetValue, b)) {
			return -4, false
		}
		return 0, false
	}
	return -3, false
}

// locate 找 want 在 all 里的位置：先看 loc 处，不对就在前后 200 个码元里找最近的一处。
func locate(all, want []uint16, loc int) int {
	eq := func(at int) bool {
		if at < 0 || at+len(want) > len(all) {
			return false
		}
		for i, c := range want {
			if all[at+i] != c {
				return false
			}
		}
		return true
	}
	if eq(loc) {
		return loc
	}
	for d := 1; d <= 200; d++ {
		if eq(loc - d) {
			return loc - d
		}
		if eq(loc + d) {
			return loc + d
		}
	}
	return -1
}

// findRange 在文档里做出 [at, at+len(want)) 的范围：先按字符数移动端点，读回来不对再用 FindText 从附近找。
func findRange(doc com, all []uint16, at int, want []uint16) com {
	expect := string(utf16.Decode(want))
	r := comOut(doc, trClone)
	if !r.ok() {
		return com{}
	}
	var moved int32
	r.call(trMoveEndpointByRange, epEnd, uintptr(doc.p), epStart) // 收成开头的空范围
	r.call(trMoveEndpointByUnit, epEnd, tuCharacter, int32ToPtr(runeCount(all[:at])), uintptr(unsafe.Pointer(&moved)))
	r.call(trMoveEndpointByRange, epStart, uintptr(r.p), epEnd)
	r.call(trMoveEndpointByUnit, epEnd, tuCharacter, int32ToPtr(runeCount(want)), uintptr(unsafe.Pointer(&moved)))
	if rangeText(r, len(want)+10) == expect {
		return r
	}
	r.Release()

	// 字符数和码元对不上（换行记成一个字等）：从目标前面一点开始找第一处
	from := comOut(doc, trClone)
	if !from.ok() {
		return com{}
	}
	defer from.Release()
	from.call(trMoveEndpointByUnit, epStart, tuCharacter, int32ToPtr(max(0, runeCount(all[:at])-200)), uintptr(unsafe.Pointer(&moved)))
	b, _, _ := pSysAllocString.Call(uintptr(unsafe.Pointer(u16(expect))))
	defer pSysFreeString.Call(b)
	return comOut(from, trFindText, b, 0, 0)
}

func runeCount(a []uint16) int { return len(utf16.Decode(a)) }

// ── 剪贴板和按键 ─────────────────────────────────────────

func openClipboard() bool {
	for i := 0; i < 20; i++ {
		if r, _, _ := pOpenClipboard.Call(0); r != 0 {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func clipboardText() (string, bool) {
	if !openClipboard() {
		return "", false
	}
	defer pCloseClipboard.Call()
	h, _, _ := pGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", false
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		return "", false
	}
	defer pGlobalUnlock.Call(h)
	return fromU16((*uint16)(sysPtr(p))), true // 剪贴板句柄锁定期间有效
}

func setPasteboard(text string) {
	if !openClipboard() {
		return
	}
	defer pCloseClipboard.Call()
	pEmptyClipboard.Call()
	a := u16z(text)
	h, _, _ := pGlobalAlloc.Call(gmemMoveable, uintptr(len(a)*2))
	if h == 0 {
		return
	}
	p, _, _ := pGlobalLock.Call(h)
	copy(unsafe.Slice((*uint16)(sysPtr(p)), len(a)), a)
	pGlobalUnlock.Call(h)
	pSetClipboardData.Call(cfUnicodeText, h)
}

func clipboardSeq() uintptr {
	n, _, _ := pGetClipboardSequenceNumber.Call()
	return n
}

// waitModsUp 等用户松开 Ctrl / Alt / Shift / Win（按快捷键触发时手还在键上），最多 1 秒。
func waitModsUp() {
	for i := 0; i < 50; i++ {
		down := false
		for _, vk := range []uintptr{vkControl, vkMenu, vkShift, vkLWin, vkRWin} {
			if s, _, _ := pGetAsyncKeyState.Call(vk); s&0x8000 != 0 {
				down = true
			}
		}
		if !down {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// sendCombo 模拟按下 mods + key 再松开。
func sendCombo(key uint16, mods ...uint16) {
	var in []input
	for _, m := range mods {
		in = append(in, input{Type: inputKeyboard, Ki: keybdInput{Vk: m}})
	}
	in = append(in, input{Type: inputKeyboard, Ki: keybdInput{Vk: key}},
		input{Type: inputKeyboard, Ki: keybdInput{Vk: key, Flags: keyEventFKeyUp}})
	for i := len(mods) - 1; i >= 0; i-- {
		in = append(in, input{Type: inputKeyboard, Ki: keybdInput{Vk: mods[i], Flags: keyEventFKeyUp}})
	}
	pSendInput.Call(uintptr(len(in)), uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(input{}))
}

// pasteText 把 text 放进剪贴板、按 Ctrl+V（selectAll 时先 Ctrl+A），0.5 秒后恢复原来的文字剪贴板。
func pasteText(text string, selectAll bool) {
	waitModsUp()
	old, had := clipboardText()
	setPasteboard(text)
	if selectAll {
		sendCombo('A', vkControl)
		time.Sleep(50 * time.Millisecond)
	}
	sendCombo('V', vkControl)
	go func() {
		time.Sleep(500 * time.Millisecond)
		if had {
			setPasteboard(old)
		}
	}()
}

// copyKeys 按 Ctrl+C 取文字（selectAll 时先 Ctrl+A，取完按 → 取消全选），恢复原剪贴板。
func copyKeys(selectAll bool) string {
	waitModsUp()
	old, had := clipboardText()
	seq := clipboardSeq()
	if selectAll {
		sendCombo('A', vkControl)
		time.Sleep(50 * time.Millisecond)
	}
	sendCombo('C', vkControl)
	text := ""
	for i := 0; i < 25; i++ {
		time.Sleep(20 * time.Millisecond)
		if clipboardSeq() != seq {
			time.Sleep(20 * time.Millisecond)
			text, _ = clipboardText()
			break
		}
	}
	if selectAll {
		sendCombo(vkRight)
	}
	if had {
		setPasteboard(old)
	}
	return text
}

func copySelection() string         { return copyKeys(false) }
func copyAll() string               { return copyKeys(true) }
func pasteReplaceAll(text string)   { pasteText(text, true) }
func textEndRect() (Rect, bool)     { return Rect{}, false }
func frontWindowRect() (Rect, bool) { return windowRect(foregroundWindow()) }

// windowRect：窗口的可见矩形（去掉 Windows 10/11 的透明阴影边）。
func windowRect(h uintptr) (Rect, bool) {
	if h == 0 {
		return Rect{}, false
	}
	var r rect
	if hr, _, _ := pDwmGetWindowAttribute.Call(h, 9, uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r)); failed(hr) {
		if ok, _, _ := pGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r))); ok == 0 {
			return Rect{}, false
		}
	}
	return toLogical(r), r.Right > r.Left
}

// ── 诊断 ─────────────────────────────────────────────────

func axDump() string {
	s := ""
	uiaDo(func() {
		if el := focusedElement(); el.ok() {
			s = dumpElement(el)
			el.Release()
		}
	})
	return s
}

// dumpElement 列出元素的属性（诊断用，在 UI Automation 线程里调用）。
func dumpElement(el com) string {
	var b strings.Builder
	r, _ := elRect(el)
	hwnd := ptrOut(el, elNativeWindowHandle)
	fmt.Fprintf(&b, "  name=%q class=%q controlType=%d framework=%q pid=%d hwnd=%x(%s) focus=%d focusable=%d password=%d rect=%v\n",
		bstrOut(el, elName), bstrOut(el, elClassName), intOut(el, elControlType), bstrOut(el, elFrameworkID),
		intOut(el, elProcessID), hwnd, windowClass(hwnd), intOut(el, elHasKeyboardFocus), intOut(el, elIsKeyboardFocusable),
		intOut(el, elIsPassword), r)
	if vp := pattern(el, patValue, &iidValuePattern); vp.ok() {
		fmt.Fprintf(&b, "  value=%q readOnly=%d\n", truncRunes(bstrOut(vp, vpValue), 200), intOut(vp, vpIsReadOnly))
		vp.Release()
	}
	if tp := pattern(el, patText, &iidTextPattern); tp.ok() {
		if doc := comOut(tp, tpDocumentRange); doc.ok() {
			fmt.Fprintf(&b, "  text=%q\n", truncRunes(rangeText(doc, 400), 200))
			doc.Release()
		}
		if tp2 := pattern(el, patText2, &iidTextPattern2); tp2.ok() {
			var active int32
			var r unsafe.Pointer
			tp2.call(tp2GetCaret, uintptr(unsafe.Pointer(&active)), uintptr(unsafe.Pointer(&r)))
			if doc := comOut(tp, tpDocumentRange); doc.ok() {
				ro, known := rangeReadOnly(doc)
				fmt.Fprintf(&b, "  readOnlyAttr=%v（known=%v）\n", ro, known)
				doc.Release()
			}
			fmt.Fprintf(&b, "  textPattern2 caretActive=%d\n", active)
			com{r}.Release()
			tp2.Release()
		}
		tp.Release()
	}
	return b.String()
}

func axDumpApp(pid int) string {
	fg := foregroundWindow()
	r, _ := windowRect(fg)
	return fmt.Sprintf("  前台窗口 class=%q title=%q rect=%v\n", windowClass(fg), windowTitle(fg), r) + axDump()
}

// axEnableWeb：Windows 的 UI Automation 不需要（Chromium 收到查询会自己打开无障碍信息）。
func axEnableWeb(int) {}
