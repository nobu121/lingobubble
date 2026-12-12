package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// 输出用逐行的竖线格式而不是 JSON：可以边流边解析，坏一行只丢一行。
//
//	T|There is a park.
//	I|word|公园|1|park|名词换英文
//
// 提示词用英文写（各家模型都最稳），语言名和原因用什么语言写按配置填进去。
const promptTemplate = `You coach a native {NATIVE} speaker writing {TARGET}. Work on the Sentence line only; Context (if any) is just for tense and meaning.
Output:
T|<natural, correct {TARGET} version with proper ending punctuation; translate any {NATIVE}; unchanged if already correct>
then up to 3 real errors, one per line:
I|<word|article|preposition|plural|tense|unnatural|spelling|grammar>|<shortest exact span from the Sentence>|<occurrence, usually 1>|<replacement>|<reason in {NATIVE}, max 15 chars>
Use word for {NATIVE} words to replace. No I lines if all {NATIVE} or nothing wrong. The user may still be typing: never flag a sentence as unfinished.
If the Sentence has no clear meaning (random characters, keyboard mashing), output only: U|
Output nothing else.`

// userMessage 拼发给模型的内容：有前一句时作为上下文附上。
func userMessage(prev, sentence string) string {
	if prev == "" {
		return "Sentence: " + sentence
	}
	return "Context: " + prev + "\nSentence: " + sentence
}

func systemPrompt(native, target Lang) string {
	return strings.NewReplacer("{NATIVE}", native.Prompt, "{TARGET}", target.Prompt).Replace(promptTemplate)
}

var issueTypes = map[string]bool{
	"word": true, "article": true, "preposition": true, "plural": true,
	"tense": true, "unnatural": true, "spelling": true, "grammar": true,
}

const maxIssues = 3

type Issue struct {
	Type       string
	Original   string
	Suggestion string
	Reason     string
	Start, End int // 在句子里的 UTF-16 区间，本地算出
}

type Result struct {
	Sentence    string
	Target      string // 目标语代码；切换目标语后旧结果作废
	Context     string // 请求时附带的前一句；前一句改了结果也作废
	Dict        string // 划词翻译单词时的释义
	Adopted     bool   // 用户刚采用过的版本：不再检查，也不显示气泡
	Translation string
	Issues      []Issue
	Unclear     bool // 模型看不懂这句（乱打的字）：气泡提示换个说法，不给采用
	Done        bool
}

type Stats struct {
	Profile  string
	Model    string
	TTFB     time.Duration // 第一个正文字符到达
	Total    time.Duration
	Usage    Usage // 接口返回的 token 用量
	HasUsage bool  // 接口没给用量时为 false（比如被取消的请求）
}

// parseOutput 解析模型输出（可以是流到一半的文本）。
// 没换行的最后一行：T 行照样显示（译文边流边出），I 行等写完整再用。
func parseOutput(text, sentence string, native, target Lang, final bool) Result {
	res := Result{Sentence: sentence, Target: target.Code, Done: final}
	wantIssues := !onlyNative(sentence, native, target)
	lines := strings.Split(text, "\n")
	seen := map[string]bool{}
	for i, line := range lines {
		complete := final || i < len(lines)-1
		line = strings.TrimSpace(line)
		tag, rest, ok := strings.Cut(line, "|")
		if !ok {
			continue
		}
		switch strings.TrimSpace(tag) {
		case "T":
			t := strings.TrimSpace(rest)
			if res.Translation != "" || res.Unclear {
				continue
			}
			// 模型有时不按约定输出 U|，而是把解释套进尖括号当译文（「<The text … has no clear meaning…>」）：
			// 尖括号开头的先不显示，整行出完后当成看不懂。
			if strings.HasPrefix(t, "<") {
				if complete {
					res.Unclear = true
				}
				continue
			}
			res.Translation = t
		case "U":
			if res.Translation == "" {
				res.Unclear = true
			}
		case "I":
			if !wantIssues || !complete || len(res.Issues) >= maxIssues {
				continue
			}
			if is, ok := parseIssue(rest, sentence); ok && !seen[is.Original] {
				seen[is.Original] = true
				res.Issues = append(res.Issues, is)
			}
		}
	}
	return res
}

func parseIssue(rest, sentence string) (Issue, bool) {
	f := strings.SplitN(rest, "|", 5)
	if len(f) < 5 {
		return Issue{}, false
	}
	for i := range f {
		f[i] = strings.TrimSpace(f[i])
	}
	is := Issue{Type: strings.ToLower(f[0]), Original: f[1], Suggestion: f[3], Reason: f[4]}
	if is.Type == "chinglish" {
		is.Type = "unnatural"
	}
	if !issueTypes[is.Type] {
		is.Type = "grammar"
	}
	if is.Original == "" || is.Suggestion == "" || is.Original == is.Suggestion {
		return Issue{}, false
	}
	nth, _ := strconv.Atoi(f[2])
	// 模型数的"第几次"不可靠（实测同一句给过 2 和 4），找不到就退回第一次出现。
	start, end, ok := locateIssue(sentence, is.Original, nth)
	if !ok && nth != 1 {
		start, end, ok = locateIssue(sentence, is.Original, 1)
	}
	if !ok {
		return Issue{}, false // 摘的原文不在句子里：模型编的，丢掉
	}
	is.Start, is.End = start, end
	if redundantIssue(sentence, is) {
		return Issue{}, false
	}
	return is, true
}

// redundantIssue：建议只是在原文前后补上句子里本来就紧挨着的内容（模型以为句子没写完，
// 「want to study」→「want to study hard」而后面就是 hard），采用了反而重复，丢掉。
func redundantIssue(sentence string, is Issue) bool {
	before := sentence[:byteAtUTF16(sentence, is.Start)]
	after := sentence[byteAtUTF16(sentence, is.End):]
	if add, ok := strings.CutPrefix(is.Suggestion, is.Original); ok {
		if add = strings.TrimSpace(add); add != "" && strings.HasPrefix(strings.TrimSpace(after), add) {
			return true
		}
	}
	if add, ok := strings.CutSuffix(is.Suggestion, is.Original); ok {
		if add = strings.TrimSpace(add); add != "" && strings.HasSuffix(strings.TrimSpace(before), add) {
			return true
		}
	}
	return false
}

// streamChat 调一次 OpenAI 兼容接口（流式）：每收到新正文就把累计文本交给 onText。
// 请求末尾带上用量（stream_options.include_usage），拿到就记在 Stats 里。
func streamChat(ctx context.Context, name string, p Profile, key, system, user string, maxTokens int, onText func(string)) (string, Stats, error) {
	st := Stats{Profile: name, Model: p.Model}
	timeout := time.Duration(p.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	body := map[string]any{
		"model":          p.Model,
		"temperature":    0,
		"max_tokens":     maxTokens,
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
	}
	for k, v := range p.Extra {
		if v == nil {
			delete(body, k) // extra 里写 null 可以去掉默认参数（比如不支持 stream_options 的服务）
			continue
		}
		body[k] = v
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.BaseURL, "/")+"/chat/completions", bytes.NewReader(b))
	if err != nil {
		return "", st, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}

	t0 := time.Now()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", st, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return "", st, fmt.Errorf("HTTP %d：%s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	var text strings.Builder
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens        int `json:"prompt_tokens"`
				CompletionTokens    int `json:"completion_tokens"`
				PromptTokensDetails struct {
					CachedTokens int `json:"cached_tokens"`
				} `json:"prompt_tokens_details"`
			} `json:"usage"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		if chunk.Error != nil {
			return "", st, errors.New(chunk.Error.Message)
		}
		if u := chunk.Usage; u != nil && (u.PromptTokens > 0 || u.CompletionTokens > 0) {
			st.Usage = Usage{Prompt: u.PromptTokens, Completion: u.CompletionTokens, Cached: u.PromptTokensDetails.CachedTokens}
			st.HasUsage = true
		}
		if len(chunk.Choices) == 0 || chunk.Choices[0].Delta.Content == "" {
			continue
		}
		if st.TTFB == 0 {
			st.TTFB = time.Since(t0)
		}
		text.WriteString(chunk.Choices[0].Delta.Content)
		if onText != nil {
			onText(text.String())
		}
	}
	st.Total = time.Since(t0)
	if err := sc.Err(); err != nil {
		return text.String(), st, err
	}
	return text.String(), st, nil
}

// streamCoach 检查一句（翻译 + 纠错），每收到新内容就回调 onUpdate。
func streamCoach(ctx context.Context, name string, p Profile, key, prev, sentence string, native, target Lang, onUpdate func(Result)) (Result, Stats, error) {
	parse := func(text string, final bool) Result {
		r := parseOutput(text, sentence, native, target, final)
		r.Context = prev
		return r
	}
	var onText func(string)
	if onUpdate != nil {
		onText = func(t string) { onUpdate(parse(t, false)) }
	}
	// 一句（≤120 字）的译文 + 最多 3 条纠错，200 足够；只是上限，防止偶尔失控长篇输出
	text, st, err := streamChat(ctx, name, p, key, systemPrompt(native, target), userMessage(prev, sentence), 200, onText)
	if err != nil {
		return Result{}, st, err
	}
	res := parse(text, true)
	if res.Translation == "" && !res.Unclear {
		return res, st, fmt.Errorf("模型没有按格式输出：%q", truncRunes(text, 80))
	}
	return res, st, nil
}

// 划词翻译：只翻译，不纠错。单词或短语多给一行释义。
const translateTemplate = `Translate the text into {TO}. Reply with "T|" followed by the translation, keeping line breaks. If the text is a word or a phrase of at most 3 words, add a second line: "D|" followed by its part of speech and a brief meaning in {NATIVE}, max 20 chars. Output nothing else.`

// parseTranslation 解析翻译输出：T| 之后到 D| 之前都是译文（可以多行）。
func parseTranslation(text, source, to string, final bool) Result {
	res := Result{Sentence: source, Target: to, Done: final}
	body := strings.TrimSpace(text)
	t, ok := strings.CutPrefix(body, "T|")
	if !ok {
		return res
	}
	if i := strings.Index(t, "\nD|"); i >= 0 {
		res.Dict = strings.TrimSpace(t[i+3:])
		t = t[:i]
	} else if !final {
		// 还在流：最后一行可能是写到一半的 "D"
		if j := strings.LastIndex(t, "\n"); j >= 0 && strings.HasPrefix(strings.TrimSpace(t[j+1:]), "D") {
			t = t[:j]
		}
	}
	res.Translation = stripAngles(strings.TrimSpace(t))
	res.Dict = stripAngles(res.Dict)
	return res
}

// stripAngles：模型偶尔把格式说明里的 <占位> 连尖括号一起抄出来，去掉整体包住的尖括号。
func stripAngles(s string) string {
	if len(s) >= 2 && strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">") {
		return strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

// translateMaxTokens：译文长度和原文差不多，按选中字数的 2 倍 + 100 给上限（200–4000）；
// 原来固定 1200，选了长段会被截断。
func translateMaxTokens(text string) int {
	return min(max(utf8.RuneCountInString(text)*2+100, 200), 4000)
}

// translateKey 区分翻译和纠错的缓存。
func translateKey(to Lang) string { return "tr-" + to.Code }

// streamTranslate 把 text 翻译成 to，释义用 native 写。
func streamTranslate(ctx context.Context, name string, p Profile, key, text string, native, to Lang, onUpdate func(Result)) (Result, Stats, error) {
	system := strings.NewReplacer("{TO}", to.Prompt, "{NATIVE}", native.Prompt).Replace(translateTemplate)
	var onText func(string)
	if onUpdate != nil {
		onText = func(t string) { onUpdate(parseTranslation(t, text, translateKey(to), false)) }
	}
	out, st, err := streamChat(ctx, name, p, key, system, text, translateMaxTokens(text), onText)
	if err != nil {
		return Result{}, st, err
	}
	res := parseTranslation(out, text, translateKey(to), true)
	if res.Translation == "" {
		return res, st, fmt.Errorf("模型没有按格式输出：%q", truncRunes(out, 80))
	}
	return res, st, nil
}

func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
