//go:build darwin || windows

package main

import (
	"context"
	"log"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// 手动检查（⌃⌥R）：
//   - 读得到的输入框：让主循环立刻检查当前句（不等停顿，没启用的 App 也行）。
//   - 读不到的 App（微信、终端等）：⌘A ⌘C 取整个输入框，在窗口底部弹出译文和纠错；
//     Tab / 点主胶囊用 ⌘A + 粘贴替换整段，点纠错胶囊只改那一处。
// 弹出后的气泡复用划词的会话（sel），所以点别处、打字、Esc 都会关掉。

// forceCheck：主循环下一拍立刻检查当前句。
var forceCheck atomic.Bool

const checkMaxRunes = 600

func onCheckHotkey() {
	go func() {
		// 选中了输入框外的文字（划词按钮已经弹出，或读得到选区）：检查选中的这段，只能复制
		if text, anchor, app, ok := selectionToCheck(); ok {
			if utf8.RuneCountInString(text) > checkMaxRunes {
				showToast("选中的内容太长，一次最多检查 600 字")
				return
			}
			startCheck(text, anchor, app, true)
			return
		}
		f, ok := readFocused()
		if ok && f.Editable && f.HasRect {
			if f.Secure || f.SecureInput {
				return
			}
			forceCheck.Store(true)
			return
		}
		// ⌘A ⌘C 只用在整个 App 都读不到的时候（微信这类）。读得到 App、只是焦点不在输入框上
		// （网页正文、窗口）时 ⌘A 会全选整页，所以不做，提示先点进输入框。
		if ok || f.Err != -1 {
			showToast("先点进输入框，再按 " + hotkeyLabel(settings.Get().Hotkeys.Check))
			return
		}
		text := strings.TrimSpace(copyAll())
		if text == "" {
			showToast("没取到输入框里的文字")
			return
		}
		if utf8.RuneCountInString(text) > checkMaxRunes {
			showToast("内容太长，一次最多检查 600 字")
			return
		}
		anchor := guessInputAnchor()
		startCheck(text, anchor, f.App, false)
	}()
}

// selectionToCheck：输入框外选中的文字（划词会话里的那段，或现在读得到的选区）。
func selectionToCheck() (text string, anchor Rect, app string, ok bool) {
	selMu.Lock()
	s := sel
	selMu.Unlock()
	if s != nil && !s.check {
		return s.text, s.anchor, "", true
	}
	if r, rok := readSelection(); rok && !r.Editable && strings.TrimSpace(r.Text) != "" && hasWords(r.Text) {
		a := r.Rect
		if !r.HasRect {
			x, y := mouseLocation()
			a = Rect{X: x, Y: y - 8, W: 1, H: 16}
		}
		return strings.TrimSpace(r.Text), a, r.App, true
	}
	return "", Rect{}, "", false
}

// guessInputAnchor 估计读不到的 App 里输入框在哪：最近一次点在窗口里的位置，否则窗口底部、横向 35% 处。
func guessInputAnchor() Rect {
	if w, ok := frontWindowRect(); ok {
		if cx, cy, ok := lastClickIn(w); ok {
			return Rect{X: cx - 24, Y: cy - 12, W: 48, H: 24}
		}
		x := w.X + 24
		if w.W > 700 {
			x = w.X + w.W*0.35
		}
		return Rect{X: x, Y: w.Y + w.H - 150, W: w.W - (x - w.X) - 24, H: 150}
	}
	x, y := mouseLocation()
	return Rect{X: x, Y: y - 8, W: 1, H: 16}
}

// onComposeHotkey：⌃⌥W（默认）打开（或关掉）语泡输入框。任何 App 都能用；原输入框里有草稿就带进来，Enter 时整段替换。
func onComposeHotkey() {
	if composeIsOpen() {
		closeCompose(true)
		return
	}
	go func() {
		f, ok := readFocused()
		if f.Secure || f.SecureInput {
			return
		}
		// 不带入原输入框里的文字：打开空框（或这个 App 上次没填回的草稿），填回时只在光标处粘贴。
		// 带入就得在填回时 ⌘A 整段替换：富文本编辑器里 ⌘A 可能选中整篇文档，@提及、图片、格式也会被
		// 纯文本覆盖；读得到的输入框本来就有实时气泡，用不上这里。
		var x, y float64
		if ok && f.Editable && f.HasRect {
			x, y = f.Box.X+24, f.Box.Y+12
		} else {
			a := guessInputAnchor()
			x, y = a.X+24, a.Y+a.H/2
		}
		composeMu.Lock()
		composeOrig, composeOrigOK = f, ok
		composeMu.Unlock()
		openCompose(x, y, f.App, f.BundleID, f.Pid)
		if title, warn := composeTitle(f, ok); warn {
			composeSetTitle(title, true)
		}
	}()
}

// startCheck：一次性检查整段（读不到的 App 里 ⌃⌥R）：取整段 → 弹结果 → Tab 用 ⌘A + 粘贴整段替换。
func startCheck(text string, anchor Rect, app string, copyOnly bool) {
	endSelection()
	setOffer(nil)
	native, target := settings.Langs()
	ctx, cancel := context.WithCancel(context.Background())
	selMu.Lock()
	selSeq++
	s := &selSession{id: selSeq, text: text, to: target, anchor: anchor, started: time.Now(),
		check: true, copyOnly: copyOnly, state: selLoading, cancel: cancel}
	sel = s
	selMu.Unlock()

	if h, err := parseHotkey(settings.Get().Hotkeys.Dismiss); err == nil && settings.Get().Hotkeys.Dismiss != "" {
		_ = hotkeyRegister(hkDismiss, h)
	}
	renderSelection(s)
	log.Printf("[lingo] 手动检查 %s（→%s）：%d 字", app, target.Label, utf8.RuneCountInString(text))

	go func() {
		res, err := coach.Run(ctx, "", text, native, target, func(r Result) {
			selMu.Lock()
			if sel == s {
				s.res = r
			}
			selMu.Unlock()
			renderSelection(s)
		})
		if ctx.Err() != nil {
			return
		}
		selMu.Lock()
		if sel != s {
			selMu.Unlock()
			return
		}
		if err != nil {
			s.state, s.err = selError, err
		} else {
			s.state, s.res = selResult, res
		}
		selMu.Unlock()
		// 有得换、并且能换回去（不是输入框外的选区）才占用 Tab
		if _, ok := checkWhole(s); ok && err == nil && !copyOnly {
			if h, err := parseHotkey(settings.Get().Hotkeys.Adopt); err == nil && settings.Get().Hotkeys.Adopt != "" {
				_ = hotkeyRegister(hkAdopt, h)
			}
		}
		renderSelection(s)
	}()
}

// checkWhole 返回整段采用后的文字；和原文一样（没问题）时 ok=false。
func checkWhole(s *selSession) (string, bool) {
	t := strings.TrimSpace(s.res.Translation)
	if t == strings.TrimSpace(s.text) && len(s.res.Issues) > 0 {
		t = strings.TrimSpace(applyIssues(s.text, s.res.Issues))
	}
	return t, t != "" && t != strings.TrimSpace(s.text)
}

// onCheckClick：0 = 整段采用，1…3 = 只改那一条纠错。
func onCheckClick(s *selSession, index int) {
	if s.state != selResult {
		return
	}
	var text string
	if index == 0 {
		t, ok := checkWhole(s)
		if !ok {
			return
		}
		text = t
	} else if index-1 < len(s.res.Issues) {
		text = applyIssues(s.text, s.res.Issues[index-1:index])
	} else {
		return
	}
	target := s.res.Target
	if s.copyOnly {
		// 输入框外的文字换不回去：复制改好的版本
		setPasteboard(text)
		showToast("已复制改好的版本")
		return
	}
	endSelection()
	go func() {
		pasteReplaceAll(text)
		if index == 0 {
			coach.MarkAdopted("", text, target)
		}
		log.Printf("[lingo] 手动检查采用 #%d", index)
		showToast("已替换 · " + undoKey + " 可撤销")
	}()
}

// renderCheck 画手动检查的气泡：译文 / 改好的整段在主胶囊，纠错在下面。
func renderCheck(s *selSession) (text, issues, hint string, dot int, dim bool, lines int) {
	lines = 1
	switch s.state {
	case selLoading:
		if s.res.Translation == "" {
			return loadingText, "", "", dotWait, true, 1
		}
		text, issues, dot = s.res.Translation, formatIssues(s.res.Issues), dotWait
	case selResult:
		whole, ok := checkWhole(s)
		if !ok {
			return "写得没问题", "", "", dotPraise, false, 1
		}
		text, issues, dot, hint = whole, formatIssues(s.res.Issues), dotReady, adoptHint()
		if s.copyOnly {
			hint = "点击复制"
		}
	case selError:
		return "检查失败：" + truncRunes(s.err.Error(), 50), "", "", dotIdle, true, 1
	}
	return text, issues, hint, dot, false, estimateLines(text, 4)
}

// 语泡输入框填回的目标：确定是输入框 / 说不准（App 读不到，或读到的焦点元素不像输入框）/ 肯定没地方填。
type composeDest int

const (
	destNone   composeDest = iota // 没有前台 App、焦点在桌面、密码框：粘贴会落空
	destUnsure                    // 照常粘贴，但草稿留着，没填进去可以再打开
	destSure
)

// composeTarget 判断填回的目标。有的 App（某些版本的飞书、微信）报出来的焦点元素不像输入框，
// 其实就在输入框里：这种算「说不准」，照常粘贴，不拦着。
func composeTarget(f Field, ok bool) composeDest {
	switch {
	case f.Secure || f.SecureInput || f.Err == -5:
		return destNone
	case ok && f.Editable:
		return destSure
	case f.App == "" || f.Err == -2 || isDesktop(f):
		return destNone
	}
	return destUnsure
}

// isDesktop：焦点在桌面（访达 / 资源管理器的桌面），不是任何输入框。
func isDesktop(f Field) bool {
	return !f.Editable && (f.BundleID == "com.apple.finder" || f.BundleID == "explorer.exe")
}

// composeTitle：有地方填时是「写给 X」；肯定没地方填时提示先去点输入框，warn = true。
func composeTitle(f Field, ok bool) (string, bool) {
	if composeTarget(f, ok) != destNone {
		return "写给 " + f.App, false
	}
	if f.App == "" {
		return "未选中输入框", true
	}
	return "写给 " + f.App + " · 未选中输入框", true
}
