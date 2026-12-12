package main

// Windows 虚拟键码（VK_*）。修饰键沿用 hotkey.go 的位，注册时换成 MOD_*；cmd 对应 Win 键。
var keyCodes = func() map[string]uint32 {
	m := map[string]uint32{
		";": 0xBA, ",": 0xBC, "/": 0xBF, ".": 0xBE, "`": 0xC0,
		"return": 0x0D, "enter": 0x0D, "tab": 0x09, "space": 0x20, "delete": 0x08, "esc": 0x1B, "escape": 0x1B,
	}
	for c := 'a'; c <= 'z'; c++ {
		m[string(c)] = uint32(c - 'a' + 'A')
	}
	for c := '0'; c <= '9'; c++ {
		m[string(c)] = uint32(c)
	}
	for i := 1; i <= 12; i++ {
		m["f"+itoa(i)] = uint32(0x70 + i - 1)
	}
	return m
}()

func itoa(i int) string {
	if i >= 10 {
		return string(rune('0'+i/10)) + string(rune('0'+i%10))
	}
	return string(rune('0' + i))
}

var keyDisplay = map[string]string{
	"return": "Enter", "enter": "Enter", "tab": "Tab", "space": "Space", "delete": "Backspace", "esc": "Esc", "escape": "Esc",
}

// 显示成 Ctrl+Alt+E。
var modSymbols = []struct {
	bit uint32
	sym string
}{{modControl, "Ctrl"}, {modOption, "Alt"}, {modShift, "Shift"}, {modCmd, "Win"}}

const hotkeySep = "+"
