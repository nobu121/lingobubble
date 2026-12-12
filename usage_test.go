package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUsageBook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	u := loadUsage(path)
	day := time.Date(2026, 12, 9, 10, 0, 0, 0, time.Local)
	st := Stats{HasUsage: true, Usage: Usage{Prompt: 1000, Completion: 200, Cached: 400}}
	u.Record(day, "opendesign", "m", "coach", st, nil, false)
	u.Record(day, "opendesign", "m", "translate", st, nil, false)
	u.Record(day, "opendesign", "m", "coach", Stats{}, nil, true) // 取消：没有用量
	u.Record(day.AddDate(0, 0, -40), "opendesign", "m", "coach", st, nil, false)

	// 落盘后重新读，数字不丢
	u = loadUsage(path)
	all, by := u.Sum("2026-12-01", "2026-12-31")
	if all.Requests != 2 || all.Cancelled != 1 || all.Prompt != 2000 || all.Completion != 400 || all.Cached != 800 {
		t.Fatalf("sum: %+v", all)
	}
	if len(by) != 2 {
		t.Fatalf("by key: %+v", by)
	}

	cfg := Config{Profiles: map[string]Profile{"opendesign": {}}}
	if _, _, ok := costOf(cfg, by); ok {
		t.Fatal("没配单价不该算花费")
	}
	cfg.Profiles["opendesign"] = Profile{Price: &Price{Input: 1, Output: 2, Cached: 0.1, Currency: "¥"}}
	c, cur, ok := costOf(cfg, by)
	// 每条：(600×1 + 400×0.1 + 200×2)/1e6 = 0.00104，两条
	if !ok || cur != "¥" || c < 0.00207 || c > 0.00209 {
		t.Fatalf("cost %v %q %v", c, cur, ok)
	}
	line := usageLine("今天", cfg, all, by)
	if !strings.Contains(line, "3 次") || !strings.Contains(line, "2.4k tokens") || !strings.Contains(line, "≈¥0.00") {
		t.Fatalf("line: %s", line)
	}
}

func TestFmtTokens(t *testing.T) {
	for in, want := range map[int64]string{999: "999", 1234: "1.2k", 1234567: "1.23M"} {
		if got := fmtTokens(in); got != want {
			t.Errorf("%d: %s", in, got)
		}
	}
}

func TestParseTranslation(t *testing.T) {
	r := parseTranslation("T|苹果\nD|名词，一种水果", "apple", "tr-zh", true)
	if r.Translation != "苹果" || r.Dict != "名词，一种水果" {
		t.Fatalf("%+v", r)
	}
	r = parseTranslation("T|第一行\n第二行", "line one\nline two", "tr-zh", true)
	if r.Translation != "第一行\n第二行" || r.Dict != "" {
		t.Fatalf("multi-line: %+v", r)
	}
	r = parseTranslation("T|苹果\nD", "apple", "tr-zh", false) // 流到一半
	if r.Translation != "苹果" {
		t.Fatalf("streaming: %+v", r)
	}
	if r := parseTranslation("oops", "x", "tr-zh", true); r.Translation != "" {
		t.Fatalf("bad format: %+v", r)
	}
}
