//go:build darwin && dev

package main

/*
#include "inspector_darwin.h"
*/
import "C"

// 开发版（go build -tags dev，build.sh 默认）：带元素检查器 ⌃⌥I。
// 正式版（RELEASE=1 ./build.sh）不带这个标签，inspector_darwin.m 也不参与编译。

func isDevBuild() bool { return true }

func inspectorToggle() { C.inspector_toggle() }
