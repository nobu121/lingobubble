#!/bin/bash
# 构建 LingoBubble.app（语泡）（只在 macOS 上运行）
#   ./build.sh          构建到 bin/LingoBubble.app
#   ./build.sh run      构建，停掉旧实例，用 open 启动（SSH 下也能进图形会话）
#                       日志：~/Library/Logs/LingoBubble.log
set -euo pipefail
cd "$(dirname "$0")"

APP="bin/LingoBubble.app"
BIN="$APP/Contents/MacOS/lingobubble"
LOG="$HOME/Library/Logs/LingoBubble.log"

rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp build/darwin/Info.plist "$APP/Contents/Info.plist"
# 开发版用单独的 Bundle ID：辅助功能授权按 Bundle ID 只记一条、还核对签名，
# 开发版（自签名）和正式版（Developer ID）共用一个 ID 会互相顶掉授权。
BUNDLE_ID=cn.iyunci.lingobubble
if [ "${RELEASE:-}" != "1" ]; then
  BUNDLE_ID=cn.iyunci.lingobubble.dev
  /usr/libexec/PlistBuddy -c "Set :CFBundleIdentifier $BUNDLE_ID" "$APP/Contents/Info.plist"
fi

# App 图标：没有就用 logo_darwin.m 画一份（logo 改了就删掉 build/darwin/AppIcon.icns 重新生成）
if [ ! -f build/darwin/AppIcon.icns ]; then
  clang -fobjc-arc -framework Cocoa -I. scripts/mkicon.m logo_darwin.m -o /tmp/lingobubble-mkicon
  /tmp/lingobubble-mkicon build/darwin/AppIcon.icns
fi
cp build/darwin/AppIcon.icns "$APP/Contents/Resources/AppIcon.icns"
cp -R build/darwin/*.lproj "$APP/Contents/Resources/" # 本地化显示名
cp build/darwin/配置说明.html "$APP/Contents/Resources/" # 菜单「配置 → 配置说明」
# 开发版带调试工具（元素检查器 ⌃⌥I，-tags dev）；正式版 RELEASE=1 ./build.sh 不编译它
TAGS="dev"
[ "${RELEASE:-}" = "1" ] && TAGS=""
VERSION=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' build/darwin/Info.plist)
CGO_ENABLED=1 go build -trimpath -tags "$TAGS" -ldflags "-s -w -X main.appVersion=$VERSION" -o "$BIN" .

# 签名：辅助功能授权认签名，签名不变重建后就不用重新授权。按顺序：
#   1. CODESIGN_ID（钥匙串里的证书名或哈希）
#   2. 开发钥匙串 ~/Library/Keychains/lingobubble-dev.keychain-db 里的「LingoBubble Dev」
#      （空密码、专门用来签名，SSH 下也能用；没有就用 scripts/setup-signing.sh 建）
#   3. 登录钥匙串里的 Apple Development 证书（SSH 下通常拿不到私钥）
#   4. 临时签名（每次构建都要重新授权辅助功能）
DEVKC="$HOME/Library/Keychains/lingobubble-dev.keychain-db"
SIGNED=""
if [ -n "${CODESIGN_ID:-}" ] && codesign --force --sign "$CODESIGN_ID" "$APP" 2>/dev/null; then
  SIGNED="$CODESIGN_ID"
fi
if [ -z "$SIGNED" ] && [ -f "$DEVKC" ]; then
  security unlock-keychain -p "" "$DEVKC" 2>/dev/null || true
  if codesign --force --keychain "$DEVKC" --sign "LingoBubble Dev" "$APP" 2>/dev/null; then
    SIGNED="LingoBubble Dev"
  fi
fi
if [ -z "$SIGNED" ]; then
  ID=$(security find-identity -v -p codesigning 2>/dev/null | awk '/Apple Development/ {print $2; exit}')
  if [ -n "$ID" ] && codesign --force --sign "$ID" "$APP" 2>/dev/null; then
    SIGNED="Apple Development"
  fi
fi
if [ -z "$SIGNED" ]; then
  codesign --force --sign - "$APP"
  SIGNED="临时（重建后需重新授权辅助功能）"
  # 临时签名每次都变，系统设置里的旧授权条目已失效；清掉它，启动时会重新弹授权框。
  tccutil reset Accessibility "$BUNDLE_ID" >/dev/null 2>&1 || true
fi
echo "已构建：${APP}（签名：${SIGNED}）"

if [ "${1:-}" = "run" ]; then
  pkill -f "LingoBubble.app/Contents/MacOS/lingobubble" 2>/dev/null && sleep 0.5 || true
  mkdir -p "$(dirname "$LOG")"
  : > "$LOG"
  open -n "$APP" --stdout "$LOG" --stderr "$LOG"
  echo "已启动，日志：${LOG}"
fi
