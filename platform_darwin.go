package main

import (
	"os"
	"os/exec"
	"path/filepath"
)

// logFilePath：开发版（build.sh run）把输出写到 ~/Library/Logs/LingoBubble.log；正式版没有日志文件。
func logFilePath() string {
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, "Library", "Logs", "LingoBubble.log")
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// openURL 用默认浏览器打开网址。
func openURL(u string) { _ = exec.Command("open", u).Start() }

// undoKey 是提示里的撤销键。
const undoKey = "⌘Z"

// openTextFile 用文本编辑器打开文件（配置文件）。
func openTextFile(path string) { _ = exec.Command("open", "-t", path).Start() }

// attachConsole：macOS 的命令行模式本来就有终端输出，不用做事。
func attachConsole() {}

// pasteKey 是提示里的粘贴键。
const pasteKey = "⌘V"
