package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"
)

// Coach 负责选模型、失败回退和结果缓存。
type Coach struct {
	settings *Settings

	usage *UsageBook // 记账；nil 时不记（测试）

	mu    sync.Mutex
	cache map[string]Result
	order []string
}

const cacheSize = 128

func newCoach(s *Settings) *Coach {
	return &Coach{settings: s, cache: map[string]Result{}}
}

// cacheKey 是一次请求的身份。首尾空白不影响意思，不算变化（"Hello. " 和 "Hello." 是同一句）。
func cacheKey(target, prev, sentence string) string {
	return target + "\x00" + strings.TrimSpace(prev) + "\x00" + strings.TrimSpace(sentence)
}

// Cached 返回这句话（同样的前一句、同样的目标语）之前的结果（删了又打回来的句子不再请求）。
func (c *Coach) Cached(prev, sentence, target string) (Result, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.cache[cacheKey(target, prev, sentence)]
	return r, ok
}

// MarkAdopted 记一句「刚采用过」：新句子就是模型给的版本，不必再请求检查，也不弹气泡。
func (c *Coach) MarkAdopted(prev, sentence, target string) {
	t := strings.TrimSpace(sentence)
	c.put(Result{Sentence: sentence, Translation: t, Target: target, Context: prev, Done: true, Adopted: true})
}

func (c *Coach) put(r Result) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := cacheKey(r.Target, r.Context, r.Sentence)
	if _, ok := c.cache[k]; !ok {
		c.order = append(c.order, k)
		if len(c.order) > cacheSize {
			delete(c.cache, c.order[0])
			c.order = c.order[1:]
		}
	}
	c.cache[k] = r
}

type callFn func(ctx context.Context, name string, p Profile, key string, onUpdate func(Result)) (Result, Stats, error)

// run 用当前模型调一次；还没出任何内容就失败时，换回退模型再试一次。每次调用都记账。
func (c *Coach) run(ctx context.Context, kind string, cached func() (Result, bool), call callFn, onUpdate func(Result)) (Result, error) {
	if r, ok := cached(); ok {
		return r, nil
	}
	cfg := c.settings.Get()
	names := []string{cfg.Active}
	if cfg.Fallback != "" && cfg.Fallback != cfg.Active {
		names = append(names, cfg.Fallback)
	}
	var lastErr error
	for _, name := range names {
		p, ok := cfg.Profiles[name]
		if !ok {
			continue
		}
		got := false
		res, st, err := call(ctx, name, p, apiKey(name, p), func(r Result) {
			got = true
			if onUpdate != nil {
				onUpdate(r)
			}
		})
		cancelled := err != nil && errors.Is(ctx.Err(), context.Canceled)
		if c.usage != nil {
			c.usage.Record(time.Now(), name, p.Model, kind, st, err, cancelled)
		}
		if err == nil {
			log.Printf("[lingo] %s %s 首字 %dms 共 %dms 入 %d 出 %d：%q → %q（%d 条）", name, kind,
				st.TTFB.Milliseconds(), st.Total.Milliseconds(), st.Usage.Prompt, st.Usage.Completion,
				truncRunes(res.Sentence, 60), truncRunes(res.Translation, 60), len(res.Issues))
			c.put(res)
			return res, nil
		}
		lastErr = fmt.Errorf("%s：%w", name, err)
		log.Printf("[lingo] %v", lastErr)
		if got || ctx.Err() != nil {
			break // 已经出过内容或被取消，不再回退
		}
	}
	if lastErr == nil {
		lastErr = errNoModel
	}
	return Result{}, lastErr
}

var errNoModel = errors.New("还没有配置模型供应商")

// Run 检查一句（翻译 + 纠错）。
func (c *Coach) Run(ctx context.Context, prev, sentence string, native, target Lang, onUpdate func(Result)) (Result, error) {
	return c.run(ctx, "coach",
		func() (Result, bool) { return c.Cached(prev, sentence, target.Code) },
		func(ctx context.Context, name string, p Profile, key string, up func(Result)) (Result, Stats, error) {
			return streamCoach(ctx, name, p, key, prev, sentence, native, target, up)
		}, onUpdate)
}

// Translate 划词翻译：把 text 译成 to，单词附释义（用 native 写）。
func (c *Coach) Translate(ctx context.Context, text string, native, to Lang, onUpdate func(Result)) (Result, error) {
	return c.run(ctx, "translate",
		func() (Result, bool) { return c.Cached("", text, translateKey(to)) },
		func(ctx context.Context, name string, p Profile, key string, up func(Result)) (Result, Stats, error) {
			return streamTranslate(ctx, name, p, key, text, native, to, up)
		}, onUpdate)
}

// missingKey 检查当前模型是否缺 Key（本机地址不需要）。
func missingKey(cfg Config) bool {
	p, ok := cfg.Profiles[cfg.Active]
	if !ok {
		return false
	}
	local := strings.Contains(p.BaseURL, "127.0.0.1") || strings.Contains(p.BaseURL, "localhost")
	return !local && apiKey(cfg.Active, p) == ""
}

// formatIssues 把纠错编码给气泡：每行一条，字段用 \t 分隔（原文、建议、原因）。
func formatIssues(issues []Issue) string {
	clean := strings.NewReplacer("\t", " ", "\n", " ")
	lines := make([]string, 0, len(issues))
	for _, is := range issues {
		lines = append(lines, clean.Replace(is.Original)+"\t"+clean.Replace(is.Suggestion)+"\t"+clean.Replace(is.Reason))
	}
	return strings.Join(lines, "\n")
}

// runCheck 用几句测试句把每个模型调一遍，打印延迟和结果。用法：lingobubble --check [profile...]
func runCheck(args []string) int {
	cfg, err := loadConfig()
	if err != nil {
		fmt.Println("读配置失败：", err)
		return 1
	}
	fmt.Println("配置：", configPath())
	names := args
	if len(names) == 0 {
		names = []string{cfg.Active}
		if cfg.Fallback != "" {
			names = append(names, cfg.Fallback)
		}
	}
	native, _ := langOf(cfg.Native)
	target, _ := langOf(cfg.Target)
	fmt.Printf("语言：母语 %s → 目标语 %s\n", native.Label, target.Label)
	if len(cfg.Profiles) == 0 {
		fmt.Println("\n还没有配置模型供应商：在配置文件的 profiles 里添加（菜单「配置 → 配置说明」有示例）")
		return 1
	}
	samples := checkSamples[cfg.Target]
	if len(samples) == 0 {
		samples = []string{"我明天要去开会"}
	}
	code := 0
	for _, name := range names {
		p, ok := cfg.Profiles[name]
		if !ok {
			fmt.Printf("\n== %s：配置里没有\n", name)
			code = 1
			continue
		}
		key := apiKey(name, p)
		fmt.Printf("\n== %s  %s  %s  Key:%v\n", name, p.BaseURL, p.Model, key != "")
		for _, s := range samples {
			prev, s, _ := strings.Cut(s, "||")
			if s == "" {
				prev, s = "", prev
			}
			res, st, err := streamCoach(context.Background(), name, p, key, prev, s, native, target, nil)
			if err != nil {
				fmt.Printf("  ✗ %q：%v\n", s, err)
				code = 1
				continue
			}
			if prev != "" {
				fmt.Printf("  （前一句：%q）\n", prev)
			}
			out := res.Translation
			if res.Unclear {
				out = "（看不懂）"
			}
			fmt.Printf("  ✓ 首字 %4dms 共 %4dms 入 %d 出 %d  %q\n      → %s\n", st.TTFB.Milliseconds(), st.Total.Milliseconds(),
				st.Usage.Prompt, st.Usage.Completion, s, out)
			for _, is := range res.Issues {
				fmt.Printf("      · [%s] %s → %s（%s）@%d-%d\n", is.Type, is.Original, is.Suggestion, is.Reason, is.Start, is.End)
			}
		}
		// 划词翻译：单词（带释义）和一句外语 → 母语
		for _, s := range []string{"serendipity", "The quick brown fox jumps over the lazy dog."} {
			res, st, err := streamTranslate(context.Background(), name, p, key, s, native, native, nil)
			if err != nil {
				fmt.Printf("  ✗ 翻译 %q：%v\n", s, err)
				code = 1
				continue
			}
			fmt.Printf("  ✓ 翻译 首字 %4dms 共 %4dms 入 %d 出 %d  %q\n      → %s", st.TTFB.Milliseconds(), st.Total.Milliseconds(),
				st.Usage.Prompt, st.Usage.Completion, s, res.Translation)
			if res.Dict != "" {
				fmt.Printf("（%s）", res.Dict)
			}
			fmt.Println()
		}
	}
	return code
}

// checkSamples 是 --check 用的样例：混写、典型错误、纯母语、正确句。
var checkSamples = map[string][]string{
	// "前一句||当前句" 表示带上下文
	"en": {"I go to 公园 yesterday with my friend", "She don't like apple.", "我明天要去开会", "This is a good idea.",
		"Yesterday I went to the park.||I see a big tree there", "There is an apple in the tree", "I want to study hard", "阿斯蒂芬"},
	"ja": {"昨日友達と公园に行きます", "私は学生ですです。", "我明天要去开会", "これはいい考えです。"},
	"ko": {"어제 친구랑 公园에 가요", "我明天要去开会", "좋은 생각이에요."},
}

func hasFlag(name string) (rest []string, ok bool) {
	for i, a := range os.Args[1:] {
		if a == name {
			return os.Args[i+2:], true
		}
	}
	return nil, false
}
