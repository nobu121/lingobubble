//go:build darwin || windows

package main

// 设置页：语泡在本机起一个只给自己用的网页（127.0.0.1 + 随机口令），菜单「设置…」用浏览器打开。
// 页面在 settings_page.html；这里提供读配置、存配置、查模型列表、测试连接几个接口。
// config.json 仍是唯一的配置来源：页面保存就是改它，然后立即生效。
//
// 安全：只监听本机回环地址；每次运行生成随机口令，接口必须带 X-LB-Token 头（别的网页跨站发不了自定义头），
// 还核对 Host（防 DNS 重绑定）。API Key 不回传给页面，只告诉它有没有、末尾几位。

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

//go:embed settings_page.html
var settingsPage []byte

var settingsSrv struct {
	once  sync.Once
	addr  string // 127.0.0.1:端口
	token string
	err   error
}

// openSettingsPage 打开设置页（第一次调用时起服务）。
func openSettingsPage() {
	settingsSrv.once.Do(startSettingsServer)
	if settingsSrv.err != nil {
		log.Println("[lingo] 设置页起不来：", settingsSrv.err)
		showToast("设置页打不开，改用配置文件")
		onOpenConfig()
		return
	}
	openURL("http://" + settingsSrv.addr + "/?t=" + settingsSrv.token)
}

func startSettingsServer() {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		settingsSrv.err = err
		return
	}
	settingsSrv.token = hex.EncodeToString(b)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		settingsSrv.err = err
		return
	}
	settingsSrv.addr = ln.Addr().String()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'")
		_, _ = w.Write(settingsPage)
	})
	mux.HandleFunc("GET /api/state", api(func(r *http.Request) (any, error) { return settingsState(), nil }))
	mux.HandleFunc("POST /api/save", api(handleSave))
	mux.HandleFunc("POST /api/models", api(handleModels))
	mux.HandleFunc("POST /api/test", api(handleTest))
	mux.HandleFunc("POST /api/open", api(handleOpen))
	srv := &http.Server{Handler: guard(mux), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	log.Printf("[lingo] 设置页：http://%s", settingsSrv.addr)
}

// guard：只认 127.0.0.1 上的本服务；接口要带口令。
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != settingsSrv.addr {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Header.Get("X-LB-Token") != settingsSrv.token {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// api 把处理函数包成 JSON 接口：出错时返回 {"error": "…"}。
func api(fn func(*http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		v, err := fn(r)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			v = map[string]string{"error": err.Error()}
		}
		_ = json.NewEncoder(w).Encode(v)
	}
}

// ── 页面用的数据 ─────────────────────────────────────────

type uiProfile struct {
	Orig    string `json:"orig,omitempty"` // 原来的名字（改名、沿用旧 Key 用）
	Name    string `json:"name"`
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	APIKey  string `json:"api_key,omitempty"` // 页面发来的新 Key；空 = 沿用原来的
	HasKey  bool   `json:"has_key"`
	KeyHint string `json:"key_hint,omitempty"`
	Extra   string `json:"extra,omitempty"`  // JSON 文本
	Preset  string `json:"preset,omitempty"` // 认得出的预设（页面显示申请 Key 的链接）
}

type uiLang struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

type uiPreset struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Name    string `json:"name"`
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	Extra   string `json:"extra,omitempty"`
	KeyURL  string `json:"key_url,omitempty"` // 申请 Key 的地方
	NoKey   bool   `json:"no_key,omitempty"`
	Note    string `json:"note,omitempty"`
}

type uiState struct {
	Version    string      `json:"version"`
	Platform   string      `json:"platform"`
	ConfigPath string      `json:"config_path"`
	LogPath    string      `json:"log_path,omitempty"` // 有日志文件才给（Windows 总有；Mac 只有开发版有）
	Profiles   []uiProfile `json:"profiles"`
	Active     string      `json:"active"`
	Native     string      `json:"native"`
	Target     string      `json:"target"`
	Targets    []string    `json:"targets"`
	Langs      []uiLang    `json:"langs"`
	Hotkeys    Hotkeys     `json:"hotkeys"`
	Defaults   Hotkeys     `json:"hotkey_defaults"`
	Selection  string      `json:"selection"`
	Opacity    float64     `json:"opacity"`
	Apps       []string    `json:"enabled_apps"`
	NoUpdate   bool        `json:"no_update_check"`
	Presets    []uiPreset  `json:"presets"`
}

// presets：设置页「添加供应商」的预设：各家模型厂商自己的平台（不放中转站），按名称拼音排序、不分先后；都走 OpenAI 兼容接口。
// 默认模型选出字快、不带深度思考的（参考 pi-ai 的供应商配置）；会思考的模型在 extra 里关掉思考，
// 不然首字要等好几秒。模型 ID 变得勤的（火山方舟、千帆）不预填，让用户「获取列表」选。
var presets = []uiPreset{
	{ID: "aliyun", Label: "阿里云百炼", Name: "阿里云百炼", BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1",
		Model: "qwen-flash", Extra: `{"enable_thinking": false}`, KeyURL: "https://bailian.console.aliyun.com/?tab=model#/api-key"},
	{ID: "qianfan", Label: "百度千帆", Name: "百度千帆", BaseURL: "https://qianfan.baidubce.com/v2",
		KeyURL: "https://console.bce.baidu.com/iam/#/iam/apikey/list", Note: "模型点「获取列表」选一个。"},
	{ID: "deepseek", Label: "DeepSeek", Name: "DeepSeek", BaseURL: "https://api.deepseek.com",
		Model: "deepseek-v4-flash", Extra: `{"thinking": {"type": "disabled"}}`, KeyURL: "https://platform.deepseek.com/api_keys"},
	{ID: "ark", Label: "火山方舟（豆包）", Name: "火山方舟", BaseURL: "https://ark.cn-beijing.volces.com/api/v3",
		Extra: `{"thinking": {"type": "disabled"}}`, KeyURL: "https://console.volcengine.com/ark/region:ark+cn-beijing/apiKey",
		Note: "模型点「获取列表」选一个（要先在控制台开通）。"},
	{ID: "moonshot", Label: "Kimi（月之暗面）", Name: "Kimi", BaseURL: "https://api.moonshot.cn/v1",
		Model: "kimi-k2-turbo-preview", KeyURL: "https://platform.moonshot.cn/console/api-keys"},
	{ID: "minimax", Label: "MiniMax", Name: "MiniMax", BaseURL: "https://api.minimaxi.com/v1",
		Model: "MiniMax-M2.7-highspeed", KeyURL: "https://platform.minimaxi.com/user-center/basic-information/interface-key",
		Note: "这是推理模型，出字比其他慢一些。"},
	{ID: "hunyuan", Label: "腾讯混元", Name: "腾讯混元", BaseURL: "https://api.hunyuan.cloud.tencent.com/v1",
		Model: "hunyuan-turbos-latest", KeyURL: "https://console.cloud.tencent.com/hunyuan/api-key"},
	{ID: "mimo", Label: "小米 MiMo", Name: "小米 MiMo", BaseURL: "https://api.xiaomimimo.com/v1",
		Model: "mimo-v2-flash", KeyURL: "https://platform.xiaomimimo.com/#/console/api-keys"},
	{ID: "spark", Label: "讯飞星火", Name: "讯飞星火", BaseURL: "https://spark-api-open.xf-yun.com/v1",
		Model: "lite", KeyURL: "https://console.xfyun.cn/services/cbm", Note: "Key 填控制台里的 APIPassword。"},
	{ID: "zhipu", Label: "智谱", Name: "智谱", BaseURL: "https://open.bigmodel.cn/api/paas/v4",
		Model: "glm-4.5-air", Extra: `{"thinking": {"type": "disabled"}}`, KeyURL: "https://open.bigmodel.cn/usercenter/apikeys"},
	{ID: "ollama", Label: "Ollama（本机）", Name: "Ollama", BaseURL: "http://127.0.0.1:11434/v1",
		Model: "qwen2.5:7b", NoKey: true, Note: "模型跑在自己电脑上，不用 Key；先装好 Ollama 并拉取模型。"},
	{ID: "custom", Label: "其他（OpenAI 兼容）", Name: "", BaseURL: "https://",
		Note: "接口地址填到 /v1 为止，不要带 /chat/completions。"},
}

func keyHint(k string) string {
	k = strings.TrimSpace(k)
	if len(k) <= 8 {
		return "已填写"
	}
	return "…" + k[len(k)-4:]
}

func settingsState() uiState {
	cfg := settings.Get()
	if c, err := loadConfig(); err == nil {
		cfg = c // 以文件为准（可能刚手动改过）
	}
	st := uiState{
		Version: appVersion, Platform: runtime.GOOS, ConfigPath: configPath(), LogPath: logFilePath(),
		Active: cfg.Active, Native: cfg.Native, Target: cfg.Target, Targets: cfg.Targets,
		Hotkeys: cfg.Hotkeys, Defaults: defaultHotkeys(), Selection: cfg.Selection, Opacity: cfg.Opacity,
		Apps: cfg.EnabledApps, NoUpdate: cfg.NoUpdateCheck, Presets: presets,
	}
	for _, code := range []string{"zh", "en", "ja", "ko", "fr", "de", "es"} {
		l, _ := langOf(code)
		st.Langs = append(st.Langs, uiLang{l.Code, l.Label})
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Profiles)) {
		p := cfg.Profiles[name]
		key := apiKey(name, p)
		up := uiProfile{Orig: name, Name: name, BaseURL: p.BaseURL, Model: p.Model, HasKey: key != ""}
		for _, pr := range presets {
			if pr.ID != "custom" && strings.TrimRight(p.BaseURL, "/") == pr.BaseURL {
				up.Preset = pr.ID
			}
		}
		if key != "" {
			up.KeyHint = keyHint(key)
		}
		if len(p.Extra) > 0 {
			b, _ := json.Marshal(p.Extra)
			up.Extra = string(b)
		}
		st.Profiles = append(st.Profiles, up)
	}
	if st.Apps == nil {
		st.Apps = []string{}
	}
	if st.Profiles == nil {
		st.Profiles = []uiProfile{} // 页面要的是数组，不是 null
	}
	return st
}

// handleOpen：「其他」里的按钮：打开配置文件、配置说明、日志。
func handleOpen(r *http.Request) (any, error) {
	var req struct {
		What string `json:"what"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return nil, err
	}
	switch req.What {
	case "config":
		onOpenConfig()
	case "guide":
		openGuide()
	case "log":
		if p := logFilePath(); p != "" {
			openTextFile(p)
		}
	default:
		return nil, fmt.Errorf("不认识的 %q", req.What)
	}
	return map[string]bool{"ok": true}, nil
}

// ── 保存 ─────────────────────────────────────────────────

type uiSave struct {
	Profiles  []uiProfile `json:"profiles"`
	Active    string      `json:"active"`
	Native    string      `json:"native"`
	Target    string      `json:"target"`
	Targets   []string    `json:"targets"`
	Hotkeys   Hotkeys     `json:"hotkeys"`
	Selection string      `json:"selection"`
	Opacity   float64     `json:"opacity"`
	Apps      []string    `json:"enabled_apps"`
	NoUpdate  bool        `json:"no_update_check"`
}

// toProfile 把页面上的一个供应商换成配置：Key 留空就沿用原来的；
// 页面管不到的字段（models、key_file、超时、单价）从原来的配置里带过来。
func toProfile(u uiProfile, old map[string]Profile) (Profile, error) {
	p := old[u.Orig]
	p.BaseURL = strings.TrimSpace(u.BaseURL)
	p.Model = strings.TrimSpace(u.Model)
	if k := strings.TrimSpace(u.APIKey); k != "" {
		p.APIKey = k
	}
	p.Extra = nil
	if e := strings.TrimSpace(u.Extra); e != "" {
		if err := json.Unmarshal([]byte(e), &p.Extra); err != nil {
			return p, fmt.Errorf("「%s」的附加参数不是合法的 JSON 对象：%v", u.Name, err)
		}
	}
	if !strings.HasPrefix(p.BaseURL, "http://") && !strings.HasPrefix(p.BaseURL, "https://") {
		return p, fmt.Errorf("「%s」的接口地址要以 http:// 或 https:// 开头", u.Name)
	}
	if strings.HasSuffix(strings.TrimRight(p.BaseURL, "/"), "/chat/completions") {
		return p, fmt.Errorf("「%s」的接口地址填到 /v1 为止，不要带 /chat/completions", u.Name)
	}
	if p.Model == "" {
		return p, fmt.Errorf("「%s」还没选模型", u.Name)
	}
	return p, nil
}

// applySave 把页面提交的设置合进 cfg，并做和读配置时一样的检查。
func applySave(cfg *Config, s uiSave) error {
	profiles := map[string]Profile{}
	for _, u := range s.Profiles {
		u.Name = strings.TrimSpace(u.Name)
		if u.Name == "" {
			return errors.New("有供应商没填名字")
		}
		if _, dup := profiles[u.Name]; dup {
			return fmt.Errorf("供应商名字「%s」重复了", u.Name)
		}
		p, err := toProfile(u, cfg.Profiles)
		if err != nil {
			return err
		}
		profiles[u.Name] = p
	}
	if len(profiles) > 0 {
		if _, ok := profiles[s.Active]; !ok {
			return errors.New("选一个正在用的供应商")
		}
	} else {
		s.Active = ""
	}
	if _, ok := profiles[cfg.Fallback]; !ok {
		cfg.Fallback = "" // 备用供应商被删了
	}
	if _, ok := langOf(s.Native); !ok {
		return fmt.Errorf("不支持的母语 %q", s.Native)
	}
	if _, ok := langOf(s.Target); !ok {
		return fmt.Errorf("不支持的目标语 %q", s.Target)
	}
	if s.Native == s.Target {
		return errors.New("母语和目标语不能相同")
	}
	var targets []string
	for _, t := range s.Targets {
		if _, ok := langOf(t); ok && t != s.Native && !slices.Contains(targets, t) {
			targets = append(targets, t)
		}
	}
	if !slices.Contains(targets, s.Target) {
		targets = append([]string{s.Target}, targets...)
	}
	if err := s.Hotkeys.validate(); err != nil {
		return err
	}
	switch s.Selection {
	case "off", "button", "auto":
	default:
		return fmt.Errorf("划词翻译的设置不对：%q", s.Selection)
	}
	cfg.Profiles, cfg.Active = profiles, s.Active
	cfg.Native, cfg.Target, cfg.Targets = s.Native, s.Target, targets
	cfg.Hotkeys, cfg.Selection = s.Hotkeys, s.Selection
	cfg.Opacity = clampOpacity(s.Opacity)
	cfg.EnabledApps = s.Apps
	if cfg.EnabledApps == nil {
		cfg.EnabledApps = []string{}
	}
	cfg.NoUpdateCheck = s.NoUpdate
	return nil
}

func handleSave(r *http.Request) (any, error) {
	var s uiSave
	if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
		return nil, err
	}
	var applyErr error
	err := settings.update(func(cfg *Config) {
		next := *cfg
		if applyErr = applySave(&next, s); applyErr == nil {
			*cfg = next
		}
	})
	if applyErr != nil {
		return nil, applyErr
	}
	if err != nil {
		return nil, fmt.Errorf("保存失败：%v", err)
	}
	modelCacheMu.Lock()
	clear(modelAsked) // 新填了 Key 或换了地址：重新问一次模型列表
	modelCacheMu.Unlock()
	onReloadConfig()
	log.Println("[lingo] 设置页保存了配置")
	return map[string]any{"ok": true, "state": settingsState()}, nil
}

// ── 模型列表、测试连接 ───────────────────────────────────

// profileFor：页面上正在编辑的供应商（未保存），Key 留空时用已保存的。
func profileFor(u uiProfile) (string, Profile, string) {
	cfg := settings.Get()
	p := cfg.Profiles[u.Orig]
	p.BaseURL, p.Model = strings.TrimSpace(u.BaseURL), strings.TrimSpace(u.Model)
	p.Extra = nil
	if e := strings.TrimSpace(u.Extra); e != "" {
		_ = json.Unmarshal([]byte(e), &p.Extra)
	}
	key := strings.TrimSpace(u.APIKey)
	if key == "" && u.Orig != "" {
		key = apiKey(u.Orig, cfg.Profiles[u.Orig])
	}
	name := u.Name
	if name == "" {
		name = "测试"
	}
	return name, p, key
}

// needKey：不是本机模型（Ollama 等）又没有 Key。
func needKey(p Profile, key string) bool {
	if key != "" {
		return false
	}
	u := strings.ToLower(p.BaseURL)
	return !strings.Contains(u, "://127.0.0.1") && !strings.Contains(u, "://localhost")
}

var errNeedKey = errors.New("先填 API Key")

func handleModels(r *http.Request) (any, error) {
	var u uiProfile
	if err := json.NewDecoder(r.Body).Decode(&u); err != nil {
		return nil, err
	}
	_, p, key := profileFor(u)
	if needKey(p, key) {
		return nil, errNeedKey
	}
	ids, err := fetchModels(r.Context(), p, key)
	if err != nil {
		return nil, explainErr(err)
	}
	return map[string]any{"models": ids}, nil
}

type uiTestReq struct {
	uiProfile
	Native string `json:"native"`
	Target string `json:"target"`
}

func handleTest(r *http.Request) (any, error) {
	var t uiTestReq
	if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
		return nil, err
	}
	name, p, key := profileFor(t.uiProfile)
	if needKey(p, key) {
		return nil, errNeedKey
	}
	if p.Model == "" {
		return nil, errors.New("先选一个模型")
	}
	native, ok1 := langOf(t.Native)
	target, ok2 := langOf(t.Target)
	if !ok1 || !ok2 {
		native, target = settings.Langs()
	}
	sample := "I go to school yesterday with my friend."
	if s := checkSamples[target.Code]; len(s) > 1 {
		sample = s[1]
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res, st, err := streamCoach(ctx, name, p, key, "", sample, native, target, nil)
	if err != nil {
		return nil, explainErr(err)
	}
	type issue struct{ Original, Suggestion, Reason string }
	var issues []issue
	for _, is := range res.Issues {
		issues = append(issues, issue{is.Original, is.Suggestion, is.Reason})
	}
	return map[string]any{
		"sample": sample, "translation": res.Translation, "issues": issues,
		"first_ms": st.TTFB.Milliseconds(), "total_ms": st.Total.Milliseconds(),
	}, nil
}

// explainErr 把常见的接口错误翻成能照着改的话。
func explainErr(err error) error {
	m := err.Error()
	low := strings.ToLower(m)
	hint := ""
	switch {
	case strings.Contains(m, "HTTP 401"), strings.Contains(m, "HTTP 403"), strings.Contains(low, "api key"), strings.Contains(low, "unauthorized"):
		hint = "Key 不对或没有权限"
	case strings.Contains(m, "HTTP 404"):
		hint = "接口地址或模型名不对"
	case strings.Contains(m, "HTTP 402"), strings.Contains(low, "insufficient"), strings.Contains(low, "balance"), strings.Contains(low, "quota"):
		hint = "账户余额或额度不足"
	case strings.Contains(m, "HTTP 429"):
		hint = "请求太频繁或额度用完了"
	case strings.Contains(low, "no such host"), strings.Contains(low, "connection refused"), strings.Contains(low, "timeout"),
		strings.Contains(low, "deadline exceeded"), strings.Contains(low, "unsupported protocol"):
		hint = "连不上接口地址"
	}
	if len(m) > 300 {
		m = m[:300] + "…"
	}
	if hint != "" {
		return fmt.Errorf("%s（%s）", hint, m)
	}
	return err
}
