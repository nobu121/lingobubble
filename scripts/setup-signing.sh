#!/bin/bash
# 建一个开发签名用的独立钥匙串（空密码）和自签名证书「LingoBubble Dev」。
# 用途：签名固定后，重新构建不用再授权辅助功能；SSH 下也能签（登录钥匙串在 SSH 里拿不到私钥）。
# 证书只用于本机开发签名，显示"不受信任"是正常的。删除：security delete-keychain "$KC"
set -euo pipefail
KC="$HOME/Library/Keychains/lingobubble-dev.keychain-db"
NAME="LingoBubble Dev"
if [ -f "$KC" ]; then echo "已存在：$KC"; exit 0; fi
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
cat > "$T/cfg" <<CFG
[req]
distinguished_name=dn
x509_extensions=ext
prompt=no
[dn]
CN=$NAME
[ext]
basicConstraints=critical,CA:false
keyUsage=critical,digitalSignature
extendedKeyUsage=critical,codeSigning
CFG
/usr/bin/openssl req -x509 -newkey rsa:2048 -nodes -days 3650 -config "$T/cfg" -keyout "$T/key.pem" -out "$T/cert.pem" 2>/dev/null
/usr/bin/openssl pkcs12 -export -inkey "$T/key.pem" -in "$T/cert.pem" -name "$NAME" -passout pass:lb -out "$T/id.p12"
security create-keychain -p "" "$KC"
security set-keychain-settings "$KC"
security unlock-keychain -p "" "$KC"
security import "$T/id.p12" -k "$KC" -P lb -T /usr/bin/codesign >/dev/null
security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "" "$KC" >/dev/null
echo "已创建：$KC（$NAME）"
