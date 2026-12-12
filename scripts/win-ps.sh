#!/bin/bash
# 在测试机（ssh 别名 win）的桌面会话里跑一个 PowerShell 脚本，打印它的输出（UI Automation 之类要在桌面会话里才看得到窗口）。
#   scripts/win-ps.sh 本地脚本.ps1
# 脚本会被加上 UTF-8 BOM 拷过去；输出写到 %TEMP%\lb-ps.out（UTF-8）。
set -euo pipefail
HOST="${WIN_HOST:-win}"
TMP=$(mktemp)
{ printf '\xEF\xBB\xBF'; sed '1s/^\xEF\xBB\xBF//' "$1"; } > "$TMP"
scp -q "$TMP" "$HOST:LingoBubble/lb-ps.ps1"
rm -f "$TMP"
ssh "$HOST" "Remove-Item \"\$env:TEMP\\lb-ps.out\",\"\$env:TEMP\\lb-ps.done\" -ErrorAction SilentlyContinue; schtasks /Create /F /TN LingoBubblePS /TR \"conhost.exe --headless powershell -NoProfile -ExecutionPolicy Bypass -Command & { & \$env:USERPROFILE\\LingoBubble\\lb-ps.ps1 *> \$env:TEMP\\lb-ps.out; Set-Content \$env:TEMP\\lb-ps.done 1 }\" /SC ONCE /ST 00:00 /IT 2>\$null | Out-Null; schtasks /Run /TN LingoBubblePS | Out-Null; for (\$i=0; \$i -lt 240 -and !(Test-Path \"\$env:TEMP\\lb-ps.done\"); \$i++) { Start-Sleep -Milliseconds 250 }; [Console]::OutputEncoding=[Text.Encoding]::UTF8; Get-Content \"\$env:TEMP\\lb-ps.out\" -Encoding Unicode"
