package main

import (
	"strings"
	"testing"
	"time"
)

func TestUTF16(t *testing.T) {
	s := "a😀中b"
	if got := utf16Len(s); got != 5 {
		t.Fatalf("utf16Len=%d", got)
	}
	if got := sliceUTF16(s, 3, 5); got != "中b" {
		t.Fatalf("slice=%q", got)
	}
}

func TestCurrentSentence(t *testing.T) {
	cases := []struct {
		text  string
		caret int
		want  string
		start int
	}{
		{"你好。There is a 公园", -1, "There is a 公园", 3},
		{"First one. There is a park.", -1, "There is a park.", 11},
		{"pi is 3.14 ok", -1, "pi is 3.14 ok", 0},
		{"line1\n😀 hi", -1, "😀 hi", 6},
		{"hello world", 5, "hello", 0},
	}
	for _, c := range cases {
		caret := c.caret
		if caret < 0 {
			caret = utf16Len(c.text)
		}
		got, start := currentSentence(c.text, caret)
		if got != c.want || start != c.start {
			t.Errorf("%q: got %q@%d want %q@%d", c.text, got, start, c.want, c.start)
		}
	}
}

func TestSentenceAround(t *testing.T) {
	cases := []struct {
		text  string
		caret string // 光标前的文本，用来算光标位置
		want  string
		start int
	}{
		{"there is an apple in the tree", "there is an apple in", "there is an apple in the tree", 0},
		{"First. there is an apple in the tree. Next one", "First. there is an apple in", "there is an apple in the tree.", 7},
		{"Hello world. Next one", "Hello world.", "Hello world.", 0}, // 光标在句末：不并下一句
		{"Hello world. Next one", "Hello world. ", "Next one", 13},   // 光标在下一句句首
		{"你好世界。再见", "你好", "你好世界。", 0},
		{"line1 here\nline2", "line1", "line1 here", 0},
		{"pi is 3.14 ok. Bye", "pi is", "pi is 3.14 ok.", 0}, // 3.14 不断句
		{"😀 a b c", "😀 a", "😀 a b c", 0},
	}
	for _, c := range cases {
		got, start := sentenceAround(c.text, utf16Len(c.caret))
		if got != c.want || start != c.start {
			t.Errorf("%q|%q: got %q@%d want %q@%d", c.caret, c.text[len(c.caret):], got, start, c.want, c.start)
		}
	}
}

func TestZeroWidthAndBrokenCaret(t *testing.T) {
	// 飞书：光标永远报 0、正文后面挂零宽空格行
	v := "I went home. i has a apple\u200b\n\u200b\n\u200b"
	caret := meaningfulEnd(v)
	got, start := sentenceAround(v, caret)
	if got != "i has a apple" || start != 13 {
		t.Fatalf("got %q@%d", got, start)
	}
	if got, start := sentenceAround("\u200bi\n\u200b", 0); got != "i" || start != 1 {
		t.Fatalf("leading zw: %q@%d", got, start)
	}
}

func TestPreviousSentence(t *testing.T) {
	text := "Yesterday I went to the park. I see a big tree there"
	_, start := sentenceAround(text, utf16Len(text))
	if got := previousSentence(text, start); got != "Yesterday I went to the park." {
		t.Errorf("got %q", got)
	}
	if got := previousSentence("only one", 0); got != "" {
		t.Errorf("first sentence has no context, got %q", got)
	}
	if got := previousSentence("第一行\n第二行", utf16Len("第一行\n")); got != "第一行" {
		t.Errorf("previous line, got %q", got)
	}
}

func TestLooksComposing(t *testing.T) {
	cases := []struct {
		before string
		cjk    bool
		want   bool
	}{
		{"zh'ye'an ", true, true},
		{"s ", true, true},
		{"我想zh", true, true},
		{"I like apple ", true, false},
		{"zh'ye'an ", false, false},
		{"这样吗", true, false},
	}
	for _, c := range cases {
		if got := looksComposing(c.before, c.cjk); got != c.want {
			t.Errorf("%q cjk=%v: got %v", c.before, c.cjk, got)
		}
	}
}

func TestLocateIssue(t *testing.T) {
	s, e, ok := locateIssue("😀 a cat and a dog", "a", 2)
	if !ok || s != 13 || e != 14 {
		t.Fatalf("got %d,%d,%v", s, e, ok)
	}
	if _, _, ok := locateIssue("abc", "x", 1); ok {
		t.Fatal("should miss")
	}
}

func TestTrigger(t *testing.T) {
	tr := newTrigger()
	t0 := time.Unix(0, 0)
	tr.Update(t0, "I go to school", false)
	if _, ok := tr.Ready(t0.Add(300 * time.Millisecond)); ok {
		t.Fatal("too early")
	}
	if s, ok := tr.Ready(t0.Add(700 * time.Millisecond)); !ok || s != "I go to school" {
		t.Fatal("should fire")
	}
	if _, ok := tr.Ready(t0.Add(900 * time.Millisecond)); ok {
		t.Fatal("fire once")
	}
	tr.Update(t0.Add(time.Second), "zh'ye", true)
	if _, ok := tr.Ready(t0.Add(2 * time.Second)); ok {
		t.Fatal("composing waits longer")
	}
	tr.Update(t0.Add(3*time.Second), "Done.", false)
	if _, ok := tr.Ready(t0.Add(3*time.Second + 200*time.Millisecond)); !ok {
		t.Fatal("punct fires fast")
	}
}

func TestPlaceSaved(t *testing.T) {
	work := []Rect{{0, 25, 1440, 875}}
	f := Field{Box: Rect{500, 800, 600, 36}}
	if x, y := placeSaved(f, BubblePos{DX: 300, DY: -140}, work, 560, 130); x != 800 || y != 660 {
		t.Errorf("offset: %d,%d", x, y)
	}
	// 输入框挪到右边，偏移后出界：裁回屏幕内。
	f.Box.X = 1200
	if x, _ := placeSaved(f, BubblePos{DX: 300, DY: -140}, work, 560, 130); x != 880 {
		t.Errorf("clamp: x=%d", x)
	}
}

func TestPlaceUsesContentHeight(t *testing.T) {
	work := []Rect{{0, 25, 1440, 875}}
	// 输入框离顶部只有 90pt：220 高的面板放不下，但 46pt 的胶囊放得下，不该翻到下面。
	f := Field{Box: Rect{100, 115, 400, 30}, HasRect: true}
	_, y, above := placeBubble(f, work, 560, 220, contentHeight(1, 0))
	if !above || y != 115-220 {
		t.Errorf("y=%d above=%v", y, above)
	}
}

func TestEstimateLines(t *testing.T) {
	if n := estimateLines("hello", 8); n != 1 {
		t.Errorf("short: %d", n)
	}
	if n := estimateLines(strings.Repeat("字", 80), 8); n != 3 {
		t.Errorf("80 汉字: %d", n)
	}
	if n := estimateLines("a\nb\nc", 2); n != 2 {
		t.Errorf("cap: %d", n)
	}
}

func TestPlaceBubble(t *testing.T) {
	work := []Rect{{0, 25, 1440, 875}, {1440, 0, 1920, 1080}}
	// 单行框在屏幕顶部：上方放不下，翻到下方。
	f := Field{Box: Rect{100, 30, 400, 30}, HasCaretRect: true, Caret: Rect{200, 35, 1, 18}}
	if x, y, above := placeBubble(f, work, 460, 132, 132); x != 176 || y != 60 || above {
		t.Errorf("flip below: %d,%d above=%v", x, y, above)
	}
	// 副屏右边缘：横向裁进屏幕。
	f = Field{Box: Rect{3200, 900, 150, 30}, HasRect: true}
	if x, y, above := placeBubble(f, work, 460, 132, 132); x != 2900 || y != 768 || !above {
		t.Errorf("clamp right: %d,%d above=%v", x, y, above)
	}
	// 多行大框：放在光标行下方。
	f = Field{Box: Rect{100, 100, 800, 600}, HasCaretRect: true, Caret: Rect{300, 200, 1, 18}}
	if x, y, above := placeBubble(f, work, 460, 132, 132); x != 276 || y != 218 || above {
		t.Errorf("below caret: %d,%d above=%v", x, y, above)
	}
}

// sliceUTF16 按 UTF-16 区间 [from, to) 取子串。
func sliceUTF16(s string, from, to int) string {
	a, b := byteAtUTF16(s, from), byteAtUTF16(s, to)
	if a > b {
		return ""
	}
	return s[a:b]
}

// 飞书：每段末尾有零宽空格，段落之间是换行。
func TestPreviousSentenceSkipsZeroWidth(t *testing.T) {
	v := "Are you there?\u200b\n\u200b\n还在吗\u200b\n\u200b"
	_, start := sentenceAround(v, utf16Len("Are you there?\u200b\n\u200b\n还在吗"))
	if got := previousSentence(v, start); got != "Are you there?" {
		t.Fatalf("前一句 %q", got)
	}
	v = "\u200b\n\u200b\n还在吗"
	_, start = sentenceAround(v, utf16Len(v))
	if got := previousSentence(v, start); got != "" {
		t.Fatalf("只有零宽字符时没有前一句，得到 %q", got)
	}
}

func TestSameAdopted(t *testing.T) {
	cases := []struct {
		sentence, adopted string
		want              bool
	}{
		{"I'm here.", "I'm here.", true},
		{"I'm here. ", "I'm here.", true},
		{"Im here\u200b", "I'm here.", true},
		{"我走了", "I'm here.", false}, // 采用后马上打的下一句
		{"", "I'm here.", false},
	}
	for _, c := range cases {
		if got := sameAdopted(c.sentence, c.adopted); got != c.want {
			t.Errorf("sameAdopted(%q, %q) = %v", c.sentence, c.adopted, got)
		}
	}
	o := Offer{Start: 10, Sentence: "I go home"}
	if got := o.After(Edit{Loc: 12, Len: 2, Expect: "go", Text: "went"}); got != "I went home" {
		t.Fatalf("After 单条：%q", got)
	}
	if got := o.After(Edit{Loc: 10, Len: 9, Expect: "I go home", Text: "I went home."}); got != "I went home." {
		t.Fatalf("After 整句：%q", got)
	}
}
