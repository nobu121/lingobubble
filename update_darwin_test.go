//go:build darwin

package main

import (
	"os"
	"strings"
	"testing"
)

// 用真实构建产物检查签名校验：正式版（Developer ID）通过，开发版（自签名）拒绝。
// 没有产物时跳过（先跑 ./build.sh 和 scripts/release.sh）。
func TestVerifyUpdateAppSignature(t *testing.T) {
	old := appVersion
	appVersion = "0.0.1"
	defer func() { appVersion = old }()

	rel := "bin/release/LingoBubble.app"
	if _, err := os.Stat(rel); err != nil {
		t.Skip("没有正式版产物")
	}
	ver := plistVersion(t, rel)
	if err := verifyUpdateApp(rel, ver); err != nil {
		t.Fatalf("正式版应该通过：%v", err)
	}
	if err := verifyUpdateApp(rel, "9.9.9"); err == nil {
		t.Fatal("版本号对不上应该拒绝")
	}
	appVersion = ver
	if err := verifyUpdateApp(rel, ver); err == nil {
		t.Fatal("不比当前新应该拒绝（防降级）")
	}
	appVersion = "0.0.1"
	if dev := "bin/LingoBubble.app"; fileExists(dev) {
		if err := verifyUpdateApp(dev, plistVersion(t, dev)); err == nil {
			t.Fatal("开发版签名应该拒绝")
		}
	}
}

func plistVersion(t *testing.T, app string) string {
	t.Helper()
	b, err := os.ReadFile(app + "/Contents/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	const k = "<key>CFBundleShortVersionString</key>"
	i := len(s)
	if j := indexOf(s, k); j >= 0 {
		i = j + len(k)
	}
	s = s[i:]
	a, b2 := indexOf(s, "<string>"), indexOf(s, "</string>")
	if a < 0 || b2 < a {
		t.Fatal("读不到版本号")
	}
	return s[a+len("<string>") : b2]
}

func indexOf(s, sub string) int { return strings.Index(s, sub) }

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }
