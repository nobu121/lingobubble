//go:build !darwin && !windows

package main

import (
	"fmt"
	"os"
)

// 非 macOS 上只支持 --check（测模型配置），界面部分只有 macOS 实现。
func main() {
	if args, ok := hasFlag("--check"); ok {
		os.Exit(runCheck(args))
	}
	if args, ok := hasFlag("--usage"); ok {
		os.Exit(runUsage(args))
	}
	fmt.Println("目前只支持 macOS；可以用 --check 测试模型配置")
	os.Exit(2)
}

const undoKey = "Ctrl+Z"
