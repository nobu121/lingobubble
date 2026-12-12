//go:build !windows

package main

import "testing"

func TestParseHotkey(t *testing.T) {
	cases := []struct {
		in      string
		code    uint32
		mods    uint32
		display string
	}{
		{"ctrl+alt+e", 0x0E, modControl | modOption, "⌃⌥E"},
		{"Cmd + Shift + Space", 0x31, modCmd | modShift, "⇧⌘Space"},
		{"tab", 0x30, 0, "⇥"},
		{"esc", 0x35, 0, "Esc"},
		{"alt+return", 0x24, modOption, "⌥↩"},
		{"alt+space", 0x31, modOption, "⌥Space"},
		{"f6", 0x61, 0, "F6"},
	}
	for _, c := range cases {
		h, err := parseHotkey(c.in)
		if err != nil || h.KeyCode != c.code || h.Mods != c.mods || h.Display != c.display {
			t.Errorf("%q: %+v %v", c.in, h, err)
		}
	}
	for _, bad := range []string{"ctrl+", "ctrl+a+b", "hyper+x", "ctrl+alt+ü"} {
		if _, err := parseHotkey(bad); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
}
