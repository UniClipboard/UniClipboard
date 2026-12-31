#!/bin/bash
# Use a private Java argument file so passwords never enter the process list.
set -euo pipefail
umask 077
input=${1:?Expected unsigned APP}
output=${2:?Expected destination APP}
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
tool="$OHOS_SDK/toolchains/lib/hap-sign-tool.jar"
printf %s "$HUAWEI_KEYSTORE_B64" | base64 -D > "$dir/key.p12"
printf %s "$HUAWEI_CERT_B64" | base64 -D > "$dir/app.cer"
printf %s "$HUAWEI_PROFILE_B64" | base64 -D > "$dir/app.p7b"
[[ $HUAWEI_PASSWORD =~ ^[a-f0-9]{48}$ ]]
printf '%s\n' "-jar \"$tool\" sign-app -mode localSign -keyAlias unic -keyPwd $HUAWEI_PASSWORD -keystorePwd $HUAWEI_PASSWORD" > "$dir/sign.args"
unset HUAWEI_PASSWORD HUAWEI_KEYSTORE_B64 HUAWEI_CERT_B64 HUAWEI_PROFILE_B64
java @"$dir/sign.args" -keystoreFile "$dir/key.p12" -appCertFile "$dir/app.cer" \
  -profileFile "$dir/app.p7b" -signAlg SHA256withECDSA -compatibleVersion 24 \
  -inFile "$input" -outFile "$dir/Unic.app"
java -jar "$tool" verify-app -inFile "$dir/Unic.app" -outCertChain "$dir/check.cer" -outProfile "$dir/check.p7b"
cmp "$dir/check.p7b" "$dir/app.p7b"
mv "$dir/Unic.app" "$output"
shasum -a 256 "$output"
