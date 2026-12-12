package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Profile 是一套 OpenAI 兼容接口的配置。
type Profile struct {
	BaseURL   string         `json:"base_url"`
	Model     string         `json:"model"`
	Models    []string       `json:"models,omitempty"`     // 可选：菜单里能选的模型；不配就问供应商的 /models
	APIKey    string         `json:"api_key"`              // 直接填 Key；留空则去钥匙串找
	KeyFile   string         `json:"key_file,omitempty"`   // 可选：从文件读 Key
	TimeoutMs int            `json:"timeout_ms,omitempty"` // 整个请求的超时
	Extra     map[string]any `json:"extra,omitempty"`      // 原样合并进请求体，比如关掉推理；值写 null 表示去掉默认参数
	Price     *Price         `json:"price,omitempty"`      // 可选：单价（每百万 token），配了菜单里显示花费
}

// Config 存在 ~/Library/Application Support/LingoBubble/config.json（权限 600）。
// API Key 可以直接写在 profile 的 api_key 里，也可以放钥匙串。
type Config struct {
	Native      string             `json:"native"`  // 母语：纠错原因用它写
	Target      string             `json:"target"`  // 当前目标语：译成它、按它纠错
	Targets     []string           `json:"targets"` // ⌃⌥L 在这些目标语之间切换
	Active      string             `json:"active"`
	Fallback    string             `json:"fallback,omitempty"`
	Profiles    map[string]Profile `json:"profiles"`
	EnabledApps []string           `json:"enabled_apps"` // 只在这些 App（BundleID）里发请求

	Hotkeys   Hotkeys              `json:"hotkeys"`
	Selection string               `json:"selection"`           // 划词翻译：off / button（选中后出小按钮，点了才译）/ auto（外语直接译）
	Opacity   float64              `json:"opacity"`             // 气泡不透明度 0.3–1；鼠标移上去时总是 1
	Positions map[string]BubblePos `json:"positions,omitempty"` // 各 App 拖过的气泡位置

	UpdateURL     string `json:"update_url,omitempty"`      // 版本信息地址，空 = 公开发布仓库的 latest.json
	NoUpdateCheck bool   `json:"no_update_check,omitempty"` // true：不自动检查更新（菜单里仍可手动检查）
}

// BubblePos 是气泡相对输入框左上角的偏移（拖拽后记住，按 App 分别存）。
type BubblePos struct {
	DX    float64 `json:"dx"`
	DY    float64 `json:"dy"`
	Above bool    `json:"above"` // 拖拽时胶囊贴面板底部还是顶部，沿用以免跳动
}

const keychainService = "cn.iyunci.lingobubble"

func defaultConfig() Config {
	return Config{
		Native:  "zh",
		Target:  "en",
		Targets: []string{"en", "ja"},
		// 默认不带模型供应商：用户自己在 profiles 里加（README 有示例），没加时菜单和气泡会提示
		Profiles:    map[string]Profile{},
		EnabledApps: defaultEnabledApps(),
		Opacity:     0.95,
		Hotkeys:     defaultHotkeys(),
		Selection:   "off", // 划词翻译默认关：要用到设置页打开；⌃⌥T 翻译选中文字一直可用
	}
}

func clampOpacity(v float64) float64 {
	switch {
	case v <= 0:
		return 0.95 // 没填
	case v < 0.3:
		return 0.3
	case v > 1:
		return 1
	}
	return v
}

func configPath() string {
	if p := os.Getenv("LB_CONFIG"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "LingoBubble", "config.json")
}

// loadConfig 读配置；文件不存在时写一份默认的。
func loadConfig() (Config, error) {
	path := configPath()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		cfg := defaultConfig()
		return cfg, saveConfig(cfg)
	}
	if err != nil {
		return Config{}, err
	}
	// 配置里可能有明文 Key：权限比 600 宽就收紧（用户手动编辑或拷贝后常见）。
	if fi, err := os.Stat(path); err == nil && fi.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(path, 0o600)
	}
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return Config{}, fmt.Errorf("%s 格式不对：%w", path, err)
	}
	if cfg.Profiles == nil {
		cfg.Profiles = map[string]Profile{}
	}
	if cfg.Active == "" && len(cfg.Profiles) > 0 {
		names := slices.Sorted(maps.Keys(cfg.Profiles)) // 加了供应商但没写 active：用第一个
		cfg.Active = names[0]
	}
	if _, ok := cfg.Profiles[cfg.Active]; !ok && len(cfg.Profiles) > 0 {
		return Config{}, fmt.Errorf("%s：active=%q 不在 profiles 里", path, cfg.Active)
	}
	// 老配置没有语言 / 快捷键字段：补默认值并写回，用户打开就能看到可改的地方。
	if cfg.Hotkeys == (Hotkeys{}) {
		cfg.Hotkeys = defaultHotkeys()
		_ = saveConfig(cfg)
	}
	if cfg.Hotkeys.Translate == "" && cfg.Selection == "" {
		cfg.Hotkeys.Translate = defaultHotkeys().Translate // 老配置：补上划词翻译的快捷键
	}
	if cfg.Hotkeys.Check == "" && !strings.Contains(string(b), `"check"`) {
		cfg.Hotkeys.Check = defaultHotkeys().Check // 老配置：补上手动检查的快捷键
		_ = saveConfig(cfg)
	}
	if cfg.Hotkeys.Compose == "" && !strings.Contains(string(b), `"compose"`) {
		cfg.Hotkeys.Compose = defaultHotkeys().Compose // 老配置：补上语泡输入框的快捷键
		_ = saveConfig(cfg)
	}
	if cfg.Hotkeys.Inspect == "" && !strings.Contains(string(b), `"inspect"`) {
		cfg.Hotkeys.Inspect = defaultHotkeys().Inspect // 老配置：补上检查器的快捷键
		_ = saveConfig(cfg)
	}
	switch cfg.Selection {
	case "":
		cfg.Selection = "off"
		_ = saveConfig(cfg)
	case "off", "button", "auto":
	default:
		return Config{}, fmt.Errorf("%s：selection 只能是 off / button / auto，现在是 %q", path, cfg.Selection)
	}
	if err := cfg.Hotkeys.validate(); err != nil {
		return Config{}, fmt.Errorf("%s：%w", path, err)
	}
	if cfg.Native == "" || cfg.Target == "" || len(cfg.Targets) == 0 {
		d := defaultConfig()
		if cfg.Native == "" {
			cfg.Native = d.Native
		}
		if cfg.Target == "" {
			cfg.Target = d.Target
		}
		if len(cfg.Targets) == 0 {
			cfg.Targets = d.Targets
		}
		_ = saveConfig(cfg)
	} else if _, statErr := os.Stat(path); os.IsNotExist(statErr) {
		_ = saveConfig(cfg) // 刚从旧目录迁移过来
	}
	cfg.Opacity = clampOpacity(cfg.Opacity)
	for _, c := range append([]string{cfg.Native, cfg.Target}, cfg.Targets...) {
		if _, ok := langOf(c); !ok {
			return Config{}, fmt.Errorf("%s：不支持的语言 %q（可用 zh en ja ko fr de es）", path, c)
		}
	}
	if cfg.Native == cfg.Target {
		return Config{}, fmt.Errorf("%s：母语和目标语不能相同（都是 %q）", path, cfg.Native)
	}
	return cfg, nil
}

func saveConfig(cfg Config) error {
	path := configPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}

// apiKey 按顺序找 Key：环境变量 LB_API_KEY → 配置里的 api_key → 钥匙串（账户名 = profile 名）→ key_file。
// 本地模型（如 Ollama）没有 Key 也能用。
func apiKey(name string, p Profile) string {
	if k := strings.TrimSpace(os.Getenv("LB_API_KEY")); k != "" {
		return k
	}
	if k := strings.TrimSpace(p.APIKey); k != "" {
		return k
	}
	if k := keychainGet(keychainService, name); k != "" {
		return strings.TrimSpace(k)
	}
	if p.KeyFile != "" {
		path := p.KeyFile
		if strings.HasPrefix(path, "~/") {
			home, _ := os.UserHomeDir()
			path = filepath.Join(home, path[2:])
		}
		if b, err := os.ReadFile(path); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

// Settings 是运行中可热切换的配置，watch 协程和菜单回调都会访问。
type Settings struct {
	mu    sync.Mutex
	cfg   Config
	mtime time.Time // 上次读到 / 写入时配置文件的修改时间
}

// refreshLocked：用户手动改过配置文件（修改时间变了）就先重新读，免得写回时把手动改的内容覆盖掉。
func (s *Settings) refreshLocked() {
	fi, err := os.Stat(configPath())
	if err != nil || !fi.ModTime().After(s.mtime) {
		return
	}
	if cfg, err := loadConfig(); err == nil {
		s.cfg = cfg
	}
	if fi, err := os.Stat(configPath()); err == nil {
		s.mtime = fi.ModTime()
	}
}

// FileChanged：配置文件在上次读到 / 写入之后又被改过（用户手动编辑了）。
func (s *Settings) FileChanged() bool {
	fi, err := os.Stat(configPath())
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return fi.ModTime().After(s.mtime)
}

func (s *Settings) noteSavedLocked() {
	if fi, err := os.Stat(configPath()); err == nil {
		s.mtime = fi.ModTime()
	}
}

func (s *Settings) Get() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

func (s *Settings) Set(cfg Config) {
	s.mu.Lock()
	s.cfg = cfg
	s.noteSavedLocked()
	s.mu.Unlock()
}

func (s *Settings) AppEnabled(bundleID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.cfg.EnabledApps, bundleID)
}

// Langs 返回当前的母语和目标语。
func (s *Settings) Langs() (native, target Lang) {
	s.mu.Lock()
	defer s.mu.Unlock()
	native, _ = langOf(s.cfg.Native)
	target, _ = langOf(s.cfg.Target)
	return
}

// TargetOptions 返回可选的目标语（去掉母语和重复）以及当前是第几个。
func (s *Settings) TargetOptions() ([]Lang, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Lang
	cur := -1
	for _, c := range targetCodes(s.cfg) {
		if c == s.cfg.Target {
			cur = len(out)
		}
		l, _ := langOf(c)
		out = append(out, l)
	}
	return out, cur
}

func targetCodes(cfg Config) []string {
	var opts []string
	for _, c := range cfg.Targets {
		if c != cfg.Native && !slices.Contains(opts, c) {
			opts = append(opts, c)
		}
	}
	return opts
}

// ProfileNames 返回所有模型配置的名字（按名字排序）和当前用的是第几个。
func (s *Settings) ProfileNames() ([]string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.cfg.Profiles))
	for n := range s.cfg.Profiles {
		names = append(names, n)
	}
	slices.Sort(names)
	return names, slices.Index(names, s.cfg.Active)
}

// SetModel 切到某个供应商的某个模型并保存（菜单「模型 ▸ 供应商 ▸ 模型」）。
func (s *Settings) SetModel(provider, model string) error {
	return s.update(func(c *Config) {
		p, ok := c.Profiles[provider]
		if !ok {
			return
		}
		profiles := maps.Clone(c.Profiles)
		p.Model = model
		profiles[provider] = p
		c.Profiles = profiles
		c.Active = provider
	})
}

// SetTarget 选定目标语（代码须在 targets 里）并保存。
func (s *Settings) SetTarget(code string) error {
	return s.update(func(c *Config) { c.Target = code })
}

// CycleTarget 切到 targets 里的下一个目标语（跳过母语）并保存。
func (s *Settings) CycleTarget() (Lang, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	opts := targetCodes(s.cfg)
	cur, _ := langOf(s.cfg.Target)
	if len(opts) < 2 {
		return cur, nil
	}
	next := opts[0]
	if i := slices.Index(opts, s.cfg.Target); i >= 0 {
		next = opts[(i+1)%len(opts)]
	}
	cfg := s.cfg
	cfg.Target = next
	if err := saveConfig(cfg); err != nil {
		return cur, err
	}
	s.cfg = cfg
	s.noteSavedLocked()
	l, _ := langOf(next)
	return l, nil
}

// update 在锁内改配置并保存；保存失败则不改内存里的配置。
func (s *Settings) update(fn func(*Config)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	cfg := s.cfg
	cfg.Positions = maps.Clone(cfg.Positions)
	fn(&cfg)
	if err := saveConfig(cfg); err != nil {
		return err
	}
	s.cfg = cfg
	s.noteSavedLocked()
	return nil
}

func (s *Settings) SetSelection(mode string) error {
	return s.update(func(c *Config) { c.Selection = mode })
}

func (s *Settings) SetOpacity(v float64) error {
	return s.update(func(c *Config) { c.Opacity = clampOpacity(v) })
}

func (s *Settings) Position(bundleID string) (BubblePos, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.cfg.Positions[bundleID]
	return p, ok
}

func (s *Settings) SetPosition(bundleID string, p *BubblePos) error {
	return s.update(func(c *Config) {
		if p == nil {
			delete(c.Positions, bundleID)
			return
		}
		if c.Positions == nil {
			c.Positions = map[string]BubblePos{}
		}
		c.Positions[bundleID] = *p
	})
}

// ToggleApp 切换某个 App 是否启用并保存，返回切换后的状态。
func (s *Settings) ToggleApp(bundleID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	apps := slices.Clone(s.cfg.EnabledApps)
	on := !slices.Contains(apps, bundleID)
	if on {
		apps = append(apps, bundleID)
	} else {
		apps = slices.DeleteFunc(apps, func(a string) bool { return a == bundleID })
	}
	cfg := s.cfg
	cfg.EnabledApps = apps
	if err := saveConfig(cfg); err != nil {
		return !on, err
	}
	s.cfg = cfg
	s.noteSavedLocked()
	return on, nil
}

// defaultEnabledApps：第一次运行时默认启用系统自带的文本编辑器，方便试用。
func defaultEnabledApps() []string {
	if runtime.GOOS == "windows" {
		return []string{"notepad.exe"}
	}
	return []string{"com.apple.TextEdit"}
}
