package main

import (
	"strings"
	"testing"
)

var zh, en, ja, fr = langs["zh"], langs["en"], langs["ja"], langs["fr"]

func TestParseOutput(t *testing.T) {
	s := "I go to 公园 yesterday"
	out := "T|I went to the park yesterday.\n" +
		"I|word|公园|1|the park|中文词换英文\n" +
		"I|tense|go|4|went|过去时间用过去式\n" + // nth 错了，退回第一次出现
		"I|grammar|banana|1|apple|模型编的\n" + // 原文不在句子里，丢掉
		"I|weird|yesterday|1|yesterday|没改\n" // 建议和原文一样，丢掉
	r := parseOutput(out, s, zh, en, true)
	if r.Translation != "I went to the park yesterday." {
		t.Fatalf("translation=%q", r.Translation)
	}
	if len(r.Issues) != 2 {
		t.Fatalf("issues=%+v", r.Issues)
	}
	if is := r.Issues[0]; is.Start != 8 || is.End != 10 || is.Suggestion != "the park" {
		t.Errorf("word issue=%+v", is)
	}
	if is := r.Issues[1]; is.Start != 2 || is.End != 4 {
		t.Errorf("tense issue=%+v", is)
	}
}

func TestParseOutputStreaming(t *testing.T) {
	// 流到一半：译文先出，没写完的 I 行先不用。
	r := parseOutput("T|I went to the pa", "I go to 公园", zh, en, false)
	if r.Translation != "I went to the pa" || len(r.Issues) != 0 || r.Done {
		t.Fatalf("%+v", r)
	}
	r = parseOutput("T|I went.\nI|tense|go|1|we", "I go", zh, en, false)
	if len(r.Issues) != 0 {
		t.Fatalf("partial issue used: %+v", r.Issues)
	}
}

func TestParseOutputChineseOnly(t *testing.T) {
	out := "T|Hello, I want to build a tool.\nI|word|你好|1|Hello|中文词换英文\n"
	r := parseOutput(out, "你好，我想做一个工具", zh, en, true)
	if r.Translation == "" || len(r.Issues) != 0 {
		t.Fatalf("纯中文句子不该有纠错：%+v", r)
	}
}

func TestParseOutputLimitsAndTypes(t *testing.T) {
	s := "a b c d"
	out := "T|x\nI|foo|a|1|A|r\nI|spelling|b|1|B|r\nI|spelling|c|1|C|r\nI|spelling|d|1|D|r\n"
	r := parseOutput(out, s, zh, en, true)
	if len(r.Issues) != maxIssues {
		t.Fatalf("got %d issues", len(r.Issues))
	}
	if r.Issues[0].Type != "grammar" {
		t.Errorf("unknown type should fall back to grammar, got %q", r.Issues[0].Type)
	}
}

func TestOnlyNative(t *testing.T) {
	cases := []struct {
		s              string
		native, target Lang
		want           bool
	}{
		{"你好，我想做一个工具", zh, en, true},
		{"I go to 公园", zh, en, false},
		{"昨日友達と公园に行きます", zh, ja, false}, // 有假名：写的是日语
		{"我明天要去开会", zh, ja, true},
		{"Je suis étudiant", en, fr, false}, // 同为拉丁字母分不出来，照常纠错
		{"123 ！", zh, en, false},
	}
	for _, c := range cases {
		if got := onlyNative(c.s, c.native, c.target); got != c.want {
			t.Errorf("%q %s→%s: got %v", c.s, c.native.Code, c.target.Code, got)
		}
	}
}

func TestUserMessage(t *testing.T) {
	if got := userMessage("", "I go"); got != "Sentence: I go" {
		t.Errorf("no context: %q", got)
	}
	if got := userMessage("Yesterday I went out.", "I see a tree"); got != "Context: Yesterday I went out.\nSentence: I see a tree" {
		t.Errorf("with context: %q", got)
	}
}

func TestSystemPromptFillsLanguages(t *testing.T) {
	p := systemPrompt(zh, ja)
	if !strings.Contains(p, "native Simplified Chinese speaker writing Japanese") || !strings.Contains(p, "reason in Simplified Chinese") || strings.Contains(p, "{") {
		t.Fatalf("prompt not filled:\n%s", p)
	}
}

func TestOfferWhole(t *testing.T) {
	o := Offer{Start: 10, Sentence: "I go to 公园 ", Res: Result{Translation: "I went to the park."}}
	e, ok := o.Whole()
	if !ok || e.Loc != 10 || e.Len != 11 || e.Expect != "I go to 公园 " || e.Text != "I went to the park. " {
		t.Fatalf("%+v %v", e, ok)
	}
	o.Res.Translation = "I go to 公园"
	if _, ok := o.Whole(); ok {
		t.Fatal("same as original: nothing to adopt")
	}
}

func TestOfferWholeFromIssues(t *testing.T) {
	s := "There is an apple in the tree"
	res := parseOutput("T|There is an apple in the tree\nI|preposition|in|1|on|树上用on\nI|article|an|1|one|r\n", s, zh, en, true)
	e, ok := Offer{Sentence: s, Res: res}.Whole()
	if !ok || e.Text != "There is one apple on the tree" {
		t.Fatalf("%+v %v", e, ok)
	}
}

func TestOfferIssue(t *testing.T) {
	s := "I go to公园yesterday"
	res := parseOutput("T|x\nI|word|公园|1|the park|r\n", s, zh, en, true)
	o := Offer{Start: 5, Sentence: s, Res: res}
	e, ok := o.Issue(0)
	if !ok || e.Loc != 5+7 || e.Len != 2 || e.Expect != "公园" || e.Text != " the park " {
		t.Fatalf("%+v %v", e, ok)
	}
	if _, ok := o.Issue(1); ok {
		t.Fatal("out of range")
	}
}

func TestCacheKeyIgnoresOuterSpace(t *testing.T) {
	if cacheKey("en", "Hi. ", "Hello. ") != cacheKey("en", "Hi.", " Hello.") {
		t.Fatal("首尾空白不该让缓存失效")
	}
	c := newCoach(&Settings{})
	c.MarkAdopted("", "Hello. ", "en")
	if r, ok := c.Cached("", "Hello.", "en"); !ok || !r.Done || !r.Adopted || len(r.Issues) != 0 {
		t.Fatalf("adopted sentence should be cached as good: %+v %v", r, ok)
	}
}

func TestTranslateMaxTokens(t *testing.T) {
	for in, want := range map[int]int{1: 200, 500: 1100, 3000: 4000} {
		if got := translateMaxTokens(strings.Repeat("字", in)); got != want {
			t.Errorf("%d runes: %d want %d", in, got, want)
		}
	}
}

func TestParseTranslationStripsAngles(t *testing.T) {
	r := parseTranslation("T|<机缘巧合>\nD|<名词，意外的好运>", "serendipity", "tr-zh", true)
	if r.Translation != "机缘巧合" || r.Dict != "名词，意外的好运" {
		t.Fatalf("%+v", r)
	}
}

func TestParseOutputUnclear(t *testing.T) {
	zh, _ := langOf("zh")
	en, _ := langOf("en")
	if r := parseOutput("U|", "阿斯蒂芬", zh, en, true); !r.Unclear || r.Translation != "" {
		t.Fatalf("U| 应该是看不懂：%+v", r)
	}
	// 模型把解释套进尖括号当译文：流式中途不显示，出完后当成看不懂
	meta := "T|<The text is Simplified Chinese and has no clear meaning; please provide more context.>"
	if r := parseOutput(meta[:30], "阿斯蒂芬", zh, en, false); r.Unclear || r.Translation != "" {
		t.Fatalf("没出完时不显示：%+v", r)
	}
	if r := parseOutput(meta, "阿斯蒂芬", zh, en, true); !r.Unclear || r.Translation != "" {
		t.Fatalf("出完后当成看不懂：%+v", r)
	}
	if r := parseOutput("T|I go to the park.", "我去公园", zh, en, true); r.Unclear || r.Translation == "" {
		t.Fatalf("正常译文：%+v", r)
	}
}

func TestParseIssueDropsRedundant(t *testing.T) {
	s := "I want to study hard"
	if _, ok := parseIssue("grammar|want to study|1|want to study hard|句子不完整", s); ok {
		t.Fatal("补上后面本来就有的词：应该丢掉")
	}
	if _, ok := parseIssue("grammar|study|1|really study|多余", "I want to really study"); ok {
		t.Fatal("补上前面本来就有的词：应该丢掉")
	}
	if is, ok := parseIssue("tense|go|1|went|过去时", "I go home"); !ok || is.Suggestion != "went" {
		t.Fatal("正常纠错不能丢")
	}
	if _, ok := parseIssue("article|park|1|the park|要冠词", "I go to park"); !ok {
		t.Fatal("前面没有的词照常建议")
	}
}
