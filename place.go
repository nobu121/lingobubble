package main

import (
	"math"
	"strings"
)

// Rect 用 macOS AX 的全局坐标：主屏左上为原点，y 向下，单位是点。
// 转成 AppKit 坐标（左下为原点）只在 bubble_darwin.m 里做一次。
type Rect struct {
	X, Y, W, H float64
}

func (r Rect) cx() float64 { return r.X + r.W/2 }
func (r Rect) cy() float64 { return r.Y + r.H/2 }

func (r Rect) contains(x, y float64) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

const bubbleGap = 0 // 面板四周本来就有 8pt 透明边距

// placeBubble 算气泡面板左上角位置。
//
// 单行框（高度不超过两行字）：贴在输入框上方，不挡正在打的那一行。
// 多行大框：贴在光标所在行的下方（光标后面通常是空的），放不下再翻到上方。
// 横向跟着光标走；最后裁剪进光标所在屏幕的可用区域。
// panelH 是透明面板的高度，contentH 是里面胶囊实际占的高度：放不放得下按 contentH 算。
func placeBubble(f Field, work []Rect, w, panelH, contentH float64) (px, py int, above bool) {
	anchor := f.Box
	below := false
	if f.HasCaretRect && f.Box.H > 2.5*f.Caret.H {
		anchor = f.Caret
		below = true
	}
	x := f.Box.X
	if f.HasCaretRect {
		x = f.Caret.X - 24
	}
	return placeNear(anchor, x, below, work, w, panelH, contentH)
}

// placeNear 把气泡放在 anchor 的上方或下方（preferBelow 决定先试哪边，放不下就换边）。
// 胶囊在面板里贴着靠近 anchor 的一边：above 时贴底、否则贴顶，所以面板透明的部分可以超出屏幕。
func placeNear(anchor Rect, x float64, preferBelow bool, work []Rect, w, panelH, contentH float64) (px, py int, above bool) {
	if contentH <= 0 || contentH > panelH {
		contentH = panelH
	}
	var y float64 // 可见内容的顶边
	if preferBelow {
		y = anchor.Y + anchor.H + bubbleGap
	} else {
		y = anchor.Y - contentH - bubbleGap
	}
	if wa, ok := screenFor(work, anchor.cx(), anchor.cy()); ok {
		if preferBelow && y+contentH > wa.Y+wa.H {
			y = anchor.Y - contentH - bubbleGap
		} else if !preferBelow && y < wa.Y {
			y = anchor.Y + anchor.H + bubbleGap
		}
		x = clamp(x, wa.X, wa.X+wa.W-w)
		y = clamp(y, wa.Y, wa.Y+wa.H-contentH)
	}
	above = y+contentH/2 < anchor.cy()
	panelY := y
	if above {
		panelY = y + contentH - panelH
	}
	return int(math.Round(x)), int(math.Round(panelY)), above
}

// 气泡里胶囊的尺寸，和 bubble_darwin.m 里的常量一致。
const (
	panelMargin = 8
	mainPillH   = 30
	issuePillH  = 24
	pillGap     = 4
	lineH       = 17 // 主胶囊多行时每多一行加的高度
)

// contentHeight 估算胶囊实际占的高度：主胶囊 mainLines 行 + issues 个小胶囊。
func contentHeight(mainLines, issues int) float64 {
	if mainLines < 1 {
		mainLines = 1
	}
	return float64(2*panelMargin + mainPillH + (mainLines-1)*lineH + issues*(issuePillH+pillGap))
}

// hintRow：多行时提示文字挪到正文下方，多占一行（约 18pt）。
func hintRow(lines int, hint string) float64 {
	if lines > 1 && hint != "" {
		return 18
	}
	return 0
}

// estimateLines 粗估一段文字在主胶囊里折成几行（约 480pt 宽，13pt 字：汉字约 13pt、其他约 7pt）。
func estimateLines(text string, maxLines int) int {
	lines := 0
	for _, para := range strings.Split(text, "\n") {
		width := 0.0
		for _, r := range para {
			if r > 0x2E80 {
				width += 13
			} else {
				width += 7
			}
		}
		lines += max(1, int(math.Ceil(width/490)))
	}
	return min(max(lines, 1), maxLines)
}

// estimateWidth 粗估一行文字的宽度（13pt：汉字约 13pt、其他约 7pt）。
func estimateWidth(text string) float64 {
	w := 0.0
	for _, r := range text {
		if r > 0x2E80 {
			w += 13
		} else {
			w += 7
		}
	}
	return w
}

// placeUnder 把一条单行提示放在 anchor（菜单栏 / 托盘图标）正下方（底部放不下就放上方）：胶囊左端对着图标，
// 放不下就让胶囊右端贴屏幕边。按胶囊实际宽度算（面板 560 宽，透明部分可以超出屏幕）。
func placeUnder(anchor Rect, text string, work []Rect, contentH float64) (int, int) {
	pillW := estimateWidth(text) + 16 + 7 + 2*15 + 2*panelMargin // 状态灯 + 间距 + 左右内边距 + 面板边距
	x := anchor.X - 10
	y := anchor.Y + anchor.H + bubbleGap
	if wa, ok := screenFor(work, anchor.cx(), anchor.cy()); ok {
		x = clamp(x, wa.X, wa.X+wa.W-pillW)
		y = max(y, wa.Y)
		if y+contentH > wa.Y+wa.H {
			y = anchor.Y - contentH // 图标在屏幕底部（Windows 任务栏）：提示放在图标上方
		}
	}
	return int(math.Round(x)), int(math.Round(y))
}

// placeSaved 按用户拖过的偏移放气泡（相对输入框左上角），再裁进输入框所在的屏幕。
func placeSaved(f Field, p BubblePos, work []Rect, w, h float64) (int, int) {
	x, y := f.Box.X+p.DX, f.Box.Y+p.DY
	if wa, ok := screenFor(work, f.Box.cx(), f.Box.cy()); ok {
		x = clamp(x, wa.X, wa.X+wa.W-w)
		y = clamp(y, wa.Y, wa.Y+wa.H-h)
	}
	return int(math.Round(x)), int(math.Round(y))
}

// screenFor 找包含该点的屏幕；都不包含就取最近的。
func screenFor(work []Rect, x, y float64) (Rect, bool) {
	if len(work) == 0 {
		return Rect{}, false
	}
	best, bestD := work[0], math.Inf(1)
	for _, r := range work {
		if r.contains(x, y) {
			return r, true
		}
		dx := math.Max(0, math.Max(r.X-x, x-(r.X+r.W)))
		dy := math.Max(0, math.Max(r.Y-y, y-(r.Y+r.H)))
		if d := dx*dx + dy*dy; d < bestD {
			best, bestD = r, d
		}
	}
	return best, true
}

func clamp(v, lo, hi float64) float64 {
	if hi < lo {
		return lo
	}
	return math.Min(math.Max(v, lo), hi)
}
