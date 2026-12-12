//go:build darwin || windows

package main

import (
	"log"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// Cocoa 要求 UI 在主线程；让 main goroutine 一直占着主线程。
func init() {
	runtime.LockOSThread()
}

var (
	settings = &Settings{}
	coach    = newCoach(settings)

	// 最近一个可编辑输入框所属的 App，菜单「在 X 里启用」用。
	curMu       sync.Mutex
	curName     string
	curBundle   string
	curBox      Rect // 当前输入框矩形，拖拽时算偏移用
	curReadable bool // 当前 App 能读到焦点元素（读不到时启用要提示）
	curAbove    bool // 当前胶囊贴面板底部还是顶部

	warnMu   sync.Mutex
	warnKind string // perm / key / config

	// 短暂提示（比如按快捷键后的「已启用」），显示在输入框旁边
	toastMu    sync.Mutex
	toastText  string
	toastUntil time.Time
)

// 当前可采用的结果（采用键 / 点击胶囊时用）。watch 协程写，菜单和快捷键回调（主线程）读。
var (
	offerMu   sync.Mutex
	curOffer  *Offer
	adoptOn   bool
	dismissed string // 按了忽略键的「目标语+句子」；句子变了才再显示
)

// onHotKey 分发全局快捷键（主线程）。
func onHotKey(id int) {
	switch id {
	case hkToggleApp:
		onToggleCurrentApp()
	case hkCycleTarget:
		onCycleTarget()
	case hkAdopt:
		onAdopt(0)
	case hkDismiss:
		if selActive() {
			endSelection()
		} else {
			onDismiss()
		}
	case hkTranslate:
		onTranslateHotkey()
	case hkCheck:
		onCheckHotkey()
	case hkInspect:
		inspectorToggle()
	case hkCompose:
		onComposeHotkey()
	}
}

// onMenuWillOpen：打开菜单栏菜单时刷新用量那两行；配置文件改过就自动重新载入（不用再点「重新载入配置」）。
func onMenuWillOpen() {
	if settings.FileChanged() {
		log.Println("[lingo] 配置文件改过，自动重新载入")
		onReloadConfig()
	}
	curMu.Lock()
	bundle := curBundle
	curMu.Unlock()
	_, moved := settings.Position(bundle)
	setResetVisible(bundle != "" && moved)
	if coach.usage == nil {
		return
	}
	today, month := usageSummary(coach.usage, settings.Get(), time.Now())
	setUsageMenu(today, month)
}

// applyHotkeys 按配置注册常驻快捷键（启用 App、切换目标语），并更新菜单上的显示。
func applyHotkeys(k Hotkeys) {
	reg := func(id int, spec string) Hotkey {
		hotkeyUnregister(id)
		if spec == "" {
			return Hotkey{}
		}
		h, err := parseHotkey(spec)
		if err == nil {
			err = hotkeyRegister(id, h)
		}
		if err != nil {
			log.Println("[lingo]", err)
		}
		return h
	}
	setMenuShortcuts(reg(hkToggleApp, k.ToggleApp), reg(hkCycleTarget, k.CycleTarget))
	reg(hkTranslate, k.Translate)
	reg(hkCheck, k.Check)
	reg(hkCompose, k.Compose)
	if isDevBuild() {
		setDevMenu(true, reg(hkInspect, k.Inspect))
	} else {
		hotkeyUnregister(hkInspect)
		setDevMenu(false, Hotkey{})
	}
	// 采用 / 忽略键随结果按需注册；配置变了先全部注销，下次有结果时按新配置注册。
	offerMu.Lock()
	on := adoptOn
	adoptOn = false
	offerMu.Unlock()
	if on {
		hotkeyUnregister(hkAdopt)
		hotkeyUnregister(hkDismiss)
	}
}

// setAdoptKeys 注册 / 注销采用键和忽略键（默认 Tab / Esc）。
// 只在有可采用结果时占用：平时 Tab、Esc 照常交给当前 App。
func setAdoptKeys(on bool) {
	if !on {
		hotkeyUnregister(hkAdopt)
		hotkeyUnregister(hkDismiss)
		return
	}
	k := settings.Get().Hotkeys
	for _, x := range []struct {
		id   int
		spec string
	}{{hkAdopt, k.Adopt}, {hkDismiss, k.Dismiss}} {
		if x.spec == "" {
			continue
		}
		if h, err := parseHotkey(x.spec); err == nil {
			if err := hotkeyRegister(x.id, h); err != nil {
				log.Println("[lingo]", err)
			}
		}
	}
}

// adoptHint 是主胶囊右侧的提示，比如「⇥ 采用」。
func adoptHint() string {
	h, err := parseHotkey(settings.Get().Hotkeys.Adopt)
	if err != nil || settings.Get().Hotkeys.Adopt == "" {
		return "点击采用"
	}
	return h.Display + " 采用"
}

// setOffer 更新可采用的结果，并按需注册 / 注销采用键和忽略键。
func setOffer(o *Offer) {
	offerMu.Lock()
	curOffer = o
	want := false
	if o != nil {
		_, want = o.Whole()
	}
	changed := want != adoptOn
	adoptOn = want
	offerMu.Unlock()
	if changed {
		setAdoptKeys(want)
	}
}

// onDismiss 忽略当前结果：气泡收起，这句话不改就不再出现。
func onDismiss() {
	offerMu.Lock()
	if curOffer != nil {
		dismissed = resultKey(curOffer.Res)
	}
	offerMu.Unlock()
	setOffer(nil)
}

func isDismissed(key string) bool {
	offerMu.Lock()
	defer offerMu.Unlock()
	return dismissed != "" && dismissed == key
}

// resultKey 是一次请求的身份：目标语 + 前一句 + 当前句。任何一个变了，旧结果都不算数。
func resultKey(r Result) string { return cacheKey(r.Target, r.Context, r.Sentence) }

// onAdopt 采用结果：index 0 = 整句，1…3 = 第几条纠错。在主线程被调用，真正的替换放到后台做。
func onAdopt(index int) {
	if selActive() {
		onSelectionClick(index) // 划词 / 手动检查气泡上的点击或 Tab
		return
	}
	offerMu.Lock()
	o := curOffer
	offerMu.Unlock()
	if o == nil {
		return
	}
	var e Edit
	var ok bool
	if index == 0 {
		e, ok = o.Whole()
	} else {
		e, ok = o.Issue(index - 1)
	}
	if !ok {
		return
	}
	setOffer(nil) // 防止连按两次
	go func() {
		var code int
		if o.Compose {
			code = composeReplaceRange(e.Loc, e.Len, e.Expect, e.Text)
		} else {
			code = axReplace(o.Pid, e.Loc, e.Len, e.Expect, e.Text)
		}
		log.Printf("[lingo] 采用 #%d：%q → %q（结果 %d）", index, e.Expect, e.Text, code)
		if code == 0 || code == 1 {
			if index == 0 {
				// 换上的就是模型给的版本：记成已采用，不再拿它请求一遍
				coach.MarkAdopted(o.Res.Context, e.Text, o.Res.Target)
			}
			// 粘贴后读回来的文字可能和换上去的差一点（空格、标点）：2 秒内读到的新句子也当作已采用
			adoptedText.Store(o.After(e))
			adoptedAt.Store(time.Now().UnixNano())
		}
		showToast(adoptMessage(code))
	}()
}

// debugFlag：配置目录下有 debug 文件时为真（watch 每 2 秒检查一次）。
var debugFlag atomic.Bool

// debugf 只在诊断开着时写日志。
func debugf(format string, args ...any) {
	if debugFlag.Load() {
		log.Printf("[lingo] "+format, args...)
	}
}

// adoptedAt：最近一次采用成功的时间（UnixNano）。
var adoptedAt atomic.Int64

// lastEditAt：最近一次在输入框里改字的时间（UnixNano）；自动更新等用户停手再装。
var lastEditAt atomic.Int64

// adoptedText：最近一次采用后那一句的样子；2 秒内只有读到和它基本一样的句子才记成已采用。
var adoptedText atomic.Value

func showToast(text string) { showToastFor(text, 1500*time.Millisecond) }

func showToastFor(text string, d time.Duration) {
	// 划词会话占着气泡时提示会被压住，等会话结束才冒出来；先结束会话，提示马上显示
	if selActive() {
		endSelection()
	}
	toastMu.Lock()
	toastText, toastUntil = text, time.Now().Add(d)
	toastMu.Unlock()
}

func currentToast(now time.Time) (string, bool) {
	toastMu.Lock()
	defer toastMu.Unlock()
	return toastText, now.Before(toastUntil)
}

// main 建菜单栏图标和气泡，后台协程轮询焦点输入框，主线程跑事件循环。
func main() {
	if len(os.Args) > 1 {
		attachConsole() // Windows 的 exe 是窗口程序：命令行模式（--check）要接回终端才看得到输出
	}
	if args, ok := hasFlag("--check"); ok {
		os.Exit(runCheck(args))
	}
	if args, ok := hasFlag("--usage"); ok {
		os.Exit(runUsage(args))
	}
	appInit()
	go run()
	appRun()
}

func run() {
	// 配置和更新都放在等权限之前：没授权时菜单也是完整的（「配置模型…」、模型列表），也能收到更新
	_, statErr := os.Stat(configPath())
	firstRun := os.IsNotExist(statErr)
	onReloadConfig()
	if firstRun && len(settings.Get().Profiles) == 0 {
		openSettingsPage() // 第一次运行：直接打开设置页配模型
	}
	startUpdates()
	if !axTrusted() {
		warn("perm", "需要辅助功能权限，点此打开设置…") // 权限优先提示，授权后再显示配置方面的提示
		axRequestTrust()
		log.Println("[lingo] 等待辅助功能权限：系统设置 → 隐私与安全性 → 辅助功能")
		for !axTrusted() {
			time.Sleep(time.Second)
		}
		onReloadConfig()
	}
	coach.usage = loadUsage(usagePath())
	log.Println("[lingo] 开始监听焦点输入框，版本：", appVersion, "配置：", configPath())
	watch()
}

func warn(kind, tip string) {
	warnMu.Lock()
	warnKind = kind
	warnMu.Unlock()
	setWarning(tip)
}
