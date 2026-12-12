//go:build darwin || windows

package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// 语泡输入框（⌃⌥W）：读不到输入框的 App（微信等）里，在原输入框附近弹出我们自己的输入框。
// 在里面写时，检查流程和普通输入框完全一样（主循环把它当成一个读得到的输入框）；
// Enter 把内容粘贴回原输入框的光标处，不替用户发送。
// 窗口本身由各平台实现（compose_darwin.* / compose_windows.go）：
//   nativeComposeOpen / Close / IsOpen / SetTitle / Snapshot / Replace，以及 pasteOnly。

// composeBundle 是语泡输入框在主循环里的「App」标识：总是启用，不进白名单。
const composeBundle = "lingobubble.compose"

var (
	composeMu       sync.Mutex
	composeApp      string // 目标 App 名
	composeBundleID string // 目标 App 的标识：草稿按它记
	composeDrafts   map[string]string

	// 按 ⌃⌥W 时读到的原输入框：Windows 上输入框要占前台才能打字，填回时就按它判断（见 composeTargetField）
	composeOrig   Field
	composeOrigOK bool
)

// 草稿按 App 存在配置目录的 drafts.json（600 权限），语泡或目标 App 重启后也不丢。
func draftsPath() string { return filepath.Join(filepath.Dir(configPath()), "drafts.json") }

func loadDrafts() {
	if composeDrafts != nil {
		return
	}
	composeDrafts = map[string]string{}
	if b, err := os.ReadFile(draftsPath()); err == nil {
		_ = json.Unmarshal(b, &composeDrafts)
	}
}

func saveDrafts() {
	b, _ := json.MarshalIndent(composeDrafts, "", "  ")
	_ = os.WriteFile(draftsPath(), b, 0o600)
}

func composeIsOpen() bool { return nativeComposeIsOpen() }

// openCompose 在 (x, y) 附近打开输入框，带上这个 App 上次关掉、没填回的草稿。
func openCompose(x, y float64, app, bundleID string, pid int) {
	composeMu.Lock()
	loadDrafts()
	composeApp, composeBundleID = app, bundleID
	prefill := composeDrafts[bundleID]
	composeMu.Unlock()
	_, target := settings.Langs()
	title := "写给 " + app
	if app == "" {
		title = ""
	}
	nativeComposeOpen(x, y, prefill, title, pid, target.Label)
	log.Printf("[lingo] 打开语泡输入框（%s，草稿 %d 字）", app, len([]rune(prefill)))
}

// composeField 把语泡输入框当成一个普通输入框交给主循环。
func composeField() (Field, bool) {
	text, caret, box, caretRect, ok := nativeComposeSnapshot()
	if !ok {
		return Field{}, false
	}
	composeMu.Lock()
	app := composeApp
	composeMu.Unlock()
	return Field{
		App: app + " · 语泡输入框", BundleID: composeBundle, Role: "AXTextArea", Compose: true,
		Value: text, ValueLen: utf16Len(text), CaretLoc: caret, CaretLen: 0,
		HasRect: true, Box: box, HasCaretRect: true, Caret: caretRect,
		Editable: true,
	}, true
}

// composeReplaceRange 采用建议：直接改语泡输入框里的文字（进撤销栈）。
func composeReplaceRange(loc, n int, expect, text string) int {
	if nativeComposeReplace(loc, n, expect, text) {
		return 0
	}
	return -2
}

func composeSetTitle(title string, warn bool) { nativeComposeSetTitle(title, warn) }

// composeSubmit：Enter。把内容粘贴回原 App 的光标处。
func composeSubmit() {
	f, ok := composeField()
	if !ok {
		return
	}
	// 肯定没地方填（桌面、没有前台 App）：粘贴会落空、内容就丢了。不填、不关，提示先去点输入框。
	// 说不准（读到的焦点不像输入框、整个 App 读不到）：照常填，填完把内容留在剪贴板里，没填进去可以自己粘贴。
	dest := destSure
	if strings.TrimSpace(f.Value) != "" {
		t, tok := composeTargetField()
		if dest = composeTarget(t, tok); dest == destNone {
			composeSetTitle("没选中输入框：先点一下要填入的地方，再按 "+hotkeyLabel(settings.Get().Hotkeys.Compose)+" 回来", true)
			return
		}
	}
	text := strings.TrimRight(f.Value, "\r\n")
	composeMu.Lock()
	loadDrafts()
	delete(composeDrafts, composeBundleID)
	saveDrafts()
	composeMu.Unlock()
	nativeComposeClose()
	if strings.TrimSpace(text) == "" {
		return
	}
	done := "已填入 · 发送前可以再看一眼"
	if dest == destUnsure {
		done = "已填入 · 没填进去的话按 " + pasteKey + " 粘贴（内容在剪贴板里）"
	}
	go func() {
		time.Sleep(150 * time.Millisecond) // 等焦点回到原 App 的输入框
		pasteOnly(text)                    // 只在光标处粘贴，不碰原输入框里已有的内容
		log.Printf("[lingo] 语泡输入框填入 %d 字", len([]rune(text)))
		showToastFor(done, 3*time.Second)
		if dest == destUnsure {
			time.Sleep(700 * time.Millisecond) // 等粘贴后恢复原剪贴板（0.5 秒）之后，再把内容放回去
			setPasteboard(text)
		}
	}()
}

// closeCompose 关掉输入框；keepDraft 时把没填回的内容记下，下次在同一个 App 里打开接着写。
func closeCompose(keepDraft bool) {
	if !composeIsOpen() {
		return
	}
	if keepDraft {
		if f, ok := composeField(); ok {
			composeMu.Lock()
			loadDrafts()
			if strings.TrimSpace(f.Value) != "" {
				composeDrafts[composeBundleID] = f.Value
			} else {
				delete(composeDrafts, composeBundleID) // 清空后关掉：不再留草稿
			}
			saveDrafts()
			composeMu.Unlock()
		}
	}
	nativeComposeClose()
}
