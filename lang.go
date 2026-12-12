package main

import "unicode"

// Lang 是一种支持的语言。Prompt 给模型看英文名；界面显示中文名。
type Lang struct {
	Code   string
	Prompt string // 给模型的英文名
	Label  string // 界面上的中文名
	script *unicode.RangeTable
	extra  []*unicode.RangeTable // 同一语言的其他文字（日语的假名）
}

var langs = map[string]Lang{
	"zh": {Code: "zh", Prompt: "Simplified Chinese", Label: "中文", script: unicode.Han},
	"en": {Code: "en", Prompt: "English", Label: "英语", script: unicode.Latin},
	"ja": {Code: "ja", Prompt: "Japanese", Label: "日语", script: unicode.Han, extra: []*unicode.RangeTable{unicode.Hiragana, unicode.Katakana}},
	"ko": {Code: "ko", Prompt: "Korean", Label: "韩语", script: unicode.Hangul},
	"fr": {Code: "fr", Prompt: "French", Label: "法语", script: unicode.Latin},
	"de": {Code: "de", Prompt: "German", Label: "德语", script: unicode.Latin},
	"es": {Code: "es", Prompt: "Spanish", Label: "西班牙语", script: unicode.Latin},
}

func langOf(code string) (Lang, bool) {
	l, ok := langs[code]
	return l, ok
}

// writtenIn 判断字符 r 是否属于该语言的文字。
func (l Lang) writtenIn(r rune) bool {
	if unicode.Is(l.script, r) {
		return true
	}
	for _, t := range l.extra {
		if unicode.Is(t, r) {
			return true
		}
	}
	return false
}

// onlyNative 判断句子是否全部用母语文字写成（没有任何目标语成分）。
// 这时只给译文、不给纠错：模型常常逐个词标"换成目标语"，全是噪音。
// 母语和目标语共用文字（比如英语母语学法语）时分不出来，返回 false。
func onlyNative(sentence string, native, target Lang) bool {
	if native.script == target.script && len(native.extra) == 0 && len(target.extra) == 0 {
		return false
	}
	seen := false
	for _, r := range sentence {
		if !unicode.IsLetter(r) {
			continue
		}
		seen = true
		// 中文母语学日语：汉字两边共用，出现假名才算写了日语。
		if !native.writtenIn(r) {
			return false
		}
	}
	return seen
}
