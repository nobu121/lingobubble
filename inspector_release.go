//go:build !(darwin && dev)

package main

// 正式版：没有元素检查器（代码不编译进来），菜单里的「调试」一组隐藏，⌃⌥I 不注册。

func isDevBuild() bool { return false }

func inspectorToggle() {}
