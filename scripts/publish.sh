#!/bin/bash
# 把 release.sh 打好的版本发布到 GitHub Releases（代码仓库自己的 Releases，不用单独仓库）：
#   1. 建 Release v<版本>（先标成预发布），上传 dmg、zip、latest.json；
#      有 scripts/release-windows.sh 打好的 Windows 安装包和 zip 也一起传
#   2. 核对 GitHub 记下的附件 SHA-256 和 latest.json 一致（不整包下载：有的网络连 GitHub 很慢）
#   3. 有镜像就上传到镜像：运行 $MIRROR_SCRIPT <版本号>（仓库外的脚本，自己负责上传、校验、
#      更新镜像那边的 latest.json；失败就停在这里）。镜像地址由 release.sh 的 MIRROR_BASE 写进 latest.json
#   4. 最后才转成正式版并标为 latest——App 读的是「最新正式 Release」里的 latest.json，
#      前面任何一步失败，用户都不会收到这个版本
#
# 用法：先打 tag 并推上去，再发布
#   git tag -a v0.3.0 -m "语泡 0.3.0" && git push origin v0.3.0
#   ./scripts/publish.sh 0.3.0
#
# 需要 GitHub CLI（brew install gh）并已登录（gh auth login），账号对仓库有写权限。
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${1:?用法：./scripts/publish.sh <版本号>}"
REPO="${REPO:-nobu121/lingobubble}" # 和 update.go 的 releasesRepo 一致
OUT=bin/release
DMG="$OUT/LingoBubble-$VERSION.dmg"
ZIP="$OUT/LingoBubble-$VERSION.zip"
JSON="$OUT/latest.json"
TAG="v$VERSION"
WIN_SETUP="bin/windows/release/LingoBubble-Setup-$VERSION.exe"
WIN_ZIP="bin/windows/release/LingoBubble-$VERSION-windows-x64.zip"

for f in "$DMG" "$ZIP" "$JSON"; do
  [ -f "$f" ] || { echo "缺少 ${f}，先运行 VERSION=${VERSION} ./scripts/release.sh"; exit 1; }
done
grep -q "\"version\": \"$VERSION\"" "$JSON" || { echo "$JSON 不是 $VERSION 的"; exit 1; }
ASSETS=("$DMG" "$ZIP" "$JSON")
if [ -f "$WIN_SETUP" ]; then
  ASSETS+=("$WIN_SETUP" "$WIN_ZIP")
else
  echo "注意：没有 Windows 安装包（${WIN_SETUP}），这次只发 Mac 版；要一起发先运行 VERSION=${VERSION} ./scripts/release-windows.sh"
fi

command -v gh >/dev/null || { echo "没找到 gh：brew install gh"; exit 1; }
gh auth status >/dev/null 2>&1 || { echo "gh 未登录：先运行 gh auth login"; exit 1; }

# ── 1. Release（已存在就补传附件）──────────────────────────
if gh release view "$TAG" --repo "$REPO" >/dev/null 2>&1; then
  echo "Release $TAG 已存在，补传附件"
  gh release upload "$TAG" "${ASSETS[@]}" --repo "$REPO" --clobber
else
  NOTES=$(/usr/bin/python3 -c "import json; print(json.load(open('$JSON')).get('notes',''))")
  BODYF=$(mktemp)
  { [ -n "$NOTES" ] && printf '%s\n\n' "$NOTES"
    echo "Mac：下载 dmg，打开后把语泡拖进「应用程序」。需要 macOS 13 及以上，支持 Apple 芯片和 Intel。"
    [ -f "$WIN_SETUP" ] && printf '\nWindows：下载 %s 安装（不需要管理员权限），或用免安装的 %s。需要 Windows 10 及以上（64 位）。\n' \
      "$(basename "$WIN_SETUP")" "$(basename "$WIN_ZIP")"; } > "$BODYF"
  # --verify-tag：tag 必须已经推到 GitHub，免得 gh 在默认分支的最新提交上自动建 tag
  gh release create "$TAG" "${ASSETS[@]}" --repo "$REPO" --verify-tag --prerelease \
    --title "语泡 $TAG" --notes-file "$BODYF"
  rm -f "$BODYF"
fi

# ── 2. GitHub 上的附件和本地一致 ─────────────────────────────
WANT=$(/usr/bin/python3 -c "import json; print(json.load(open('$JSON'))['sha256'])")
GOT=$(gh api "repos/$REPO/releases/tags/$TAG" --jq ".assets[] | select(.name == \"$(basename "$ZIP")\") | .digest")
[ "$GOT" = "sha256:$WANT" ] || { echo "GitHub 上的更新包对不上（${GOT:-没有记录}），Release 还是预发布，用户收不到"; exit 1; }
echo "GitHub 附件校验通过"

# ── 3. 镜像 ────────────────────────────────────────────
if [ -n "${MIRROR_SCRIPT:-}" ]; then
  echo "上传到镜像：$MIRROR_SCRIPT"
  "$MIRROR_SCRIPT" "$VERSION" || { echo "镜像上传失败，Release 还是预发布，用户收不到"; exit 1; }
elif grep -q '"mirrors"' "$JSON"; then
  echo "latest.json 里有镜像地址，但没设 MIRROR_SCRIPT：先上传到镜像再发布"; exit 1
fi

# ── 4. 转正式版、标为 latest ─────────────────────────────────
gh release edit "$TAG" --repo "$REPO" --prerelease=false --latest
LATEST="https://github.com/$REPO/releases/latest/download/latest.json"
curl -sSfL "$LATEST" | grep -q "\"version\": \"$VERSION\"" \
  || echo "注意：${LATEST} 还不是 ${VERSION}（GitHub 偶尔有几分钟缓存），稍后再确认一下"
echo
echo "已发布 ${TAG}：https://github.com/$REPO/releases/tag/$TAG"
echo "已装的语泡会在一天内（或菜单「检查更新…」时）收到更新。"
