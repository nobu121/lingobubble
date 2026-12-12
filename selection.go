//go:build darwin || windows

package main

import (
	"context"
	"log"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

// 划词翻译：选中文字后在旁边出一个小按钮（button 档）或直接出译文（auto 档，只对外语），
// 或者任何时候按 ⌃⌥T 翻译当前选中的内容。
//
// 划词会话进行时气泡归它用，输入纠错的主循环暂停渲染；会话结束后让主循环重画。

type selState int

const (
	selButton selState = iota // 只显示「翻译成 X」按钮
	selLoading
	selResult
	selError
)

type selSession struct {
	id       int
	text     string
	to       Lang
	anchor   Rect
	state    selState
	res      Result
	err      error
	started  time.Time
	cancel   context.CancelFunc
	check    bool // 手动检查（⌃⌥R）而不是划词翻译，见 check.go
	copyOnly bool // 检查的是输入框外选中的文字：不能替换回去，点击复制改好的版本
}

var (
	selMu  sync.Mutex
	sel    *selSession
	selSeq int

	// 划词会话结束后让输入纠错主循环忘掉自己的显示状态，重新画。
	watchReset atomic.Bool
)

const (
	selMaxButton = 2000 // 选中超过这么多字就不弹按钮
	selMaxAuto   = 500  // auto 档直接翻译的上限
	selButtonTTL = 4 * time.Second
)

func selActive() bool {
	selMu.Lock()
	defer selMu.Unlock()
	return sel != nil
}

// ── 事件（主线程回调） ─────────────────────────────────────

// 最后一次点击的位置（AX 坐标）：读不到输入框的 App 里，用它估计输入框在哪（打字前通常先点一下输入框）。
var (
	lastClickMu sync.Mutex
	lastClickX  float64
	lastClickY  float64
	lastClickAt time.Time
)

func onMouseDown() {
	x, y := mouseLocation()
	lastClickMu.Lock()
	lastClickX, lastClickY, lastClickAt = x, y, time.Now()
	lastClickMu.Unlock()
	if selActive() {
		endSelection() // 点了别处（点在气泡上收不到全局事件）
	}
	if composeIsOpen() {
		closeCompose(true) // 点了别处：关掉语泡输入框，草稿留着下次接着写
	}
}

// lastClickIn 返回最近一次落在矩形 r 里的点击位置。
func lastClickIn(r Rect) (float64, float64, bool) {
	lastClickMu.Lock()
	defer lastClickMu.Unlock()
	if lastClickAt.IsZero() || !r.contains(lastClickX, lastClickY) {
		return 0, 0, false
	}
	return lastClickX, lastClickY, true
}

func onKeyDown() {
	selMu.Lock()
	s := sel
	selMu.Unlock()
	// 刚开始的 0.3s 内忽略：按 ⌃⌥T 本身的按键不能把会话关掉。
	if s != nil && time.Since(s.started) > 300*time.Millisecond {
		endSelection()
	}
}

func onMouseUp(x, y, clicks int, dragged bool) {
	mode := settings.Get().Selection
	if mode == "off" || paused.Load() || (!dragged && clicks < 2) {
		return
	}
	go func() {
		time.Sleep(250 * time.Millisecond) // 等 App 把选区更新好
		s, ok := readSelection()
		if !ok {
			debugf("划词：读不到选区 %s（%s）角色 %s 错误 %d", s.App, s.BundleID, s.Role, s.Err)
			return // 读不到就不弹（免得偷偷复制）；这种 App 用 ⌃⌥T
		}
		if s.Editable {
			debugf("划词：在输入框里选字，不弹 %s 角色 %s", s.App, s.Role)
			return // 多半是在改字
		}
		text := strings.TrimSpace(s.Text)
		n := utf8.RuneCountInString(text)
		if n == 0 || n > selMaxButton || !hasWords(text) {
			debugf("划词：选区不合适（%d 字）%s", n, s.App)
			return
		}
		debugf("划词：%s 角色 %s 选中 %d 字，矩形 %v", s.App, s.Role, n, s.HasRect)
		anchor := s.Rect
		if !s.HasRect {
			anchor = Rect{X: float64(x), Y: float64(y) - 8, W: 1, H: 16}
		}
		native, target := settings.Langs()
		auto := mode == "auto" && n <= selMaxAuto && !onlyNative(text, native, target) &&
			!looksLikeURL(text) && !looksLikeCode(text)
		startSelection(text, anchor, auto)
	}()
}

// onTranslateHotkey：⌃⌥T，不管开关在哪一档都翻译当前选中的内容；AX 读不到就用 ⌘C 取。
func onTranslateHotkey() {
	go func() {
		s, ok := readSelection()
		text := strings.TrimSpace(s.Text)
		anchor := s.Rect
		if !ok || text == "" {
			text = strings.TrimSpace(copySelection())
			ok = false
		}
		if text == "" {
			showToast("没有选中文字")
			return
		}
		if !ok || !s.HasRect {
			x, y := mouseLocation()
			anchor = Rect{X: x, Y: y - 8, W: 1, H: 16}
		}
		startSelection(text, anchor, true)
	}()
}

// onSelectionClick：点按钮就翻译，点结果就复制译文。
func onSelectionClick(index int) {
	selMu.Lock()
	s := sel
	selMu.Unlock()
	if s == nil {
		return
	}
	if s.check {
		onCheckClick(s, index)
		return
	}
	switch s.state {
	case selButton, selError:
		translateSelection(s)
	case selResult:
		setPasteboard(s.res.Translation)
		showToast("已复制译文")
		endSelection()
	}
}

// ── 会话 ─────────────────────────────────────────────────

// translateDirection：选中母语就译成目标语，其他语言译成母语。
func translateDirection(text string) Lang {
	native, target := settings.Langs()
	if onlyNative(text, native, target) {
		return target
	}
	return native
}

func startSelection(text string, anchor Rect, translateNow bool) {
	endSelection()
	setOffer(nil) // 输入纠错的 Tab 采用让出来
	selMu.Lock()
	selSeq++
	s := &selSession{id: selSeq, text: text, to: translateDirection(text), anchor: anchor, started: time.Now()}
	sel = s
	selMu.Unlock()

	// 会话期间 Esc 用来关掉划词气泡
	if h, err := parseHotkey(settings.Get().Hotkeys.Dismiss); err == nil && settings.Get().Hotkeys.Dismiss != "" {
		_ = hotkeyRegister(hkDismiss, h)
	}
	if translateNow {
		translateSelection(s)
		return
	}
	renderSelection(s)
	// 按钮没人碰就自己消失
	time.AfterFunc(selButtonTTL, func() {
		selMu.Lock()
		still := sel == s && s.state == selButton
		selMu.Unlock()
		if still {
			endSelection()
		}
	})
}

func translateSelection(s *selSession) {
	native, _ := settings.Langs()
	ctx, cancel := context.WithCancel(context.Background())
	selMu.Lock()
	if sel != s {
		selMu.Unlock()
		cancel()
		return
	}
	s.state, s.cancel = selLoading, cancel
	selMu.Unlock()
	renderSelection(s)
	log.Printf("[lingo] 划词翻译（→%s）：%q", s.to.Label, truncRunes(s.text, 60))
	go func() {
		res, err := coach.Translate(ctx, s.text, native, s.to, func(r Result) {
			selMu.Lock()
			if sel == s && r.Translation != "" {
				s.res = r
			}
			selMu.Unlock()
			renderSelection(s)
		})
		if ctx.Err() != nil {
			return
		}
		selMu.Lock()
		if sel == s {
			if err != nil {
				s.state, s.err = selError, err
			} else {
				s.state, s.res = selResult, res
			}
		}
		selMu.Unlock()
		renderSelection(s)
	}()
}

// endSelection 结束划词会话，把气泡还给输入纠错。
func endSelection() {
	selMu.Lock()
	s := sel
	sel = nil
	selMu.Unlock()
	if s == nil {
		return
	}
	if s.cancel != nil {
		s.cancel()
	}
	hotkeyUnregister(hkDismiss)
	hotkeyUnregister(hkAdopt) // 手动检查期间占用的 Tab
	bubbleHide()
	bubbleSetWrap(1)
	watchReset.Store(true)
}

// renderSelection 按会话状态画气泡。
func renderSelection(s *selSession) {
	selMu.Lock()
	if sel != s {
		selMu.Unlock()
		return
	}
	state, res, err, to, anchor := s.state, s.res, s.err, s.to, s.anchor
	if s.check {
		text, issues, hint, dot, dim, lines := renderCheck(s)
		selMu.Unlock()
		n := 0
		if issues != "" {
			n = strings.Count(issues, "\n") + 1
		}
		bubbleSetWrap(lines) // 按实际行数：一行时用单行模式，和状态灯、提示文字垂直居中对齐
		bubbleSet(text, issues, hint, dot, dim, text == loadingText)
		x, y, above := placeNear(anchor, anchor.X, false, workAreas(), bubbleW, bubbleH, contentHeight(lines, n)+hintRow(lines, hint))
		bubbleMove(x, y, above)
		bubbleShow()
		return
	}
	selMu.Unlock()

	var text, detail, hint string
	dot, dim, lines := dotIdle, false, 1
	switch state {
	case selButton:
		text, hint = "翻译成"+to.Label, "点击"
	case selLoading:
		text, dot = loadingText, dotWait
		if res.Translation != "" { // 流式：译文先出
			text, lines = res.Translation, estimateLines(res.Translation, 8)
		}
	case selResult:
		text, dot, hint = res.Translation, dotReady, "点击复制"
		lines = estimateLines(res.Translation, 8)
		detail = res.Dict
	case selError:
		text, dim, hint = "翻译失败："+truncRunes(err.Error(), 50), true, "点击重试"
	}
	issues := 0
	if detail != "" {
		issues = 1
	}
	bubbleSetWrap(lines) // 按实际行数：一行时用单行模式，和状态灯、提示文字垂直居中对齐
	bubbleSet(text, strings.ReplaceAll(detail, "\t", " "), hint, dot, dim, text == loadingText)

	x, y, above := placeNear(anchor, anchor.X, true, workAreas(), bubbleW, bubbleH, contentHeight(lines, issues)+hintRow(lines, hint))
	bubbleMove(x, y, above)
	bubbleShow()
}

// ── auto 档的过滤 ─────────────────────────────────────────

var urlRe = regexp.MustCompile(`^(https?://|www\.)\S+$`)

func looksLikeURL(s string) bool { return urlRe.MatchString(strings.TrimSpace(s)) }

// looksLikeCode：符号占比高（括号、等号、分号…）就当是代码，auto 档不直接翻。
func looksLikeCode(s string) bool {
	sym, letters := 0, 0
	for _, r := range s {
		switch {
		case strings.ContainsRune("{}()[];=<>/\\_$#*&|`", r):
			sym++
		case unicode.IsLetter(r):
			letters++
		}
	}
	return sym > 0 && float64(sym) > 0.15*float64(letters+sym)
}
