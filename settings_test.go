//go:build darwin || windows

package main

import (
	"strings"
	"testing"
)

func baseCfg() Config {
	c := defaultConfig()
	c.Profiles = map[string]Profile{
		"阿里云": {BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", Model: "qwen-flash", APIKey: "sk-old-key-123456",
			Models: []string{"qwen-flash", "qwen-plus"}, TimeoutMs: 9000},
	}
	c.Active = "阿里云"
	return c
}

func baseSave() uiSave {
	return uiSave{
		Profiles: []uiProfile{{Orig: "阿里云", Name: "阿里云", BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1",
			Model: "qwen-plus", Extra: `{"enable_thinking": false}`}},
		Active: "阿里云", Native: "zh", Target: "en", Targets: []string{"en", "ja"},
		Hotkeys: defaultHotkeys(), Selection: "button", Opacity: 0.8, Apps: []string{"notepad.exe"},
	}
}

func TestApplySaveKeepsKeyAndHiddenFields(t *testing.T) {
	cfg := baseCfg()
	if err := applySave(&cfg, baseSave()); err != nil {
		t.Fatal(err)
	}
	p := cfg.Profiles["阿里云"]
	if p.APIKey != "sk-old-key-123456" || p.Model != "qwen-plus" || p.TimeoutMs != 9000 || len(p.Models) != 2 {
		t.Fatalf("没留住原来的 Key / 隐藏字段：%+v", p)
	}
	if p.Extra["enable_thinking"] != false {
		t.Fatalf("附加参数：%v", p.Extra)
	}
	if cfg.Opacity != 0.8 || cfg.EnabledApps[0] != "notepad.exe" {
		t.Fatalf("%+v", cfg)
	}
}

func TestApplySaveRenameAndNewKey(t *testing.T) {
	cfg := baseCfg()
	s := baseSave()
	s.Profiles[0].Name, s.Profiles[0].APIKey, s.Active = "百炼", " sk-new ", "百炼"
	if err := applySave(&cfg, s); err != nil {
		t.Fatal(err)
	}
	if _, old := cfg.Profiles["阿里云"]; old || cfg.Profiles["百炼"].APIKey != "sk-new" || cfg.Active != "百炼" {
		t.Fatalf("%+v", cfg.Profiles)
	}
}

func TestApplySaveRejects(t *testing.T) {
	cases := map[string]func(*uiSave){
		"接口地址":   func(s *uiSave) { s.Profiles[0].BaseURL = "dashscope.aliyuncs.com" },
		"/v1 为止": func(s *uiSave) { s.Profiles[0].BaseURL += "/chat/completions" },
		"选模型":    func(s *uiSave) { s.Profiles[0].Model = " " },
		"重复":     func(s *uiSave) { s.Profiles = append(s.Profiles, s.Profiles[0]) },
		"正在用":    func(s *uiSave) { s.Active = "不存在" },
		"不能相同":   func(s *uiSave) { s.Target = "zh" },
		"JSON":   func(s *uiSave) { s.Profiles[0].Extra = "{enable_thinking: false}" },
		"快捷键":    func(s *uiSave) { s.Hotkeys.Check = "ctrl+alt+ü" },
	}
	for want, mod := range cases {
		cfg := baseCfg()
		s := baseSave()
		mod(&s)
		err := applySave(&cfg, s)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s：得到 %v", want, err)
		}
		if cfg.Profiles["阿里云"].Model != "qwen-flash" {
			t.Errorf("%s：出错时不该改配置", want)
		}
	}
}

func TestApplySaveTargets(t *testing.T) {
	cfg := baseCfg()
	s := baseSave()
	s.Target, s.Targets = "ko", []string{"en", "zh", "en"}
	if err := applySave(&cfg, s); err != nil {
		t.Fatal(err)
	}
	if strings.Join(cfg.Targets, ",") != "ko,en" {
		t.Fatalf("目标语列表：%v", cfg.Targets)
	}
	s = baseSave()
	s.Profiles, s.Active = nil, "阿里云"
	if err := applySave(&cfg, s); err != nil || cfg.Active != "" || len(cfg.Profiles) != 0 {
		t.Fatalf("删光供应商：%v %+v", err, cfg)
	}
}

func TestExplainErr(t *testing.T) {
	for in, want := range map[string]string{
		"HTTP 401：invalid api key":         "Key 不对",
		"HTTP 404：model not found":         "模型名不对",
		"dial tcp: lookup x: no such host": "连不上",
	} {
		if got := explainErr(errorString(in)).Error(); !strings.Contains(got, want) {
			t.Errorf("%q → %q", in, got)
		}
	}
}

type errorString string

func (e errorString) Error() string { return string(e) }
