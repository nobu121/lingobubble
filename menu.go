//go:build darwin || windows

package main

import (
	"fmt"
	"log"
	"os"
	"slices"
)

// ── 菜单回调（主线程） ─────────────────────────────────────

func onReloadConfig() {
	cfg, err := loadConfig()
	if err != nil {
		log.Println("[lingo] 配置有误：", err)
		warn("config", "配置有误，点此打开配置文件…")
		return
	}
	settings.Set(cfg)
	if len(cfg.Profiles) == 0 {
		warn("noprofile", "还没有配置模型，点此查看配置说明…")
	} else if missingKey(cfg) {
		warn("key", fmt.Sprintf("「%s」没有 API Key，点此查看配置…", cfg.Active))
	} else {
		warn("", "")
	}
	native, target := settings.Langs()
	setTargetLabel(target.Label)
	updateTargetsMenu()
	updateProfilesMenu()
	refreshModelLists(cfg, updateProfilesMenu) // 没配 models 的供应商：后台问一次 /models
	setOpacity(cfg.Opacity)
	applyHotkeys(cfg.Hotkeys)
	setSelectionMenu(cfg.Selection != "off")
	model := "未配置"
	if p, ok := cfg.Profiles[cfg.Active]; ok {
		model = cfg.Active + "（" + p.Model + "）"
	}
	log.Printf("[lingo] 已载入配置：%s → %s，模型 %s，启用 %d 个 App", native.Label, target.Label, model, len(cfg.EnabledApps))
}

// updateProfilesMenu 刷新「模型 ▸ 供应商 ▸ 具体模型」，勾上当前用的。
func updateProfilesMenu() {
	names, curP := settings.ProfileNames()
	cfg := settings.Get()
	models := make([][]string, len(names))
	curM := -1
	for i, n := range names {
		models[i] = modelOptions(n, cfg.Profiles[n])
		if i == curP {
			curM = slices.Index(models[i], cfg.Profiles[n].Model)
		}
	}
	setProfilesMenu(names, models, curP, curM)
}

// onSetModel：菜单里选了第 pi 个供应商的第 mi 个模型。
func onSetModel(pi, mi int) {
	names, _ := settings.ProfileNames()
	if pi < 0 || pi >= len(names) {
		return
	}
	name := names[pi]
	opts := modelOptions(name, settings.Get().Profiles[name])
	if mi < 0 || mi >= len(opts) {
		return
	}
	if err := settings.SetModel(name, opts[mi]); err != nil {
		log.Println("[lingo] 保存配置失败：", err)
	}
	updateProfilesMenu()
	cfg := settings.Get()
	if missingKey(cfg) {
		warn("key", fmt.Sprintf("「%s」没有 API Key，点此打开配置…", cfg.Active))
		showToast(fmt.Sprintf("模型：%s · %s（还没填 API Key）", name, opts[mi]))
	} else {
		warn("", "")
		showToast("模型：" + name + " · " + opts[mi])
	}
	log.Printf("[lingo] 切换模型 %s · %s", name, opts[mi])
}

// updateTargetsMenu 刷新目标语子菜单（列出 targets，勾上当前的）。
func updateTargetsMenu() {
	opts, cur := settings.TargetOptions()
	labels := make([]string, len(opts))
	for i, l := range opts {
		labels[i] = l.Label
	}
	setTargetsMenu(labels, cur)
}

func onSetTarget(i int) {
	opts, _ := settings.TargetOptions()
	if i < 0 || i >= len(opts) {
		return
	}
	if err := settings.SetTarget(opts[i].Code); err != nil {
		log.Println("[lingo] 保存配置失败：", err)
	}
	setTargetLabel(opts[i].Label)
	updateTargetsMenu()
	showToast("目标语：" + opts[i].Label)
}

// onToggleSelection：菜单「划词翻译」：关闭 ↔ 选中后显示翻译按钮。
func onToggleSelection() {
	mode := "button"
	if settings.Get().Selection != "off" {
		mode = "off"
	}
	if err := settings.SetSelection(mode); err != nil {
		log.Println("[lingo] 保存配置失败：", err)
	}
	setSelectionMenu(mode != "off")
	if mode == "off" {
		if selActive() {
			endSelection()
		}
		showToast("划词翻译已关闭 · " + hotkeyLabel(settings.Get().Hotkeys.Translate) + " 仍可翻译选中的文字")
	} else {
		showToast("划词翻译已开启：选中文字后点按钮翻译")
	}
}

func onCycleTarget() {
	l, err := settings.CycleTarget()
	if err != nil {
		log.Println("[lingo] 保存配置失败：", err)
	}
	setTargetLabel(l.Label)
	updateTargetsMenu()
	if len(settings.Get().Targets) < 2 {
		showToast("目标语：" + l.Label + "（在配置的 targets 里加语言才能切换）")
	} else {
		showToast("目标语：" + l.Label)
	}
	log.Printf("[lingo] 目标语切到 %s", l.Label)
}

func onResetPosition() {
	curMu.Lock()
	name, bundle := curName, curBundle
	curMu.Unlock()
	if bundle == "" {
		return
	}
	if err := settings.SetPosition(bundle, nil); err != nil {
		log.Println("[lingo] 保存配置失败：", err)
	}
	showToast(fmt.Sprintf("已恢复「%s」的默认位置", name))
}

func onBubbleDragged(x, y int) {
	curMu.Lock()
	bundle, box, above := curBundle, curBox, curAbove
	curMu.Unlock()
	if bundle == "" {
		return
	}
	p := BubblePos{DX: float64(x) - box.X, DY: float64(y) - box.Y, Above: above}
	if err := settings.SetPosition(bundle, &p); err != nil {
		log.Println("[lingo] 保存配置失败：", err)
	}
	log.Printf("[lingo] 记住 %s 的气泡位置：相对输入框 (%+.0f, %+.0f)", bundle, p.DX, p.DY)
}

func onOpenConfig() {
	if _, err := os.Stat(configPath()); os.IsNotExist(err) {
		_ = saveConfig(defaultConfig())
	}
	openTextFile(configPath())
}

// setupModel：「配置模型…」、缺模型或 Key 的提示：打开设置页。
func setupModel() { openSettingsPage() }

func onWarningClicked() {
	warnMu.Lock()
	kind := warnKind
	warnMu.Unlock()
	switch kind {
	case "perm":
		openAccessibilitySettings()
	case "noprofile", "key":
		setupModel()
	default:
		onOpenConfig()
	}
}

func onToggleCurrentApp() {
	curMu.Lock()
	name, bundle := curName, curBundle
	curMu.Unlock()
	if bundle == "" {
		return
	}
	on, err := settings.ToggleApp(bundle)
	if err != nil {
		log.Println("[lingo] 保存配置失败：", err)
	}
	log.Printf("[lingo] %s（%s）%s", name, bundle, map[bool]string{true: "已启用", false: "已停用"}[on])
	curMu.Lock()
	readable := curReadable
	curMu.Unlock()
	setCurrentApp(name, on, readable)
	switch {
	case on && !readable:
		// 读不到输入框的 App：提醒手动的两个入口
		k := settings.Get().Hotkeys
		showToast(fmt.Sprintf("「%s」读不到输入框：按 %s 用语泡输入框写，%s 检查已写好的整段",
			name, hotkeyLabel(k.Compose), hotkeyLabel(k.Check)))
	case on:
		showToast(fmt.Sprintf("已在「%s」启用 · %s 停用", name, hotkeyLabel(settings.Get().Hotkeys.ToggleApp)))
	default:
		showToast(fmt.Sprintf("已在「%s」停用", name))
	}
}
