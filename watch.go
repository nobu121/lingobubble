//go:build darwin || windows

package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ── 主循环 ───────────────────────────────────────────────
// watch 定时采样焦点输入框；句子停下来后请求模型，结果流式显示在气泡里。
// 状态都在 watcher 里，只由这个协程读写（请求结果通过 updates 送回来）。

// 采样频率自适应：在启用的输入框里、气泡显示中、请求进行中、语泡输入框开着时每 200ms 读一次；
// 其余时候（没启用的 App、焦点不在输入框上、暂停）放慢到 800ms，少唤醒、也少打扰被读的 App。
const fastTick, slowTick = 200 * time.Millisecond, 800 * time.Millisecond

type update struct {
	seq int
	key string // resultKey
	res Result
	err error
}

type watcher struct {
	trig    *Trigger
	updates chan update

	// 气泡
	visible                     bool
	lastPos, lastShown          string // 上次的位置 / 内容，没变就不重设
	screens                     []Rect
	screensAt                   time.Time
	toastAnchor                 Rect   // 读不到输入框时提示的位置：出现时定下
	toastAnchorFor              string // toastAnchor 对应的提示
	toastUnderIcon              bool   // 提示挂在菜单栏图标下方
	lastMenuApp                 string // 菜单「当前 App」上次的状态
	lastField                   string // 当前输入框（pid|role|title）
	lastTarget                  string // 当前目标语
	brokenCaret                 map[string]bool
	endRectFor                  string // 光标不可信时「文字末尾」矩形的缓存（按内容）
	endRect                     Rect
	endRectOK                   bool
	lastValue, lastValueField   string // 上一拍的内容，判断这一拍有没有改字
	lastValueLen, lastValueBase int
	lastCaretZero               bool
	armedKey                    string // 打过字的那一句：只有它会触发检查
	manualKey                   string // ⌃⌥R 手动检查过的句子：没启用的 App 里也给 Tab 采用
	dumped                      map[string]bool
	dumpedAt                    map[string]time.Time
	debugPath, lastDebug        string
	debugOn                     bool
	debugAt                     time.Time

	// 请求
	seq    int
	cancel context.CancelFunc
	reqKey string // 正在请求的 resultKey
	cur    Result // 最近一次请求（或缓存）的结果
	curErr error  // 最近一次请求的错误
	errFor string // curErr 对应的请求（resultKey）
}

func watch() {
	w := &watcher{
		trig:        newTrigger(),
		updates:     make(chan update, 64),
		lastField:   "",
		brokenCaret: map[string]bool{},
		endRectFor:  "\x00",
		dumped:      map[string]bool{},
		dumpedAt:    map[string]time.Time{},
		// 读取诊断：配置目录下有 debug 文件时，读到的输入框一变就写一行日志（排查某个 App 读不对时用）。
		debugPath: filepath.Join(filepath.Dir(configPath()), "debug"),
	}
	interval := fastTick
	timer := time.NewTimer(interval)
	for {
		select {
		case u := <-w.updates:
			if !w.apply(u) {
				continue // 过时的结果
			}
			// 不 continue：接着用最新采样重绘
		case <-timer.C:
			timer.Reset(interval) // 用上一拍定下的频率排下一次
		}
		interval = w.tick()
	}
}

// apply 收下请求结果；过时的（已经发了新请求）返回 false。
func (w *watcher) apply(u update) bool {
	if u.seq != w.seq {
		return false
	}
	if u.err != nil {
		w.curErr, w.errFor = u.err, u.key
		w.reqKey = ""
	} else {
		w.cur = u.res
		if w.cur.Done {
			w.reqKey = ""
		}
	}
	w.lastShown = "" // 触发重绘
	return true
}

// tick 采样一次并更新气泡，返回下一拍的间隔。
func (w *watcher) tick() time.Duration {
	interval := slowTick
	if w.visible || w.reqKey != "" || composeIsOpen() {
		interval = fastTick
	}
	// 划词会话进行中：气泡归它用，这里不画也不动；会话结束后要马上接着画。
	if selActive() {
		return fastTick
	}
	if watchReset.Swap(false) {
		w.visible = false
		w.lastShown, w.lastPos = "", ""
	}
	if paused.Load() {
		w.hide()
		return interval
	}
	f, ok := readFocused()
	if composeIsOpen() {
		f, ok = composeField() // 语泡输入框开着：检查它（当成一个读得到的输入框）
	}
	w.debugLog(f, ok)

	enabled := settings.AppEnabled(f.BundleID) || f.Compose
	if ok && !f.Editable && enabled && f.Pid != 0 {
		// 启用的 App 里焦点不像输入框：可能是 Electron（飞书）还没公开网页内容，请它打开，下一拍再读
		axEnableWeb(f.Pid)
	}
	if ok && f.Editable && enabled {
		interval = fastTick // 在启用的输入框里：跟上打字
	}
	w.updateCurrentApp(f, ok, enabled)
	if !ok || !f.Editable || f.Secure || f.SecureInput || !f.HasRect {
		w.noField()
		return interval
	}
	w.follow(f, enabled)
	return interval
}

// ── 请求 ────────────────────────────────────────────────

func (w *watcher) stopRequest() {
	if w.cancel != nil {
		w.cancel()
		w.cancel = nil
	}
	w.reqKey = ""
}

func (w *watcher) start(prev, sentence string, native, target Lang) {
	w.stopRequest()
	w.seq++
	my := w.seq
	key := cacheKey(target.Code, prev, sentence)
	ctx, c := context.WithCancel(context.Background())
	w.cancel, w.reqKey = c, key
	go func() {
		res, err := coach.Run(ctx, prev, sentence, native, target, func(r Result) {
			select {
			case w.updates <- update{seq: my, key: key, res: r}:
			default: // 主循环忙就丢掉中间态，最终结果不会丢
			}
		})
		if ctx.Err() == context.Canceled {
			return
		}
		w.updates <- update{seq: my, key: key, res: res, err: err}
	}()
}

// ── 采样 ────────────────────────────────────────────────

func (w *watcher) debugLog(f Field, ok bool) {
	if time.Since(w.debugAt) > 2*time.Second {
		_, err := os.Stat(w.debugPath)
		w.debugOn, w.debugAt = err == nil, time.Now()
		debugFlag.Store(w.debugOn)
	}
	if !w.debugOn {
		return
	}
	line := fmt.Sprintf("ok=%v err=%d %s（%s）%s editable=%v secure=%v/%v box=%v caretRect=%v %v caret=%d+%d len=%d base=%d value=%q",
		ok, f.Err, f.App, f.BundleID, f.Role, f.Editable, f.Secure, f.SecureInput, f.Box, f.HasCaretRect, f.Caret,
		f.CaretLoc, f.CaretLen, f.ValueLen, f.ValueBase, truncRunes(f.Value, 80))
	if f.Placeholder {
		line += fmt.Sprintf(" 判成占位，原值=%q", truncRunes(f.RawValue, 80))
	}
	if line != w.lastDebug {
		log.Println("[lingo] 读取", line)
		w.lastDebug = line
	}
	// 读不到焦点元素的 App：打它的无障碍树（无障碍树可能要过一会儿才建好，所以过 5 秒再打一次）
	if !ok && f.Err == -1 && f.Pid != 0 {
		k := fmt.Sprint("app", f.Pid)
		if first, seen := w.dumpedAt[k]; !seen || (!w.dumped[k] && time.Since(first) > 5*time.Second) {
			if seen {
				w.dumped[k] = true
			} else {
				w.dumpedAt[k] = time.Now()
			}
			log.Printf("[lingo] 诊断 %s（%s）的无障碍树：\n%s", f.App, f.BundleID, axDumpApp(f.Pid))
		}
	}
}

// updateCurrentApp：菜单「当前 App」和状态灯。读不到输入框也要更新（菜单里显示、⌃⌥E 能启用）。
func (w *watcher) updateCurrentApp(f Field, ok, enabled bool) {
	if f.BundleID == "" || f.Compose {
		return
	}
	if menuKey := fmt.Sprintf("%s|%v|%v", f.BundleID, enabled, ok); menuKey != w.lastMenuApp {
		curMu.Lock()
		curName, curBundle, curReadable = f.App, f.BundleID, ok
		curMu.Unlock()
		setCurrentApp(f.App, enabled, ok)
		w.lastMenuApp = menuKey
	}
	if ok {
		curMu.Lock()
		curReadable = true
		curMu.Unlock()
	}
}

// noField：焦点不在可用的输入框上。有提示（比如「已在微信启用，但读不到它的输入框」）就显示，否则收起。
func (w *watcher) noField() {
	t, ok := currentToast(time.Now())
	if !ok {
		w.hide()
		return
	}
	// 没有输入框可贴：提示统一从菜单栏语泡图标下方出来（读不到图标位置才退回鼠标处）
	if w.toastAnchorFor != t {
		w.toastUnderIcon = false
		if r, rok := statusItemRect(); rok {
			w.toastAnchor, w.toastUnderIcon = r, true
		} else {
			mx, my := mouseLocation()
			w.toastAnchor = Rect{X: mx, Y: my - 8, W: 1, H: 16}
		}
		w.toastAnchorFor = t
	}
	if shown := "toast\x00" + t; shown != w.lastShown {
		bubbleSet(t, "", "", dotIdle, false, false)
		w.lastShown = shown
	}
	var x, y int
	above := false
	if w.toastUnderIcon {
		x, y = placeUnder(w.toastAnchor, t, workAreas(), contentHeight(1, 0))
	} else {
		mx := w.toastAnchor.X - 10 // 胶囊左端略超出图标，状态灯对着图标
		x, y, above = placeNear(w.toastAnchor, mx, true, workAreas(), bubbleW, bubbleH, contentHeight(1, 0))
	}
	w.show(x, y, above)
}

// follow：焦点在可用的输入框上。取光标所在的句子，按需请求，画气泡。
func (w *watcher) follow(f Field, enabled bool) {
	native, target := settings.Langs()
	if target.Code != w.lastTarget {
		// 切了目标语：旧结果和请求作废，当前句重新发。
		w.stopRequest()
		w.trig.Reset()
		w.lastTarget = target.Code
	}
	w.trackField(f)
	caret, edited := w.trackEdits(&f)

	sentence, sentStart := sentenceAround(f.Value, caret)
	prev := previousSentence(f.Value, sentStart) // 前一句作为上下文一起发
	key := cacheKey(target.Code, prev, sentence)
	now := time.Now()
	// 只有在这句里打过字才触发（点一下、移动光标到别的句子不请求；有缓存照样显示）
	if edited {
		w.armedKey = key
		lastEditAt.Store(now.UnixNano())
	}
	trigText := ""
	if hasWords(sentence) && key == w.armedKey {
		trigText = key // 前一句变了也要重新请求
	}
	w.trig.Update(now, trigText, looksComposing(textBeforeCaret(f.Value, caret), f.IMECJK))
	w.request(f, enabled, prev, sentence, key, native, target, now)
	w.render(f, enabled, sentence, sentStart, key, now)
}

// trackField：换了输入框就重新计时。
func (w *watcher) trackField(f Field) {
	id := fmt.Sprintf("%d|%s|%s", f.Pid, f.Role, f.Title)
	if id == w.lastField {
		return
	}
	w.stopRequest()
	w.trig.Reset()
	w.lastField = id
	w.armedKey = ""
	// 刚点进来光标在开头却读到了内容：多半是占位提示没识别出来，记下全部属性方便排查（每个输入框一次）。
	if f.CaretLoc == 0 && strings.TrimSpace(f.Value) != "" && !w.dumped[id] {
		w.dumped[id] = true
		log.Printf("[lingo] 诊断 %s（%s）光标在开头但读到 %q，输入框属性：\n%s", f.App, f.BundleID, truncRunes(f.Value, 60), axDump())
	}
}

// trackEdits 返回光标在 f.Value 里的位置，以及这一拍文字有没有改过（只移动光标不算）。
// 光标不可信的输入框会顺带把 f 的光标矩形换成文字末尾。
func (w *watcher) trackEdits(f *Field) (caret int, edited bool) {
	// 有的 App（飞书）光标永远报 0：同一个框里文字在变、光标却一直是 0，就认定光标不可信，当作在正文末尾。
	if f.CaretLoc == 0 && f.CaretLen <= 0 && f.Value != "" {
		if f.Value != w.lastValue && w.lastCaretZero && w.lastValueField == w.lastField {
			w.brokenCaret[w.lastField] = true
		}
		w.lastCaretZero = true
	} else {
		w.lastCaretZero = false
	}
	// 改过字：总长变了，或读的那一段位置没变、内容变了。
	// 长文本只读光标附近一段，移动光标时片段会变，所以不能只比片段。
	edited = w.lastValueField == w.lastField &&
		(f.ValueLen != w.lastValueLen || (f.ValueBase == w.lastValueBase && f.Value != w.lastValue))
	w.lastValueLen, w.lastValueBase = f.ValueLen, f.ValueBase
	w.lastValue, w.lastValueField = f.Value, w.lastField

	caret = f.CaretInValue()
	if w.brokenCaret[w.lastField] && f.CaretLoc == 0 {
		caret = meaningfulEnd(f.Value)
		// 光标位置也拿不到：用最后一段文字的末尾当光标，气泡才能跟着走（按内容缓存）
		if f.Value != w.endRectFor {
			w.endRect, w.endRectOK = textEndRect()
			w.endRectFor = f.Value
		}
		if w.endRectOK {
			f.HasCaretRect, f.Caret = true, w.endRect
		}
	}
	return caret, edited
}

// request：用缓存、标记已采用、⌃⌥R 立刻检查、停顿后自动请求。
func (w *watcher) request(f Field, enabled bool, prev, sentence, key string, native, target Lang, now time.Time) {
	if r, ok := coach.Cached(prev, sentence, target.Code); ok && resultKey(w.cur) != key {
		w.cur = r // 删了又打回来的句子直接用缓存
	}
	// 刚采用完：读到的新句子直接记成已采用（粘贴后的文字可能和换上去的差一点）
	// 只认和换上去的基本一样的句子：采用后马上接着打的下一句不能被吞掉（不请求、不弹气泡）
	adopted, _ := adoptedText.Load().(string)
	if t := adoptedAt.Load(); t != 0 && time.Since(time.Unix(0, t)) < 2*time.Second && hasWords(sentence) &&
		resultKey(w.cur) != key && sameAdopted(sentence, adopted) {
		coach.MarkAdopted(prev, sentence, target.Code)
		w.cur, _ = coach.Cached(prev, sentence, target.Code)
	}
	// ⌃⌥R：不等停顿立刻检查当前句，没启用的 App 也行
	if forceCheck.Swap(false) {
		w.manualKey = key
		if !hasWords(sentence) {
			showToast("这句还没有内容")
		} else if resultKey(w.cur) != key {
			log.Printf("[lingo] 手动检查 %s（→%s）：%q", f.App, target.Label, sentence)
			w.start(prev, sentence, native, target)
		}
	}
	// 未启用的 App 不碰触发器：启用后当前这句还能马上发出去。
	if enabled {
		if _, ok := w.trig.Ready(now); ok && resultKey(w.cur) != key {
			log.Printf("[lingo] 请求 %s（→%s）：%q（前一句 %q）", f.App, target.Label, sentence, prev)
			w.start(prev, sentence, native, target)
		}
	}
	if w.reqKey != "" && w.reqKey != key {
		w.stopRequest() // 用户接着改了，旧请求作废
	}
}

// ── 气泡 ────────────────────────────────────────────────

// render：按当前句的结果设置可采用项、内容和位置。
func (w *watcher) render(f Field, enabled bool, sentence string, sentStart int, key string, now time.Time) {
	text, issues, dot, dim, show := view(sentence, key, enabled, w.cur, errorFor(w.curErr, w.errFor, key), w.reqKey)

	// 结果完整且对应当前句时才能采用；提示只在整句有得换时显示。
	hint := ""
	if isDismissed(key) {
		show = false // 按过忽略键：这句不改就不再显示
	}
	if show && w.cur.Done && !w.cur.Unclear && resultKey(w.cur) == key && (enabled || key == w.manualKey) {
		o := &Offer{Pid: f.Pid, Start: f.ValueBase + sentStart, Sentence: sentence, Res: w.cur, Compose: f.Compose}
		setOffer(o)
		if _, ok := o.Whole(); ok {
			hint = adoptHint()
		}
	} else {
		setOffer(nil)
	}

	if t, ok := currentToast(now); ok {
		text, issues, hint, dim, show = t, "", "", false, true
		dot = dotIdle
		if enabled {
			dot = dotReady
		}
	}
	if !show {
		// 没话说就不显示（输入中、组字中、App 未启用），但不打断计时和请求。
		setOffer(nil)
		if w.visible {
			bubbleHide()
			w.visible = false
		}
		return
	}
	if shown := strings.Join([]string{text, issues, hint, fmt.Sprint(dot, dim)}, "\x00"); shown != w.lastShown {
		bubbleSet(text, issues, hint, dot, dim, text == loadingText)
		w.lastShown = shown
	}

	// 屏幕布局很少变，2 秒刷新一次就够。
	if now.Sub(w.screensAt) > 2*time.Second {
		w.screens, w.screensAt = workAreas(), now
	}
	nIssues := 0
	if issues != "" {
		nIssues = strings.Count(issues, "\n") + 1
	}
	var x, y int
	var above bool
	if f.Compose {
		// 语泡输入框：气泡总在框的上方，横向跟光标
		x, y, above = placeNear(f.Box, f.Caret.X-24, false, w.screens, bubbleW, bubbleH, contentHeight(1, nIssues))
	} else if p, ok := settings.Position(f.BundleID); ok {
		x, y = placeSaved(f, p, w.screens, bubbleW, bubbleH)
		above = p.Above
	} else {
		x, y, above = placeBubble(f, w.screens, bubbleW, bubbleH, contentHeight(1, nIssues))
	}
	curMu.Lock()
	curBox, curAbove = f.Box, above
	curMu.Unlock()
	if w.show(x, y, above) {
		debugf("气泡位置 %d,%d,%v（框 %v，光标 %v %v）", x, y, above, f.Box, f.HasCaretRect, f.Caret)
	}
}

// show 把气泡挪到 (x, y) 并显示；位置变了返回 true。
func (w *watcher) show(x, y int, above bool) bool {
	moved := false
	if pos := fmt.Sprintf("%d,%d,%v", x, y, above); pos != w.lastPos {
		bubbleMove(x, y, above)
		w.lastPos = pos
		moved = true
	}
	if !w.visible {
		bubbleShow()
		w.visible = true
	}
	return moved
}

// hide 收起气泡、作废请求，回到初始状态。
func (w *watcher) hide() {
	if w.visible {
		bubbleHide()
		w.visible = false
	}
	setOffer(nil)
	w.stopRequest()
	w.trig.Reset()
	w.lastField, w.lastPos, w.lastShown = "", "", ""
}

func errorFor(err error, errSentence, sentence string) error {
	if errSentence == sentence {
		return err
	}
	return nil
}

// loadingText 是「等模型返回」的占位，气泡上显示成三个跳动的点。
const loadingText = "…"

// view 决定气泡上显示什么：主胶囊文字、纠错、状态点、是否灰字、要不要显示。
func view(sentence, key string, enabled bool, cur Result, curErr error, reqKey string) (text, issues string, dot int, dim, show bool) {
	switch {
	case resultKey(cur) == key && cur.Adopted:
		return "", "", dotIdle, true, false // 刚采用过：不弹
	case resultKey(cur) == key && cur.Unclear && cur.Done:
		return "没看懂这句，换个说法试试", "", dotIdle, true, true
	case resultKey(cur) == key && cur.Translation != "":
		if !cur.Done {
			// 流式输出到目前为止和原句开头一模一样：最后多半是「写得没问题」，先接着显示加载，
			// 免得先闪一下原句再变成点赞。一出现不同就开始逐字显示。
			if strings.HasPrefix(strings.TrimSpace(sentence), strings.TrimSpace(cur.Translation)) && len(cur.Issues) == 0 {
				return loadingText, "", dotWait, true, true
			}
			return cur.Translation, formatIssues(cur.Issues), dotWait, false, true
		}
		if len(cur.Issues) == 0 && strings.TrimSpace(cur.Translation) == strings.TrimSpace(sentence) {
			return "写得没问题", "", dotPraise, false, true
		}
		if len(cur.Issues) > 0 && strings.TrimSpace(cur.Translation) == strings.TrimSpace(sentence) {
			// 模型第一行照抄了原句：主胶囊显示套用纠错后的版本，和 Tab 采用的结果一致。
			return strings.TrimSpace(applyIssues(sentence, cur.Issues)), formatIssues(cur.Issues), dotReady, false, true
		}
		return cur.Translation, formatIssues(cur.Issues), dotReady, false, true
	case reqKey == key && sentence != "":
		return loadingText, "", dotWait, true, true
	case enabled && curErr != nil:
		return "请求失败：" + truncRunes(curErr.Error(), 60), "", dotIdle, true, true
	default:
		return "", "", dotIdle, true, false
	}
}
