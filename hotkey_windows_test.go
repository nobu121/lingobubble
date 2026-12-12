package main

import "testing"

func TestParseHotkeyWindows(t *testing.T) {
	cases := []struct {
		in      string
		code    uint32
		display string
	}{
		{"ctrl+alt+e", 'E', "Ctrl+Alt+E"},
		{"tab", 0x09, "Tab"},
		{"esc", 0x1B, "Esc"},
		{"f6", 0x75, "F6"},
		{"f12", 0x7B, "F12"},
		{"ctrl+alt+7", '7', "Ctrl+Alt+7"},
	}
	for _, c := range cases {
		h, err := parseHotkey(c.in)
		if err != nil || h.KeyCode != c.code || h.Display != c.display {
			t.Errorf("%q: %+v %v", c.in, h, err)
		}
	}
}
