package main

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 本文件里的偏移一律是 UTF-16 码元，与 macOS AX（CFString）和 Windows UIA 一致。
// Go 字符串按字节存储，这里集中做换算，别的地方不要直接拿 AX 偏移去切 Go 字符串。

// utf16Len 返回 s 的 UTF-16 长度。
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16Width(r)
	}
	return n
}

func utf16Width(r rune) int {
	if r >= 0x10000 {
		return 2
	}
	return 1
}

// byteAtUTF16 把 UTF-16 偏移换成字节下标；落在代理对中间时取该字符之后，超出范围时截到两端。
func byteAtUTF16(s string, u int) int {
	if u <= 0 {
		return 0
	}
	acc := 0
	for i, r := range s {
		if acc >= u {
			return i
		}
		acc += utf16Width(r)
	}
	return len(s)
}

const maxSentenceRunes = 120

// isHardStop 是一定断句的字符。
func isHardStop(r rune) bool {
	switch r {
	case '。', '！', '？', '；', '!', '?', ';', '\n', '\r':
		return true
	}
	return false
}

// currentSentence 取光标前的当前句：往前找到句末标点、换行，或满 120 字为止。
// 光标前紧挨着的句末标点和空白算作当前句的一部分（"There is a park.|" 取整句）。
// start 是句子在 text 里的 UTF-16 起点。
func currentSentence(text string, caret int) (sentence string, start int) {
	before := text[:byteAtUTF16(text, caret)]

	// 先跳过结尾的标点和空白，它们属于当前句。
	end := len(before)
	i := end
	for i > 0 {
		r, size := utf8.DecodeLastRuneInString(before[:i])
		if isHardStop(r) || r == '.' || unicode.IsSpace(r) {
			i -= size
			continue
		}
		break
	}

	// 再往前找上一个断句点。
	cut := 0
	runes := 0
	for j := i; j > 0; {
		r, size := utf8.DecodeLastRuneInString(before[:j])
		if isHardStop(r) {
			cut = j
			break
		}
		// 英文句点只有后面跟空白才算句末，避开 3.14、e.g.、U.S.。
		if r == '.' && j < len(before) {
			next, _ := utf8.DecodeRuneInString(before[j:])
			if unicode.IsSpace(next) {
				cut = j
				break
			}
		}
		runes++
		if runes >= maxSentenceRunes {
			cut = j - size
			break
		}
		j -= size
	}

	s := before[cut:end]
	trimmed := strings.TrimLeftFunc(s, unicode.IsSpace)
	cut += len(s) - len(trimmed)
	return trimmed, utf16Len(before[:cut])
}

// isZeroWidth：零宽空格这类不可见字符（飞书等富文本编辑器会在正文里塞），取句时当空白去掉。
func isZeroWidth(r rune) bool { return r == '\u200b' || r == '\ufeff' || r == '\u2060' }

func isBlank(r rune) bool { return unicode.IsSpace(r) || isZeroWidth(r) }

// trimBlankEdges 去掉句子首尾的空白和零宽字符，同时把起点（UTF-16）往后挪过去掉的前缀。
func trimBlankEdges(s string, start int) (string, int) {
	t := strings.TrimLeftFunc(s, isBlank)
	start += utf16Len(s[:len(s)-len(t)])
	return strings.TrimRightFunc(t, isZeroWidth), start
}

// meaningfulEnd 返回去掉末尾空白和零宽字符后的长度（UTF-16）：光标位置不可信时当作光标。
func meaningfulEnd(text string) int {
	return utf16Len(strings.TrimRightFunc(text, isBlank))
}

// sentenceAround 取光标所在的整句：光标前用 currentSentence 往前找句首，光标后往后找到句末。
// 在句子中间改词时模型才看得到后半句的语境（"an apple in| the tree" 不会再被建议成 inside）。
// 光标正好在句末标点之后时，后面是下一句，不并进来。start 是句子在 text 里的 UTF-16 起点。
func sentenceAroundRaw(text string, caret int) (sentence string, start int) {
	before, start := currentSentence(text, caret)
	after := text[byteAtUTF16(text, caret):]
	trimmed := strings.TrimRightFunc(before, unicode.IsSpace)
	if r, _ := utf8.DecodeLastRuneInString(trimmed); trimmed != "" && (isHardStop(r) || r == '.') {
		// 光标紧贴句末标点（"world.|"）：就是这一句。
		// 隔着空白且后面还有字（"world. |Next"）：光标在下一句句首，取后面那句。
		line, _, _ := strings.Cut(after, "\n")
		if trimmed == before || strings.TrimSpace(line) == "" {
			return before, start
		}
		before = ""
	}
	end := len(after)
	runes := 0
	for i, r := range after {
		if r == '\n' || r == '\r' {
			end = i // 换行不属于这句
			break
		}
		size := utf8.RuneLen(r)
		if isHardStop(r) {
			end = i + size // 句末标点算这句的
			break
		}
		if r == '.' {
			if next, _ := utf8.DecodeRuneInString(after[i+size:]); i+size == len(after) || unicode.IsSpace(next) {
				end = i + size
				break
			}
		}
		runes++
		if runes >= maxSentenceRunes {
			end = i + size
			break
		}
	}
	tail := strings.TrimRightFunc(after[:end], unicode.IsSpace)
	if before == "" {
		tail = strings.TrimLeftFunc(tail, unicode.IsSpace)
		// 光标前没有内容（在句首）：起点就是光标后第一个非空白字符。
		skipped := len(after[:end]) - len(strings.TrimLeftFunc(after[:end], unicode.IsSpace))
		start = caret + utf16Len(after[:skipped])
	}
	return before + tail, start
}

// previousSentence 取 start（当前句起点，UTF-16）之前的那一句，作为发给模型的上下文。没有就返回空。
func previousSentence(text string, start int) string {
	blank := func(r rune) bool { return unicode.IsSpace(r) || isZeroWidth(r) }
	before := strings.TrimRightFunc(text[:byteAtUTF16(text, start)], blank)
	if before == "" {
		return "" // 前面只有空白和零宽字符（飞书每段末尾都有）：没有前一句
	}
	s, _ := currentSentence(before, utf16Len(before))
	return strings.TrimFunc(s, blank)
}

// sentenceAround 取光标所在的整句（见 sentenceAroundRaw），再去掉首尾的零宽字符。
func sentenceAround(text string, caret int) (string, int) {
	return trimBlankEdges(sentenceAroundRaw(text, caret))
}

// textBeforeCaret 返回光标前的文本。
func textBeforeCaret(text string, caret int) string {
	return text[:byteAtUTF16(text, caret)]
}

var (
	// 带音节分隔符的拼音：zh'ye'an、ji'x
	pinyinWithQuote = regexp.MustCompile(`[a-z]+(?:'[a-z]*)+ ?$`)
	// 结尾一小段小写字母（可带一个空格）
	shortLowerTail = regexp.MustCompile(`[a-z]{1,6} ?$`)
)

// looksComposing 判断光标前是否还是输入法未上屏的拼音（组字中）。
// AX 读到的值里会带着组字中的拼音（实测 "zh'ye'an "），不能拿去翻译。
// 只是启发式：中文输入法下的 Shift 英文也可能被误判，所以调用方只用它拉长等待，不永久丢弃。
func looksComposing(before string, cjkIME bool) bool {
	if !cjkIME || before == "" {
		return false
	}
	if pinyinWithQuote.MatchString(before) {
		return true
	}
	loc := shortLowerTail.FindStringIndex(before)
	if loc == nil {
		return false
	}
	if loc[0] == 0 {
		return true // 整段只有一小截小写字母
	}
	prev, _ := utf8.DecodeLastRuneInString(before[:loc[0]])
	// 紧贴在汉字后面的一截小写字母，多半是正在拼的下一个词。
	return unicode.Is(unicode.Han, prev)
}

// hasWords 判断句子里有没有值得送去检查的内容（字母或汉字）。
func hasWords(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func isLatinWordRune(r rune) bool {
	return r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

// wordBounded 判断 s[a:b] 是否是完整的词：英文开头/结尾两侧不能紧挨着英文字母或数字（"a" 不匹配 "cat" 里的 a）；汉字没有词边界，不限制。
func wordBounded(s string, a, b int) bool {
	first, _ := utf8.DecodeRuneInString(s[a:])
	last, _ := utf8.DecodeLastRuneInString(s[:b])
	if isLatinWordRune(first) && a > 0 {
		if prev, _ := utf8.DecodeLastRuneInString(s[:a]); isLatinWordRune(prev) {
			return false
		}
	}
	if isLatinWordRune(last) && b < len(s) {
		if next, _ := utf8.DecodeRuneInString(s[b:]); isLatinWordRune(next) {
			return false
		}
	}
	return true
}

// locateIssue 在句子里找第 occurrence 次（从 1 起）出现的 original，返回 UTF-16 区间。
// 模型数不准字符位置，span 由这里本地算，不信任模型给的偏移。
func locateIssue(sentence, original string, occurrence int) (start, end int, ok bool) {
	if original == "" {
		return 0, 0, false
	}
	if occurrence < 1 {
		occurrence = 1
	}
	from := 0
	for n := 1; ; n++ {
		i := strings.Index(sentence[from:], original)
		if i < 0 {
			return 0, 0, false
		}
		at := from + i
		if !wordBounded(sentence, at, at+len(original)) {
			from = at + 1
			n--
			continue
		}
		if n == occurrence {
			s := utf16Len(sentence[:at])
			return s, s + utf16Len(original), true
		}
		from = at + len(original)
	}
}
