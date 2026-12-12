#!/bin/bash
# Windows 正式版打包（在 Mac 上跑）：带图标和版本信息的 exe → SimplySign 签名 → NSIS 安装包（安装包、卸载程序也签名）+ 免安装 zip
#   ./scripts/release-windows.sh            版本号取 build/darwin/Info.plist
#   VERSION=0.2.3 ./scripts/release-windows.sh
# 需要：SimplySign Desktop 已登录（手机令牌）、brew 的 jsign / makensis、Go。exe 的图标和版本信息由 scripts/winres 生成。
# 产物：bin/windows/release/LingoBubble-Setup-x.y.z.exe、LingoBubble-x.y.z-windows-x64.zip
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH=/opt/homebrew/bin:$PATH

VERSION="${VERSION:-$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' build/darwin/Info.plist)}"
OUT=bin/windows/release
WORK=$(mktemp -d)
trap 'rm -rf "$WORK" rsrc_windows_*.syso' EXIT
mkdir -p "$OUT"

for tool in jsign makensis go; do
  command -v "$tool" >/dev/null || { echo "缺少 $tool：brew install $tool"; exit 1; }
done

# ── 签名：SimplySign 的 PKCS#11 库 + jsign，Certum 时间戳 ──
PKCS11_LIB="${PKCS11_LIB:-/usr/local/lib/libSimplySignPKCS.dylib}"
printf 'name=SimplySign\nlibrary=%s\n' "$PKCS11_LIB" > "$WORK/pkcs11.cfg"
KEYTOOL=$(ls /opt/homebrew/opt/openjdk*/bin/keytool 2>/dev/null | head -1)
ALIAS="${SIGN_ALIAS:-$("$KEYTOOL" -list -keystore NONE -storetype PKCS11 -providerClass sun.security.pkcs11.SunPKCS11 \
  -providerArg "$WORK/pkcs11.cfg" -storepass "" 2>/dev/null | awk -F', ' '/PrivateKeyEntry/ {print $1; exit}')}"
if [ -z "$ALIAS" ]; then
  echo "读不到 SimplySign 里的证书：先打开 SimplySign Desktop，用手机令牌登录"; exit 1
fi
# 签名命令写成一个小脚本：makensis 的 !finalize 也调它（参数是要签的文件）
cat > "$WORK/sign.sh" <<SH
#!/bin/bash
exec jsign --storetype PKCS11 --keystore "$WORK/pkcs11.cfg" --storepass "" --alias "$ALIAS" --alg SHA-256 \\
  --tsaurl http://time.certum.pl --tsmode RFC3161 --name 语泡 --url https://github.com/nobu121/lingobubble "\$1"
SH
chmod +x "$WORK/sign.sh"
sign() { "$WORK/sign.sh" "$1" >/dev/null && echo "  已签名 $(basename "$1")"; }

# ── exe 资源：图标（各尺寸 PNG，取自 Mac 的 AppIcon.icns）、版本信息、清单；顺带出安装包用的 .ico ──
# 图标取自 Mac 的 AppIcon.icns（git 忽略、按需生成）；新检出的仓库还没有，先用 logo_darwin.m 画一份
if [ ! -f build/darwin/AppIcon.icns ]; then
  clang -fobjc-arc -framework Cocoa -I. scripts/mkicon.m logo_darwin.m -o "$WORK/mkicon"
  "$WORK/mkicon" build/darwin/AppIcon.icns
fi
for n in 16 32 48 256; do
  sips -s format png -z $n $n build/darwin/AppIcon.icns --out "$WORK/icon-$n.png" >/dev/null
done
go run ./scripts/winres -arch amd64 -out rsrc_windows_amd64.syso -ico "$WORK/icon.ico" -version "$VERSION" \
  -desc "语泡 LingoBubble" -company "厦门云磁数字科技有限公司" -copyright "© 厦门云磁数字科技有限公司" \
  -orig LingoBubble.exe "$WORK"/icon-{16,32,48,256}.png

echo "构建 $VERSION"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -H windowsgui -X main.appVersion=$VERSION" -o "$WORK/app/LingoBubble.exe" .
cp build/darwin/配置说明.html "$WORK/app/"
sign "$WORK/app/LingoBubble.exe"

# ── 安装包 ──
SETUP="$OUT/LingoBubble-Setup-$VERSION.exe"
makensis -V2 -INPUTCHARSET UTF8 \
  -DVERSION="$VERSION" -DSRC="$WORK/app" -DOUT="$PWD/$SETUP" -DICON="$WORK/icon.ico" \
  -DSIGN="$WORK/sign.sh %1" build/windows/installer.nsi
echo "  已签名 安装包、卸载程序"

# ── 免安装 zip ──
ZIP="$OUT/LingoBubble-$VERSION-windows-x64.zip"
rm -f "$ZIP"
(cd "$WORK/app" && zip -q -X "$OLDPWD/$ZIP" LingoBubble.exe 配置说明.html)

echo "完成："
ls -lh "$SETUP" "$ZIP" | awk '{print "  " $5 "  " $NF}'
