#!/bin/bash
# 一条命令发版（在维护者的 Mac 上、自己的终端里运行）：
#   检查 → 测试 → 改版本号 → Windows 包（签名）→ Mac 包（签名 + 公证）→ 提交、打 tag、推送 → 发布到 GitHub Releases
#
# 用法：
#   NOTES="修复…" ./scripts/ship.sh 0.3.0        # 更新说明也可以用 NOTES_FILE=…
#   SKIP_WINDOWS=1 ./scripts/ship.sh 0.3.0       # 只发 Mac 版
#   YES=1 ./scripts/ship.sh 0.3.0                # SimplySign 已经登录，不再停下来确认
#   有镜像时带上 MIRROR_BASE（release.sh 用）和 MIRROR_SCRIPT（publish.sh 用），见这两个脚本的说明
#
# 需要人参与的只有一步：Windows 签名前在 SimplySign Desktop 用手机令牌登录（脚本一开始就检查，之后可以走开）。
# 其余前提见 docs/development.md「发布与公证」：Developer ID 证书、公证凭据、gh 已登录。
#
# 任何一步失败都停下：提交之前失败会把 Info.plist 的版本号改回去；推送之后失败，修好后直接重跑
# ./scripts/publish.sh <版本号> 即可（它会沿用已有的 Release 补传附件）。
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${1:?用法：NOTES=\"更新说明\" ./scripts/ship.sh <版本号>}"
TAG="v$VERSION"
PLIST=build/darwin/Info.plist
export PATH=/opt/homebrew/bin:$PATH

step() { printf '\n\033[1m── %s\033[0m\n' "$*"; }
die() { echo "✗ $*" >&2; exit 1; }

# ── 0. 检查：先把会失败的都查一遍，免得公证等了几分钟才发现 ─────────────
step "检查"
[ "$(uname)" = "Darwin" ] || die "只能在 macOS 上运行"
echo "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || die "版本号要写成 x.y.z，比如 0.3.0"

[ -z "$(git status --porcelain)" ] || die "工作区有没提交的改动，先提交或暂存"
BRANCH=$(git rev-parse --abbrev-ref HEAD)
[ "$BRANCH" = "main" ] || die "要在 main 分支上发版（现在在 ${BRANCH}）"
git fetch -q origin main --tags
[ "$(git rev-parse HEAD)" = "$(git rev-parse origin/main)" ] || die "本地 main 和 origin/main 不一致，先 pull / push"
if git rev-parse -q --verify "refs/tags/$TAG" >/dev/null || git ls-remote --exit-code --tags origin "$TAG" >/dev/null 2>&1; then
  die "tag $TAG 已经存在"
fi

CUR=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$PLIST")
/usr/bin/python3 -c "import sys; a=tuple(map(int,'$VERSION'.split('.'))); b=tuple(map(int,'$CUR'.split('.'))); sys.exit(0 if a>b else 1)" \
  || die "新版本 $VERSION 要比当前的 $CUR 大（App 会拒绝装不比自己新的更新）"

if [ -z "${NOTES:-}" ] && [ -z "${NOTES_FILE:-}" ]; then
  echo "注意：没有更新说明（NOTES=\"…\" 或 NOTES_FILE=…），菜单里悬停更新时会是空的"
fi
[ -z "${NOTES_FILE:-}" ] || [ -f "$NOTES_FILE" ] || die "找不到 NOTES_FILE：${NOTES_FILE}"

command -v gh >/dev/null || die "没找到 gh：brew install gh"
gh auth status >/dev/null 2>&1 || die "gh 未登录：先运行 gh auth login"
security find-identity -v -p codesigning ${SIGN_KEYCHAIN:+"$SIGN_KEYCHAIN"} 2>/dev/null | grep -q "Developer ID Application" \
  || die "钥匙串里没有 Developer ID Application 证书"

if [ "${SKIP_WINDOWS:-}" != "1" ]; then
  for tool in jsign makensis; do
    command -v "$tool" >/dev/null || die "缺少 ${tool}：brew install ${tool}"
  done
  PKCS11_LIB="${PKCS11_LIB:-/usr/local/lib/libSimplySignPKCS.dylib}"
  [ -f "$PKCS11_LIB" ] || die "找不到 PKCS#11 库 ${PKCS11_LIB}（用 PKCS11_LIB 指定）"
  if [ "${YES:-}" != "1" ]; then
    echo "Windows 包要签名：确认 SimplySign Desktop 已经用手机令牌登录，按回车继续（Ctrl+C 取消）"
    read -r _
  fi
fi
echo "✓ 发布 $CUR → $VERSION"

# ── 1. 测试 ────────────────────────────────────────────
step "测试"
go vet ./...
GOOS=windows GOARCH=amd64 go vet .
go test ./...

# ── 2. 改版本号（提交之前失败就改回去）────────────────────────
COMMITTED=""
restore() { [ -n "$COMMITTED" ] || git checkout -q -- "$PLIST" 2>/dev/null || true; }
trap restore EXIT
/usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString $VERSION" "$PLIST"
/usr/libexec/PlistBuddy -c "Set :CFBundleVersion $VERSION" "$PLIST"

# ── 3. 打包：Windows 先做（签名要令牌，趁人还在）、Mac 后做（公证要等几分钟）──
if [ "${SKIP_WINDOWS:-}" != "1" ]; then
  step "Windows 包"
  rm -rf bin/windows/release
  VERSION="$VERSION" ./scripts/release-windows.sh
else
  rm -rf bin/windows/release # 别把旧版本的 Windows 包传上去
fi

step "Mac 包（签名、公证）"
VERSION="$VERSION" ./scripts/release.sh

# ── 4. 提交、打 tag、推送 ─────────────────────────────────
step "提交、打 tag、推送"
git add "$PLIST"
git commit -q -m "$VERSION"
git tag -a "$TAG" -m "语泡 $VERSION"
COMMITTED=1
# 用 gh 的凭据推送（只在这条命令里生效），不依赖 git 全局配置的凭据
git -c credential.helper= -c 'credential.https://github.com.helper=!gh auth git-credential' push -q origin main "$TAG"
echo "已推送 main 和 $TAG"

# ── 5. 发布 ────────────────────────────────────────────
step "发布到 GitHub Releases"
./scripts/publish.sh "$VERSION"
