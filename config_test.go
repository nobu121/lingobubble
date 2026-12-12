package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 用户手动改了配置文件（比如填 API Key）之后，语泡再改配置不能把手动改的内容覆盖掉。
func TestSettingsKeepsManualEdits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("LB_CONFIG", path)
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	s := &Settings{}
	s.Set(cfg)

	// 用户在编辑器里填了 Key 并保存
	time.Sleep(20 * time.Millisecond)
	manual := cfg
	p := Profile{BaseURL: "https://example.com/v1", Model: "m"}
	p.APIKey = "sk-manual"
	manual.Profiles = map[string]Profile{"opendesign": p}
	if err := saveConfig(manual); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(time.Second)
	_ = os.Chtimes(path, now, now)

	// 语泡这边改透明度：应该先读到手动改的内容
	if err := s.SetOpacity(0.7); err != nil {
		t.Fatal(err)
	}
	got, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.Profiles["opendesign"].APIKey != "sk-manual" || got.Opacity != 0.7 {
		t.Fatalf("manual edit lost: key=%q opacity=%v", got.Profiles["opendesign"].APIKey, got.Opacity)
	}
}
