#!/bin/bash
# The published OpenHarmony SDK test keystore is for the emulator only.
set -euo pipefail
cd "$(dirname "$0")"
sdk=${OHOS_SDK:-"${DEVECO_SDK_HOME:-/Applications/DevEco-Studio.app/Contents/sdk}/default/openharmony"}
lib="$sdk/toolchains/lib"
out=${1:-.}/entry/build/default/outputs/default
input="$out/entry-default-unsigned.hap"
output="$out/entry-default-emulator.hap"
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
[[ -s "$input" ]]
template="$lib/UnsgnedReleasedProfileTemplate.json"
store="$lib/OpenHarmony.p12"
name=$(jq -er '.app.bundleName | select(endswith(".dev"))' "${1:-.}/AppScope/app.json5")
jq --arg name "$name" '.["bundle-info"]["bundle-name"]=$name |
  .validity={"not-before":((now|floor)-60),"not-after":((now|floor)+2592000)}' "$template" > "$dir/profile.json"
for alias in "openharmony application root ca" "openharmony application ca"; do
  keytool -exportcert -rfc -alias "$alias" -keystore "$store" -storetype PKCS12 -storepass 123456 >> "$dir/app.cer"
done
jq -r '.["bundle-info"]["distribution-certificate"]' "$template" >> "$dir/app.cer"
tool=(java -jar "$lib/hap-sign-tool.jar")
options=(-mode localSign -keyPwd 123456 -signAlg SHA256withECDSA -keystoreFile "$store" -keystorePwd 123456)
"${tool[@]}" sign-profile "${options[@]}" -keyAlias "openharmony application profile release" \
  -profileCertFile "$lib/OpenHarmonyProfileRelease.pem" -inFile "$dir/profile.json" -outFile "$dir/profile.p7b"
"${tool[@]}" sign-app "${options[@]}" -keyAlias "openharmony application release" \
  -appCertFile "$dir/app.cer" -profileFile "$dir/profile.p7b" -profileSigned 1 \
  -inFile "$input" -outFile "$output" -compatibleVersion 24 -signCode 1
"${tool[@]}" verify-app -inFile "$output" -outCertChain "$dir/verified.cer" -outProfile "$dir/verified.p7b"
