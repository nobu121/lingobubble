package main

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Offer 是气泡上当前可采用的结果，以及它对应输入框里的哪一段。
type Offer struct {
	Pid      int    // 输入框所属进程；替换时焦点必须还在它上面
	Start    int    // 句子在整段文本里的起点（UTF-16）
	Sentence string // 当时的原句
	Res      Result
	Compose  bool // 结果属于语泡输入框：采用时改自己的输入框，不走 AX
}

// Edit 是一次替换：把 [Loc, Loc+Len) 从 Expect 换成 Text（UTF-16 偏移）。
type Edit struct {
	Loc, Len     int
	Expect, Text string
}

// Whole 返回整句采用的替换：原句换成模型给的版本，保留原句末尾的空白。
// 模型有时第一行原样照抄、却在纠错里标了问题（实测 "an apple in the tree" 标 in→on），
// 这时把各条纠错套到原句上当作整句版本。都没问题时没有可采用的。
func (o Offer) Whole() (Edit, bool) {
	t := strings.TrimSpace(o.Res.Translation)
	if t == strings.TrimSpace(o.Sentence) && len(o.Res.Issues) > 0 {
		t = strings.TrimSpace(applyIssues(o.Sentence, o.Res.Issues))
	}
	if t == "" || t == strings.TrimSpace(o.Sentence) {
		return Edit{}, false
	}
	trimmed := strings.TrimRightFunc(o.Sentence, unicode.IsSpace)
	t += o.Sentence[len(trimmed):]
	return Edit{Loc: o.Start, Len: utf16Len(o.Sentence), Expect: o.Sentence, Text: t}, true
}

// Issue 返回只改第 i 条纠错（从 0 起）的替换。
func (o Offer) Issue(i int) (Edit, bool) {
	if i < 0 || i >= len(o.Res.Issues) {
		return Edit{}, false
	}
	is := o.Res.Issues[i]
	text := padSuggestion(o.Sentence, is.Start, is.End, is.Suggestion)
	return Edit{Loc: o.Start + is.Start, Len: is.End - is.Start, Expect: is.Original, Text: text}, true
}

// After 返回采用 e 之后这一句变成什么样（e 必须是这个 Offer 给出的）。
func (o Offer) After(e Edit) string {
	from := e.Loc - o.Start
	a, b := byteAtUTF16(o.Sentence, from), byteAtUTF16(o.Sentence, from+e.Len)
	return o.Sentence[:a] + e.Text + o.Sentence[b:]
}

// sameAdopted：读回来的句子和刚换上去的是不是同一句。粘贴后读回的文字常差一点
// （空格、标点、零宽字符），忽略这些再比；接着打的新句子不算。
func sameAdopted(sentence, adopted string) bool {
	norm := func(s string) string {
		var b strings.Builder
		for _, r := range strings.ToLower(s) {
			if unicode.IsSpace(r) || unicode.IsPunct(r) || isZeroWidth(r) {
				continue
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	n := norm(sentence)
	return n != "" && n == norm(adopted)
}

// applyIssues 把各条纠错按位置从后往前套到句子上（重叠的跳过）。
func applyIssues(sentence string, issues []Issue) string {
	sorted := slices.Clone(issues)
	slices.SortFunc(sorted, func(a, b Issue) int { return b.Start - a.Start })
	out := sentence
	limit := utf16Len(sentence) + 1
	for _, is := range sorted {
		if is.End > limit {
			continue // 和后面已替换的那条重叠
		}
		a, b := byteAtUTF16(out, is.Start), byteAtUTF16(out, is.End)
		out = out[:a] + padSuggestion(sentence, is.Start, is.End, is.Suggestion) + out[b:]
		limit = is.Start
	}
	return out
}

// padSuggestion 在英文建议紧贴英文字母时补空格："I go to公园" 里换「公园」→ "to the park"。
func padSuggestion(sentence string, start, end int, sugg string) string {
	if sugg == "" {
		return sugg
	}
	before := sentence[:byteAtUTF16(sentence, start)]
	after := sentence[byteAtUTF16(sentence, end):]
	first, _ := utf8.DecodeRuneInString(sugg)
	last, _ := utf8.DecodeLastRuneInString(sugg)
	if prev, _ := utf8.DecodeLastRuneInString(before); before != "" && isLatinWordRune(prev) && isLatinWordRune(first) {
		sugg = " " + sugg
	}
	if next, _ := utf8.DecodeRuneInString(after); after != "" && isLatinWordRune(next) && isLatinWordRune(last) {
		sugg += " "
	}
	return sugg
}

// adoptMessage 把 ax_replace 的返回值翻成给用户看的提示。
func adoptMessage(code int) string {
	switch code {
	case 0, 1:
		return "已替换 · " + undoKey + " 可撤销"
	case -1:
		return "输入框已不在焦点上，没有替换"
	case -2:
		return "文字已经改动，没有替换"
	default:
		return "这个 App 不支持自动替换"
	}
}
