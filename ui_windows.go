package main

// Windows 版界面外壳：消息循环、托盘图标和菜单、全局快捷键，对应 bubble_darwin.m 的菜单栏部分。
// 窗口和菜单只在主线程（main 包 init 里锁住的线程）上动；别的协程经 onUI / onUISync 切过来。

import (
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	wmCall = wmApp + 1 // 执行排队的函数
	wmTray = wmApp + 2 // 托盘图标的鼠标消息
)

var (
	uiScale  = 1.0 // 物理像素 / 逻辑像素
	uiThread uint32
	msgHwnd  uintptr
	hInst    uintptr

	callMu sync.Mutex
	calls  []func()

	taskbarCreated uintptr
)

// onUI 把 f 放到主线程执行（不等）；已经在主线程就直接执行。
func onUI(f func()) {
	if currentThreadID() == uiThread {
		f()
		return
	}
	callMu.Lock()
	calls = append(calls, f)
	callMu.Unlock()
	pPostMessageW.Call(msgHwnd, wmCall, 0, 0)
}

// onUISync 同 onUI，但等 f 执行完。
func onUISync(f func()) {
	if currentThreadID() == uiThread {
		f()
		return
	}
	done := make(chan struct{})
	onUI(func() { defer close(done); f() })
	<-done
}

func runCalls() {
	callMu.Lock()
	q := calls
	calls = nil
	callMu.Unlock()
	for _, f := range q {
		f()
	}
}

// ── 启动 ─────────────────────────────────────────────────

func appInit() {
	setupLog()
	// 按每个显示器的缩放比例拿物理像素坐标（UI Automation 给的也是物理像素）
	if pSetProcessDpiAwarenessCtx.Find() == nil {
		pSetProcessDpiAwarenessCtx.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4
	} else {
		pSetProcessDPIAware.Call()
	}
	if pGetDpiForSystem.Find() == nil {
		if dpi, _, _ := pGetDpiForSystem.Call(); dpi > 0 {
			uiScale = float64(dpi) / 96
		}
	}
	// 只开一个：已经在运行就退出
	if h, _, err := pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(u16(`Local\LingoBubble`)))); h != 0 && err == syscall.Errno(183) {
		log.Println("[lingo] 已经在运行，退出")
		os.Exit(0)
	}
	uiThread = currentThreadID()
	hInst, _, _ = pGetModuleHandleW.Call(0)
	taskbarCreated, _, _ = pRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(u16("TaskbarCreated"))))

	cls := wndClassEx{
		Size: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: syscall.NewCallback(msgProc),
		Instance: hInst, ClassName: u16("LingoBubbleMsg"),
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&cls)))
	msgHwnd, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls.ClassName)), uintptr(unsafe.Pointer(u16("语泡"))),
		wsPopup, 0, 0, 0, 0, 0, 0, hInst, 0)
	bubbleInit()
	composeInit()
	trayAdd()
	uiaStart()
	if err := <-uiaReady; err != nil {
		log.Println("[lingo]", err)
		warn("uia", "读不了输入框（UI Automation 不可用）")
	}
}

func appRun() {
	var m msg
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// setupLog：日志写到 %LOCALAPPDATA%\LingoBubble\LingoBubble.log，每次启动清空；崩溃信息也写进去。
func setupLog() {
	dir := os.Getenv("LOCALAPPDATA")
	if dir == "" {
		dir = filepath.Dir(configPath())
	}
	dir = filepath.Join(dir, "LingoBubble")
	_ = os.MkdirAll(dir, 0o700)
	f, err := os.Create(filepath.Join(dir, "LingoBubble.log"))
	if err != nil {
		return
	}
	log.SetOutput(io.MultiWriter(f, os.Stderr))
	os.Stderr = f
	kernel32.NewProc("SetStdHandle").Call(uintptr(uint32(0xFFFFFFF4)), f.Fd()) // STD_ERROR_HANDLE：panic 也记下来
}

func logFilePath() string { return logPath() }

func logPath() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "LingoBubble", "LingoBubble.log")
}

func msgProc(hwnd, m, wp, lp uintptr) uintptr {
	switch uint32(m) {
	case wmCall:
		runCalls()
		return 0
	case wmHotkey:
		onHotKey(int(wp))
		return 0
	case wmTray:
		switch uint32(lp & 0xffff) {
		case wmLButtonUp, wmRButtonUp:
			showMenu()
		}
		return 0
	}
	if taskbarCreated != 0 && m == taskbarCreated {
		trayAdd() // 资源管理器重启后托盘图标要重新加
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, m, wp, lp)
	return r
}

// ── 托盘图标 ─────────────────────────────────────────────

var tray struct {
	icons map[string]uintptr
	cur   string
}

func trayData() notifyIconData {
	return notifyIconData{Size: uint32(unsafe.Sizeof(notifyIconData{})), Hwnd: msgHwnd, ID: 1}
}

func trayAdd() {
	nid := trayData()
	nid.Flags = nifMessage | nifIcon | nifTip
	nid.CallbackMessage = wmTray
	nid.Icon = trayIcon(trayState())
	copyU16(nid.Tip[:], trayTip())
	pShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
}

func trayRefresh() {
	nid := trayData()
	nid.Flags = nifIcon | nifTip
	nid.Icon = trayIcon(trayState())
	copyU16(nid.Tip[:], trayTip())
	pShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func trayRemove() {
	nid := trayData()
	pShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

// 图标颜色：正常绿、有提示橙、暂停灰（和气泡里的状态灯一样）。
func trayState() string {
	switch {
	case menuState.warning != "":
		return "warn"
	case paused.Load():
		return "paused"
	}
	return "ok"
}

func trayTip() string {
	t := "语泡 " + appVersion
	switch {
	case menuState.warning != "":
		t += "\n" + menuState.warning
	case paused.Load():
		t += "（已暂停）"
	case menuState.curApp != "" && menuState.curEnabled:
		t += "\n已在「" + menuState.curApp + "」启用"
	}
	return t
}

func trayIcon(state string) uintptr {
	if tray.icons == nil {
		tray.icons = map[string]uintptr{}
	}
	if h, ok := tray.icons[state]; ok {
		return h
	}
	c := uint32(0x34c759)
	switch state {
	case "warn":
		c = 0xff9500
	case "paused":
		c = 0x8e8e93
	}
	h := makeDotIcon(int(math.Round(16*uiScale)), c)
	tray.icons[state] = h
	return h
}

// makeDotIcon 画托盘图标：带光环的圆点（assets/mark.svg），4 倍超采样抗锯齿。
func makeDotIcon(size int, color uint32) uintptr {
	bih := bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: int32(size), Height: -int32(size), Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	hbm, _, _ := pCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&bih)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hbm == 0 {
		return 0
	}
	px := unsafe.Slice((*uint32)(bits), size*size)
	k := float64(size) / 16
	const ss = 4
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			a := 0.0
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					fx := (float64(x) + (float64(sx)+0.5)/ss) / k
					fy := (float64(y) + (float64(sy)+0.5)/ss) / k
					d := math.Hypot(fx-8, fy-8)
					switch {
					case d <= 3.6:
						a += 1
					case math.Abs(d-6.2) <= 0.8:
						a += 0.45
					}
				}
			}
			a /= ss * ss
			al := uint32(math.Round(a * 255))
			// 32 位图标的颜色要按 alpha 预乘
			r := (color >> 16 & 0xff) * al / 255
			g := (color >> 8 & 0xff) * al / 255
			b := (color & 0xff) * al / 255
			px[y*size+x] = al<<24 | r<<16 | g<<8 | b
		}
	}
	mask, _, _ := pCreateBitmap.Call(uintptr(size), uintptr(size), 1, 1, 0)
	ii := iconInfo{FIcon: 1, HbmMask: mask, HbmColor: hbm}
	h, _, _ := pCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	pDeleteObject.Call(hbm)
	pDeleteObject.Call(mask)
	return h
}

// statusItemRect 返回托盘图标的矩形（图标收在溢出区里时读不到）。
func statusItemRect() (Rect, bool) {
	var r rect
	var ok bool
	onUISync(func() {
		id := notifyIconIdentifier{Size: uint32(unsafe.Sizeof(notifyIconIdentifier{})), Hwnd: msgHwnd, ID: 1}
		hr, _, _ := pShellNotifyIconGetRect.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&r)))
		ok = !failed(hr) && r.Right > r.Left
	})
	if !ok {
		return Rect{}, false
	}
	return toLogical(r), true
}

// ── 菜单 ─────────────────────────────────────────────────

// menuState 只在主线程读写（各 set* 函数经 onUI 过来）。菜单每次打开时按它现建。
var menuState struct {
	warning                 string
	curApp                  string
	curEnabled, curReadable bool
	targetLabel             string
	targets                 []string
	curTarget               int
	providers               []string
	models                  [][]string
	curP, curM              int
	opacity                 float64
	usageToday, usageMonth  string
	updateTitle             string
	updateEnabled           bool
	toggleKey, cycleKey     string
	showReset               bool
}

func setWarning(tip string) {
	onUI(func() { menuState.warning = tip; trayRefresh() })
}

func setCurrentApp(name string, enabled, readable bool) {
	onUI(func() {
		menuState.curApp, menuState.curEnabled, menuState.curReadable = name, enabled, readable
		trayRefresh()
	})
}

func setTargetLabel(label string) { onUI(func() { menuState.targetLabel = label }) }

func setTargetsMenu(labels []string, current int) {
	onUI(func() { menuState.targets, menuState.curTarget = labels, current })
}

func setProfilesMenu(providers []string, models [][]string, curP, curM int) {
	onUI(func() {
		menuState.providers, menuState.models, menuState.curP, menuState.curM = providers, models, curP, curM
	})
}

func setUsageMenu(today, month string) {
	onUI(func() { menuState.usageToday, menuState.usageMonth = today, month })
}

func setUpdateItem(title string, enabled bool, tip string) {
	onUI(func() { menuState.updateTitle, menuState.updateEnabled = title, enabled })
}

func setMenuShortcuts(toggle, cycle Hotkey) {
	onUI(func() { menuState.toggleKey, menuState.cycleKey = toggle.Display, cycle.Display })
}

func setDevMenu(on bool, h Hotkey) {}
func openAccessibilitySettings()   {}

type menuBuilder struct {
	acts []func()
}

func (b *menuBuilder) item(m uintptr, title string, checked, enabled bool, act func()) {
	flags := uintptr(mfString)
	if checked {
		flags |= mfChecked
	}
	if !enabled {
		flags |= mfGrayed
	}
	b.acts = append(b.acts, act)
	pAppendMenuW.Call(m, flags, uintptr(len(b.acts)), uintptr(unsafe.Pointer(u16(strings.ReplaceAll(title, "&", "&&")))))
}

func (b *menuBuilder) sub(m uintptr, title string, enabled bool) uintptr {
	s, _, _ := pCreatePopupMenu.Call()
	flags := uintptr(mfPopup)
	if !enabled {
		flags |= mfGrayed
	}
	pAppendMenuW.Call(m, flags, s, uintptr(unsafe.Pointer(u16(strings.ReplaceAll(title, "&", "&&")))))
	return s
}

func sep(m uintptr) { pAppendMenuW.Call(m, mfSeparator, 0, 0) }

func withKey(title, key string) string {
	if key == "" {
		return title
	}
	return title + "\t" + key
}

// showMenu 在托盘图标处弹出菜单（主线程）。
func showMenu() {
	onMenuWillOpen()
	st := &menuState
	b := &menuBuilder{}
	m, _, _ := pCreatePopupMenu.Call()
	defer pDestroyMenu.Call(m)

	if st.warning != "" {
		b.item(m, "⚠ "+st.warning, false, true, onWarningClicked)
		sep(m)
	}
	if st.curApp != "" {
		title := "在「" + st.curApp + "」里启用"
		if !st.curReadable {
			title += "（读不到输入框）"
		}
		b.item(m, withKey(title, st.toggleKey), st.curEnabled, true, onToggleCurrentApp)
		if st.showReset {
			b.item(m, "恢复气泡默认位置", false, true, onResetPosition)
		}
		sep(m)
	}

	tm := b.sub(m, "目标语："+st.targetLabel, true)
	for i, l := range st.targets {
		b.item(tm, l, i == st.curTarget, true, func() { onSetTarget(i) })
	}
	sep(tm)
	b.item(tm, withKey("切换到下一个", st.cycleKey), false, true, onCycleTarget)

	if len(st.providers) == 0 {
		b.item(m, "配置模型…", false, true, setupModel)
	} else {
		title := "模型"
		if st.curP >= 0 && st.curP < len(st.providers) && st.curM >= 0 && st.curM < len(st.models[st.curP]) {
			title = "模型：" + st.providers[st.curP] + " · " + st.models[st.curP][st.curM]
		}
		mm := b.sub(m, title, true)
		for i, p := range st.providers {
			pm := b.sub(mm, p, true)
			for j, md := range st.models[i] {
				b.item(pm, md, i == st.curP && j == st.curM, true, func() { onSetModel(i, j) })
			}
		}
	}

	sep(m)
	if st.usageToday != "" {
		b.item(m, st.usageToday, false, false, nil)
		b.item(m, st.usageMonth, false, false, nil)
		sep(m)
	}
	b.item(m, "暂停", paused.Load(), true, func() {
		paused.Store(!paused.Load())
		trayRefresh()
	})
	b.item(m, "设置…", false, true, openSettingsPage)
	if st.updateTitle != "" {
		b.item(m, st.updateTitle, false, st.updateEnabled, onUpdateClicked)
	}
	sep(m)
	b.item(m, "退出语泡", false, true, func() {
		trayRemove()
		os.Exit(0)
	})

	var pt point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	pSetForegroundWindow.Call(msgHwnd) // 不先切到前台，点菜单外面菜单不会关
	cmd, _, _ := pTrackPopupMenu.Call(m, tpmReturnCmd|tpmRightButton|tpmNoNotify|tpmBottomAlign,
		uintptr(pt.X), uintptr(pt.Y), 0, msgHwnd, 0)
	pPostMessageW.Call(msgHwnd, wmNull, 0, 0)
	if cmd > 0 && int(cmd) <= len(b.acts) && b.acts[cmd-1] != nil {
		b.acts[cmd-1]()
	}
}

// ── 快捷键 ───────────────────────────────────────────────

func hotkeyRegister(id int, h Hotkey) error {
	mods := uintptr(modNoRepeat)
	if h.Mods&modControl != 0 {
		mods |= modControlW
	}
	if h.Mods&modOption != 0 {
		mods |= modAlt
	}
	if h.Mods&modShift != 0 {
		mods |= modShiftW
	}
	if h.Mods&modCmd != 0 {
		mods |= modWin
	}
	var ok uintptr
	var err error
	onUISync(func() {
		pUnregisterHotKey.Call(msgHwnd, uintptr(id))
		ok, _, err = pRegisterHotKey.Call(msgHwnd, uintptr(id), mods, uintptr(h.KeyCode))
	})
	if ok == 0 {
		return fmt.Errorf("注册 %s 失败（%v），可能被别的程序占用", h.Display, err)
	}
	return nil
}

func hotkeyUnregister(id int) {
	onUISync(func() { pUnregisterHotKey.Call(msgHwnd, uintptr(id)) })
}

// ── 杂项 ─────────────────────────────────────────────────

func mouseLocation() (float64, float64) {
	var pt point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return float64(pt.X) / uiScale, float64(pt.Y) / uiScale
}

var (
	monMu   sync.Mutex
	monList []Rect
	monCB   = syscall.NewCallback(func(hmon, hdc, lprc, lp uintptr) uintptr {
		mi := monitorInfo{Size: uint32(unsafe.Sizeof(monitorInfo{}))}
		if r, _, _ := pGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); r != 0 {
			monList = append(monList, toLogical(mi.Work))
		}
		return 1
	})
)

// workAreas 返回各屏去掉任务栏后的区域。
func workAreas() []Rect {
	monMu.Lock()
	defer monMu.Unlock()
	monList = nil
	pEnumDisplayMonitors.Call(0, 0, monCB, 0)
	return append([]Rect(nil), monList...)
}

func openURL(u string) { shellOpen(u) }

func shellOpen(path string) {
	pShellExecuteW.Call(0, uintptr(unsafe.Pointer(u16("open"))), uintptr(unsafe.Pointer(u16(path))), 0, 0, 1)
}

// openTextFile 用记事本打开（.json 默认可能没有关联程序）。
func openTextFile(path string) {
	pShellExecuteW.Call(0, uintptr(unsafe.Pointer(u16("open"))), uintptr(unsafe.Pointer(u16("notepad.exe"))),
		uintptr(unsafe.Pointer(u16(`"`+path+`"`))), 0, 1)
}

const undoKey = "Ctrl+Z"

const pasteKey = "Ctrl+V"

// openGuide 打开 exe 旁边的配置说明；开发时退回仓库里的那份。
func openGuide() {
	exe, _ := os.Executable()
	for _, p := range []string{filepath.Join(filepath.Dir(exe), "配置说明.html"), filepath.Join("build", "windows", "配置说明.html")} {
		if _, err := os.Stat(p); err == nil {
			abs, _ := filepath.Abs(p)
			shellOpen(abs)
			return
		}
	}
}

// attachConsole：从命令提示符 / PowerShell 运行 --check 时把输出接回那个终端。
func attachConsole() {
	if r, _, _ := kernel32.NewProc("AttachConsole").Call(^uintptr(0)); r == 0 { // ATTACH_PARENT_PROCESS
		return
	}
	if f, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
		os.Stdout, os.Stderr = f, f
		log.SetOutput(f)
	}
}

// setResetVisible：「恢复气泡默认位置」只在当前 App 拖过气泡时显示（showMenu 前由 onMenuWillOpen 设置）。
func setResetVisible(on bool) { onUI(func() { menuState.showReset = on }) }

// setSelectionMenu：Windows 版还没有划词后自动弹按钮，菜单里不放这一项。
func setSelectionMenu(bool) {}
