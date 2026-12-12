#!/bin/bash
# 打正式版并公证：通用二进制（Apple 芯片 + Intel）→ Developer ID 签名（加固运行时 + 时间戳）
# → 公证 → staple → 打 dmg → dmg 也签名、公证、staple → 验证。只在 macOS 上运行。
#
# 用法：
#   ./scripts/release.sh                 # 版本号取 build/darwin/Info.plist
#   VERSION=0.2.0 ./scripts/release.sh   # 指定版本号（写进 App 的 Info.plist）
#   SKIP_NOTARIZE=1 ./scripts/release.sh # 只编译、签名、打 dmg，不上传公证（先试签名）
#   NOTES="修复…" ./scripts/release.sh   # 更新说明（写进 latest.json，App 菜单悬停时显示）；或 NOTES_FILE=…
#
# 产物：bin/release/ 下的 dmg（给人下载）、zip（在线更新用）、latest.json；再用 scripts/publish.sh 发布。
#
# 一次性准备（见 README「发布与公证」）：
#   1. Developer ID Application 证书（Xcode → 设置 → 账户 → 管理证书 → + → Developer ID Application）
#   2. 公证凭据：xcrun notarytool store-credentials lingo-notary --apple-id … --team-id … --password <App 专用密码>
#
# 可选环境变量：
#   DEVELOPER_ID    签名身份（证书名或哈希）；不填就在钥匙串里找第一个「Developer ID Application」
#   NOTARY_PROFILE  公证凭据名，默认 lingo-notary
#   SIGN_KEYCHAIN   证书所在的钥匙串（SSH 里签名时用专用钥匙串，见 README「发布与公证」）
#   MIRROR_BASE     镜像的下载地址前缀：写进 latest.json 的 mirrors，App 先从镜像下，
#                   完整地址是 \$MIRROR_BASE/v<版本>/<zip 文件名>（上传到镜像见 publish.sh 的 MIRROR_SCRIPT）
set -euo pipefail
cd "$(dirname "$0")/.."

MIN_MACOS=13.0 # Go 1.27 编出来的代码要求 macOS 13
NOTARY_PROFILE="${NOTARY_PROFILE:-lingo-notary}"
OUT=bin/release
APP="$OUT/LingoBubble.app"
PLIST=build/darwin/Info.plist
VERSION="${VERSION:-$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$PLIST")}"
KC_ARGS=()
if [ -n "${SIGN_KEYCHAIN:-}" ]; then
  security unlock-keychain -p "" "$SIGN_KEYCHAIN" 2>/dev/null || true
  KC_ARGS=(--keychain "$SIGN_KEYCHAIN")
fi

# ── 签名身份 ─────────────────────────────────────────────
ID="${DEVELOPER_ID:-}"
if [ -z "$ID" ]; then
  ID=$(security find-identity -v -p codesigning ${SIGN_KEYCHAIN:+"$SIGN_KEYCHAIN"} 2>/dev/null \
       | awk -F'"' '/Developer ID Application/ {print $2; exit}')
fi
if [ -z "$ID" ]; then
  echo "没找到 Developer ID Application 证书。"
  echo "在 Xcode → 设置 → 账户 → 选中你的账号 → 管理证书 → 左下角 + → Developer ID Application 创建，再重跑。"
  exit 1
fi
echo "签名身份：${ID}"
echo "版本：${VERSION}"

# ── 编译：两种架构分别编，再合成通用二进制 ─────────────────────
rm -rf "$OUT"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
for pair in arm64:arm64 amd64:x86_64; do
  goarch=${pair%%:*}; carch=${pair##*:}
  echo "编译 ${carch}…"
  CGO_ENABLED=1 GOOS=darwin GOARCH=$goarch CC="clang -arch $carch" \
    CGO_CFLAGS="-mmacosx-version-min=$MIN_MACOS" CGO_LDFLAGS="-mmacosx-version-min=$MIN_MACOS" \
    go build -trimpath -ldflags "-s -w -X main.appVersion=$VERSION" -o "$OUT/lingobubble-$goarch" . # 正式版：不带 -tags dev（没有检查器）
done
lipo -create -output "$APP/Contents/MacOS/lingobubble" "$OUT/lingobubble-arm64" "$OUT/lingobubble-amd64"
rm -f "$OUT/lingobubble-arm64" "$OUT/lingobubble-amd64"
lipo -info "$APP/Contents/MacOS/lingobubble"

# ── App 包：Info.plist（写进版本号）+ 图标 ───────────────────────
cp "$PLIST" "$APP/Contents/Info.plist"
/usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString $VERSION" "$APP/Contents/Info.plist"
/usr/libexec/PlistBuddy -c "Set :CFBundleVersion $VERSION" "$APP/Contents/Info.plist"
/usr/libexec/PlistBuddy -c "Set :LSMinimumSystemVersion $MIN_MACOS" "$APP/Contents/Info.plist"
if [ ! -f build/darwin/AppIcon.icns ]; then
  clang -fobjc-arc -framework Cocoa -I. scripts/mkicon.m logo_darwin.m -o /tmp/lingobubble-mkicon
  /tmp/lingobubble-mkicon build/darwin/AppIcon.icns
fi
cp build/darwin/AppIcon.icns "$APP/Contents/Resources/AppIcon.icns"
cp -R build/darwin/*.lproj "$APP/Contents/Resources/" # 本地化显示名
cp build/darwin/配置说明.html "$APP/Contents/Resources/" # 菜单「配置 → 配置说明」

# ── 签名：加固运行时 + 时间戳（公证的硬性要求）─────────────────────
codesign --force --options runtime --timestamp ${KC_ARGS[@]+"${KC_ARGS[@]}"} --sign "$ID" "$APP"
codesign --verify --deep --strict --verbose=2 "$APP"

notarize() { # $1：要公证的文件（zip / dmg）
  if [ "${SKIP_NOTARIZE:-}" = "1" ]; then
    echo "跳过公证：${1}"
    return 0
  fi
  echo "上传公证：${1}（一般几分钟）…"
  local out id status
  out=$(xcrun notarytool submit "$1" --keychain-profile "$NOTARY_PROFILE" ${SIGN_KEYCHAIN:+--keychain "$SIGN_KEYCHAIN"} --wait 2>&1) || true
  echo "$out"
  id=$(echo "$out" | awk '/^ *id:/ {print $2; exit}')
  status=$(echo "$out" | awk '/^ *status:/ {print $2}' | tail -1)
  if [ "$status" != "Accepted" ]; then
    echo "公证没通过（${status}），日志："
    [ -n "$id" ] && xcrun notarytool log "$id" --keychain-profile "$NOTARY_PROFILE" ${SIGN_KEYCHAIN:+--keychain "$SIGN_KEYCHAIN"} || true
    exit 1
  fi
}

# ── App 公证 + staple ────────────────────────────────────
ditto -c -k --keepParent "$APP" "$OUT/LingoBubble.zip"
notarize "$OUT/LingoBubble.zip"
[ "${SKIP_NOTARIZE:-}" = "1" ] || xcrun stapler staple "$APP"
rm -f "$OUT/LingoBubble.zip"

# ── 在线更新包：staple 之后的 App 重新压缩，生成 latest.json（scripts/publish.sh 上传）──
ZIP="$OUT/LingoBubble-$VERSION.zip"
ditto -c -k --keepParent "$APP" "$ZIP"
RELEASES_REPO=https://github.com/nobu121/lingobubble # 和 update.go 的 releasesRepo 一致
NOTES_TEXT="${NOTES:-}"
[ -n "${NOTES_FILE:-}" ] && NOTES_TEXT=$(cat "$NOTES_FILE")
VERSION="$VERSION" ZIP="$ZIP" MIN="$MIN_MACOS" REPO="$RELEASES_REPO" NOTES_TEXT="$NOTES_TEXT" MIRROR_BASE="${MIRROR_BASE:-}" /usr/bin/python3 - > "$OUT/latest.json" <<'PY'
import hashlib, json, os
z = os.environ["ZIP"]; v = os.environ["VERSION"]; repo = os.environ["REPO"]
base = os.environ.get("MIRROR_BASE", "").rstrip("/")
info = {
    "version": v,
    "notes": os.environ.get("NOTES_TEXT", ""),
    "url": f"{repo}/releases/download/v{v}/{os.path.basename(z)}",
    "mirrors": [f"{base}/v{v}/{os.path.basename(z)}"] if base else [],
    "sha256": hashlib.sha256(open(z, "rb").read()).hexdigest(),
    "size": os.path.getsize(z),
    "min_macos": os.environ["MIN"],
    "page": f"{repo}/releases",
}
if not info["mirrors"]:
    del info["mirrors"]
print(json.dumps(info, ensure_ascii=False, indent=2))
PY
echo "更新包：$ZIP"

# ── dmg：App + 「应用程序」快捷方式，签名、公证、staple ────────────────
DMG="$OUT/LingoBubble-$VERSION.dmg"
STAGE=$(mktemp -d)
cp -R "$APP" "$STAGE/"
ln -s /Applications "$STAGE/Applications"
cp build/darwin/配置说明.html "$STAGE/"
hdiutil create -volname "语泡 LingoBubble" -srcfolder "$STAGE" -ov -format UDZO "$DMG" >/dev/null
rm -rf "$STAGE"
codesign --force --timestamp ${KC_ARGS[@]+"${KC_ARGS[@]}"} --sign "$ID" "$DMG"
notarize "$DMG"
[ "${SKIP_NOTARIZE:-}" = "1" ] || xcrun stapler staple "$DMG"

# ── 验证 ────────────────────────────────────────────────
echo
spctl -a -vv -t exec "$APP" || true
spctl -a -vv -t open --context context:primary-signature "$DMG" || true
echo
echo "完成：${DMG}"
echo "发布到公开仓库（Release 附件 + latest.json）：./scripts/publish.sh $VERSION"
