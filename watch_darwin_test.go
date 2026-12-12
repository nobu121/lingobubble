//go:build darwin

package main

import "testing"

func TestViewNoFlashBeforePraise(t *testing.T) {
	s := "I want to study."
	key := cacheKey("en", "", s)
	res := func(tr string, done bool) Result {
		return Result{Sentence: s, Target: "en", Translation: tr, Done: done}
	}
	// 流式中途：到目前为止和原句开头一样 → 继续显示加载
	for _, partial := range []string{"I want", "I want to study."} {
		if text, _, _, _, _ := view(s, key, true, res(partial, false), nil, key); text != loadingText {
			t.Fatalf("%q 流式中途应显示加载，得到 %q", partial, text)
		}
	}
	// 出现不同：开始逐字显示
	if text, _, _, _, _ := view(s, key, true, res("I want to learn", false), nil, key); text != "I want to learn" {
		t.Fatalf("出现不同应逐字显示，得到 %q", text)
	}
	// 中文句子：译文一开始就不同，照常逐字显示
	zh := "我想学习"
	zkey := cacheKey("en", "", zh)
	if text, _, _, _, _ := view(zh, zkey, true, Result{Sentence: zh, Target: "en", Translation: "I want"}, nil, zkey); text != "I want" {
		t.Fatalf("中文句子应逐字显示译文，得到 %q", text)
	}
	// 结束：和原句一样 → 写得没问题
	if text, _, dot, _, _ := view(s, key, true, res(s, true), nil, ""); text != "写得没问题" || dot != dotPraise {
		t.Fatalf("结束后应点赞，得到 %q", text)
	}
}
