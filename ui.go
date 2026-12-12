package main

import "sync/atomic"

// 各平台界面层共用的常量和状态。

// 透明面板的最大尺寸；可见的只是里面的胶囊（1 条译文 + 最多 3 条纠错），和 bubble_darwin.h 一致。
const (
	bubbleW = 560.0
	bubbleH = 220.0
)

// 状态点，和 bubble_darwin.h 的 BUBBLE_DOT_* 一致。
const (
	dotIdle   = 0
	dotWait   = 1
	dotReady  = 2
	dotPraise = 3 // 写得没问题：状态点换成大拇指，带点赞动画
)

// 快捷键编号，与 onHotKey 的分发对应。
const (
	hkToggleApp   = 1
	hkCycleTarget = 2
	hkAdopt       = 3
	hkDismiss     = 4
	hkTranslate   = 5
	hkCheck       = 6
	hkInspect     = 7 // 开发版：元素检查器
	hkCompose     = 8 // 语泡输入框
)

var paused atomic.Bool

// bubbleVisible：气泡正在显示（自动更新要等它收起，免得用着用着重启）。
var bubbleVisible atomic.Bool

var selectionModes = []string{"off", "button", "auto"}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
