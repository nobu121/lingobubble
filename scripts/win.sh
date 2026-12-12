#!/bin/bash
# 在测试机（ssh 别名 win）的桌面上执行一串动作并取回截图，动作写法见 win-input.ps1。例：
#   scripts/win.sh 'run notepad;; sleep 1500;; type Hello world;; sleep 2000;; shot'
# win-input.ps1 要带 UTF-8 BOM（Windows PowerShell 5.1 把不带 BOM 的脚本当 GBK 读，中文注释会吃掉换行）。
# 截图存到 ${SHOT_DIR:-/tmp}/lb-shot-N.jpg，打印路径。SSH 会话看不到桌面，所以用计划任务在桌面会话里跑。
set -euo pipefail
cd "$(dirname "$0")"
HOST="${WIN_HOST:-win}"
DIR="${SHOT_DIR:-/tmp}"
TMP=$(mktemp)
printf '%s' "$1" > "$TMP"
scp -q win-input.ps1 "$HOST:LingoBubble/win-input.ps1"
scp -q "$TMP" "$HOST:LingoBubble/win-input.txt"
rm -f "$TMP"
N=$(ssh "$HOST" "Remove-Item \"\$env:TEMP\\lb-input.done\",\"\$env:TEMP\\lb-shot-*.jpg\" -ErrorAction SilentlyContinue; schtasks /Create /F /TN LingoBubbleInput /TR \"conhost.exe --headless powershell -NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File \$env:USERPROFILE\\LingoBubble\\win-input.ps1\" /SC ONCE /ST 00:00 /IT 2>\$null | Out-Null; schtasks /Run /TN LingoBubbleInput | Out-Null; for (\$i=0; \$i -lt 240 -and !(Test-Path \"\$env:TEMP\\lb-input.done\"); \$i++) { Start-Sleep -Milliseconds 250 }; (Get-Content \"\$env:TEMP\\lb-input.done\" -ErrorAction SilentlyContinue) -as [int]" | tr -d '\r')
for i in $(seq 1 "${N:-0}"); do
  scp -q "$HOST:AppData/Local/Temp/lb-shot-$i.jpg" "$DIR/lb-shot-$i.jpg" && echo "$DIR/lb-shot-$i.jpg"
done
