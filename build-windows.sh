#!/bin/bash
# 构建 Windows 版（纯 Go，不用 cgo，在 Mac 上交叉编译）
#   ./build-windows.sh          构建到 bin/windows/（LingoBubble.exe + 配置说明.html）
#   ./build-windows.sh run      构建，拷到测试机 $WIN_HOST（默认 ssh 别名 win）的 %USERPROFILE%\LingoBubble，
#                               停掉旧实例，用计划任务在用户的桌面会话里启动（SSH 会话里直接启动看不到界面）
#                               日志：%LOCALAPPDATA%\LingoBubble\LingoBubble.log
#   ARCH=arm64 ./build-windows.sh   Arm 版 Windows
set -euo pipefail
cd "$(dirname "$0")"

ARCH="${ARCH:-amd64}"
OUT="bin/windows"
VERSION="${VERSION:-$(sed -n '/CFBundleShortVersionString/{n;s/.*<string>\(.*\)<\/string>.*/\1/p;}' build/darwin/Info.plist)}"
mkdir -p "$OUT"
GOOS=windows GOARCH="$ARCH" CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -H windowsgui -X main.appVersion=$VERSION" -o "$OUT/LingoBubble.exe" .
cp build/darwin/配置说明.html "$OUT/"
echo "已构建 $OUT/LingoBubble.exe（$VERSION，$ARCH）"

if [ "${1:-}" = "run" ]; then
  HOST="${WIN_HOST:-win}"
  # 测试机的 SSH 默认 shell 是 PowerShell
  ssh "$HOST" 'Stop-Process -Name LingoBubble -Force -ErrorAction SilentlyContinue; New-Item -ItemType Directory -Force "$env:USERPROFILE\LingoBubble" | Out-Null'
  sleep 1
  scp -q "$OUT/LingoBubble.exe" "$OUT/配置说明.html" "$HOST:LingoBubble/"
  ssh "$HOST" 'schtasks /Create /F /TN LingoBubbleDev /TR "$env:USERPROFILE\LingoBubble\LingoBubble.exe" /SC ONCE /ST 00:00 /IT | Out-Null; schtasks /Run /TN LingoBubbleDev'
  echo "已在 $HOST 上启动；日志：ssh $HOST 'Get-Content \$env:LOCALAPPDATA\\LingoBubble\\LingoBubble.log -Encoding UTF8'"
fi
