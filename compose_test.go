//go:build darwin || windows

package main

import "testing"

func TestComposeTarget(t *testing.T) {
	cases := []struct {
		name string
		f    Field
		ok   bool
		want composeDest
	}{
		{"读到输入框", Field{App: "飞书", BundleID: "com.electron.lark", Editable: true}, true, destSure},
		{"飞书报的焦点不像输入框", Field{App: "飞书", BundleID: "com.electron.lark", Role: "AXWebArea"}, true, destUnsure},
		{"整个 App 读不到", Field{App: "微信", BundleID: "com.tencent.xinWeChat", Err: -1}, false, destUnsure},
		{"桌面", Field{App: "访达", BundleID: "com.apple.finder", Role: "AXScrollArea"}, true, destNone},
		{"Windows 桌面", Field{App: "Windows 资源管理器", BundleID: "explorer.exe"}, true, destNone},
		{"没有前台 App", Field{Err: -2}, false, destNone},
		{"密码框", Field{App: "Safari", Editable: true, Secure: true}, true, destNone},
	}
	for _, c := range cases {
		if got := composeTarget(c.f, c.ok); got != c.want {
			t.Errorf("%s：得到 %d，应为 %d", c.name, got, c.want)
		}
	}
}
