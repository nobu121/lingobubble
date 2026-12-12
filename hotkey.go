package main

import (
	"fmt"
	"strings"
)

// Hotkeys 是可在配置里改的快捷键，写法如 "ctrl+alt+e"、"cmd+shift+space"、"tab"、"esc"、"f6"；空串表示不用。
type Hotkeys struct {
	ToggleApp   string `json:"toggle_app"`   // 常驻：在当前 App 启用 / 停用
	CycleTarget string `json:"cycle_target"` // 常驻：切换目标语
	Adopt       string `json:"adopt"`        // 只在有可采用结果时生效：整句采用
	Dismiss     string `json:"dismiss"`      // 只在有可采用结果时生效：忽略这次结果
	Translate   string `json:"translate"`    // 常驻：翻译当前选中的文字（不管划词翻译开没开）
	Check       string `json:"check"`        // 常驻：立刻检查当前输入框（读不到输入框的 App 用 ⌘A ⌘C 取）
	Inspect     string `json:"inspect"`      // 开发版：元素检查器（看鼠标下控件的无障碍信息）
	Compose     string `json:"compose"`      // 常驻：打开语泡输入框（在自己的框里写，Enter 填回去）
}

func defaultHotkeys() Hotkeys {
	return Hotkeys{ToggleApp: "ctrl+alt+e", CycleTarget: "ctrl+alt+l", Adopt: "tab", Dismiss: "esc", Translate: "ctrl+alt+t", Check: "ctrl+alt+r", Inspect: "ctrl+alt+i", Compose: "ctrl+alt+w"}
}

// Hotkey 是解析后的快捷键：键码（macOS kVK_* / Windows VK_*）和修饰键，以及菜单上显示的样子。
type Hotkey struct {
	KeyCode  uint32
	Mods     uint32 // Carbon：cmdKey / shiftKey / optionKey / controlKey
	Display  string // ⌃⌥E
	MenuChar string // 菜单 keyEquivalent 用；特殊键为空
}

// 修饰键位：沿用 Carbon 的值（Events.h），Windows 注册时再换成 MOD_*
const (
	modCmd     = 0x0100
	modShift   = 0x0200
	modOption  = 0x0800
	modControl = 0x1000
)

// parseHotkey 解析 "ctrl+alt+e" 这类写法。
func parseHotkey(s string) (Hotkey, error) {
	parts := strings.Split(strings.ToLower(strings.ReplaceAll(s, " ", "")), "+")
	var h Hotkey
	key := ""
	for _, p := range parts {
		switch p {
		case "cmd", "command", "⌘":
			h.Mods |= modCmd
		case "shift", "⇧":
			h.Mods |= modShift
		case "alt", "opt", "option", "⌥":
			h.Mods |= modOption
		case "ctrl", "control", "⌃":
			h.Mods |= modControl
		case "":
			return Hotkey{}, fmt.Errorf("快捷键 %q 写法不对", s)
		default:
			if key != "" {
				return Hotkey{}, fmt.Errorf("快捷键 %q 只能有一个主键", s)
			}
			key = p
		}
	}
	code, ok := keyCodes[key]
	if !ok {
		return Hotkey{}, fmt.Errorf("快捷键 %q：不认识的键 %q", s, key)
	}
	h.KeyCode = code
	var b strings.Builder
	for _, m := range modSymbols {
		if h.Mods&m.bit != 0 {
			b.WriteString(m.sym + hotkeySep)
		}
	}
	if d, ok := keyDisplay[key]; ok {
		b.WriteString(d)
	} else {
		b.WriteString(strings.ToUpper(key))
		if len(key) == 1 {
			h.MenuChar = key
		}
	}
	h.Display = b.String()
	return h, nil
}

// hotkeyLabel 是快捷键在提示里的写法（⌃⌥W）；没配或写错时给原文。
func hotkeyLabel(spec string) string {
	if h, err := parseHotkey(spec); err == nil {
		return h.Display
	}
	return spec
}

// validate 检查配置里的快捷键都能解析。
func (k Hotkeys) validate() error {
	for _, s := range []string{k.ToggleApp, k.CycleTarget, k.Adopt, k.Dismiss, k.Translate, k.Check, k.Inspect, k.Compose} {
		if s == "" {
			continue
		}
		if _, err := parseHotkey(s); err != nil {
			return err
		}
	}
	return nil
}
