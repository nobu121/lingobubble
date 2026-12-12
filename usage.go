package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Usage 是一次请求的 token 用量（接口返回的）。
type Usage struct {
	Prompt     int `json:"prompt"`
	Completion int `json:"completion"`
	Cached     int `json:"cached"` // 输入里命中缓存的部分（已含在 Prompt 里）
}

// Bucket 是某天、某个模型、某种用途的累计。
type Bucket struct {
	Requests   int   `json:"requests"`   // 拿到结果的请求
	Failed     int   `json:"failed"`     // 出错的请求
	Cancelled  int   `json:"cancelled"`  // 用户接着打字被取消的请求（接口没给用量，可能已经计费）
	Prompt     int64 `json:"prompt"`     // 输入 token
	Completion int64 `json:"completion"` // 输出 token
	Cached     int64 `json:"cached"`     // 输入里命中缓存的 token
}

func (b *Bucket) add(o Bucket) {
	b.Requests += o.Requests
	b.Failed += o.Failed
	b.Cancelled += o.Cancelled
	b.Prompt += o.Prompt
	b.Completion += o.Completion
	b.Cached += o.Cached
}

func (b Bucket) total() int64 { return b.Prompt + b.Completion }

// Price 是模型单价（每百万 token），配在 profile 里；不配就不显示花费。
type Price struct {
	Input    float64 `json:"input"`            // 每百万输入 token
	Output   float64 `json:"output"`           // 每百万输出 token
	Cached   float64 `json:"cached,omitempty"` // 每百万缓存命中的输入 token；不填按 input 算
	Currency string  `json:"currency,omitempty"`
}

func (p Price) cost(b Bucket) float64 {
	cached := p.Cached
	if cached == 0 {
		cached = p.Input
	}
	return (float64(b.Prompt-b.Cached)*p.Input + float64(b.Cached)*cached + float64(b.Completion)*p.Output) / 1e6
}

// UsageBook 记账：日期（2006-01-02）→「profile|model|用途」→ 累计。存在配置目录的 usage.json。
type UsageBook struct {
	mu   sync.Mutex
	path string
	Days map[string]map[string]*Bucket `json:"days"`
}

func usagePath() string { return filepath.Join(filepath.Dir(configPath()), "usage.json") }

func loadUsage(path string) *UsageBook {
	u := &UsageBook{path: path, Days: map[string]map[string]*Bucket{}}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, u)
		if u.Days == nil {
			u.Days = map[string]map[string]*Bucket{}
		}
	}
	return u
}

// Record 记一次请求。kind 是用途：coach（输入纠错）/ translate（划词翻译）。
func (u *UsageBook) Record(now time.Time, profile, model, kind string, st Stats, err error, cancelled bool) {
	var b Bucket
	switch {
	case cancelled:
		b.Cancelled = 1
	case err != nil:
		b.Failed = 1
	default:
		b.Requests = 1
	}
	if st.HasUsage {
		b.Prompt, b.Completion, b.Cached = int64(st.Usage.Prompt), int64(st.Usage.Completion), int64(st.Usage.Cached)
	}
	u.mu.Lock()
	day := now.Format("2006-01-02")
	if u.Days[day] == nil {
		u.Days[day] = map[string]*Bucket{}
	}
	k := profile + "|" + model + "|" + kind
	if u.Days[day][k] == nil {
		u.Days[day][k] = &Bucket{}
	}
	u.Days[day][k].add(b)
	data, _ := json.MarshalIndent(u, "", "  ")
	path := u.path
	u.mu.Unlock()
	if path != "" {
		tmp := path + ".tmp"
		if os.WriteFile(tmp, data, 0o600) == nil {
			_ = os.Rename(tmp, path)
		}
	}
}

// Sum 汇总 [from, to] 日期范围（含两端，格式 2006-01-02）里的用量；byKey 是按「profile|model|用途」分开的。
func (u *UsageBook) Sum(from, to string) (all Bucket, byKey map[string]Bucket) {
	u.mu.Lock()
	defer u.mu.Unlock()
	byKey = map[string]Bucket{}
	for day, m := range u.Days {
		if day < from || day > to {
			continue
		}
		for k, b := range m {
			all.add(*b)
			x := byKey[k]
			x.add(*b)
			byKey[k] = x
		}
	}
	return all, byKey
}

// costOf 按配置里的单价算花费；有任何一项没配单价就返回 ok=false。
func costOf(cfg Config, byKey map[string]Bucket) (total float64, currency string, ok bool) {
	ok = len(byKey) > 0
	for k, b := range byKey {
		profile, _, _ := strings.Cut(k, "|")
		p := cfg.Profiles[profile].Price
		if p == nil {
			if b.total() > 0 {
				ok = false
			}
			continue
		}
		total += p.cost(b)
		if p.Currency != "" {
			currency = p.Currency
		}
	}
	return total, currency, ok
}

// fmtTokens：1234 → 1.2k，1234567 → 1.23M。
func fmtTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

// usageLine 是菜单里的一行，比如「今天 23 次 · 12.3k tokens · ≈¥0.02」（入 / 出的明细看 --usage）。
func usageLine(label string, cfg Config, all Bucket, byKey map[string]Bucket) string {
	n := all.Requests + all.Failed + all.Cancelled
	if n == 0 {
		return label + "：还没有请求"
	}
	s := fmt.Sprintf("%s %d 次 · %s tokens", label, n, fmtTokens(all.total()))
	if c, cur, ok := costOf(cfg, byKey); ok {
		if cur == "" {
			cur = "$"
		}
		s += fmt.Sprintf(" · ≈%s%.2f", cur, c)
	}
	return s
}

// usageSummary 返回菜单里「今天」「本月」两行。
func usageSummary(u *UsageBook, cfg Config, now time.Time) (today, month string) {
	d := now.Format("2006-01-02")
	all, by := u.Sum(d, d)
	today = usageLine("今天", cfg, all, by)
	m := now.Format("2006-01")
	all, by = u.Sum(m+"-01", m+"-31")
	month = usageLine("本月", cfg, all, by)
	return
}

// runUsage 打印最近 N 天（默认 30）的用量明细。用法：lingobubble --usage [天数]
func runUsage(args []string) int {
	cfg, err := loadConfig()
	if err != nil {
		fmt.Println("读配置失败：", err)
		return 1
	}
	days := 30
	if len(args) > 0 {
		fmt.Sscan(args[0], &days)
	}
	u := loadUsage(usagePath())
	now := time.Now()
	from := now.AddDate(0, 0, -days+1).Format("2006-01-02")
	all, by := u.Sum(from, now.Format("2006-01-02"))
	fmt.Printf("最近 %d 天（%s 起），记录在 %s\n\n", days, from, usagePath())
	keys := make([]string, 0, len(by))
	for k := range by {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Printf("%-40s %6s %6s %6s %10s %10s %10s\n", "模型 | 用途", "成功", "失败", "取消", "输入", "输出", "缓存命中")
	for _, k := range keys {
		b := by[k]
		fmt.Printf("%-40s %6d %6d %6d %10s %10s %10s\n", strings.ReplaceAll(k, "|", " | "), b.Requests, b.Failed, b.Cancelled,
			fmtTokens(b.Prompt), fmtTokens(b.Completion), fmtTokens(b.Cached))
	}
	fmt.Println()
	fmt.Println(usageLine("合计", cfg, all, by))
	if all.Cancelled > 0 {
		fmt.Printf("另有 %d 次请求被取消：接口没返回用量，上面的 token 数没算它们（服务端可能已经计费）。\n", all.Cancelled)
	}
	return 0
}
