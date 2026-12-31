# shellcheck shell=bash
# Sourced by the isolated signing steps. Only the workflow supplies credentials.
set -euo pipefail
: "${IOS_DISTRIBUTION_P12:?}" "${IOS_DISTRIBUTION_PASSWORD:?}"
umask 077
signing=$(mktemp -d)
keychain="$signing/unic.keychain-db"
password=$(openssl rand -hex 24)
trap 'security delete-keychain "$keychain" || true; rm -rf "$signing"' EXIT
printf '%s' "$IOS_DISTRIBUTION_P12" | base64 -D > "$signing/distribution.p12"
security create-keychain -p "$password" "$keychain"
security set-keychain-settings -lut 3600 "$keychain"
security unlock-keychain -p "$password" "$keychain"
security import "$signing/distribution.p12" -P "$IOS_DISTRIBUTION_PASSWORD" -A -t cert -f pkcs12 -k "$keychain"
security set-key-partition-list -S apple-tool:,apple: -s -k "$password" "$keychain" >/dev/null
security list-keychains -d user -s "$keychain"
security find-identity -v -p codesigning "$keychain" | grep -Eq '[1-9][0-9]* valid identities found'
security default-keychain -d user >/dev/null
if [[ -n "$IOS_APP_PROFILE" || -n "$IOS_SHARE_PROFILE" || -n "$IOS_KEYBOARD_PROFILE" || -n "$IOS_LIVE_ACTIVITY_PROFILE" ]]; then
  : "${IOS_APP_PROFILE:?}" "${IOS_SHARE_PROFILE:?}" "${IOS_KEYBOARD_PROFILE:?}" "${IOS_LIVE_ACTIVITY_PROFILE:?}"
  printf '%s' "$IOS_APP_PROFILE" | base64 -D > "$signing/app.mobileprovision"
  printf '%s' "$IOS_SHARE_PROFILE" | base64 -D > "$signing/share.mobileprovision"
  printf '%s' "$IOS_KEYBOARD_PROFILE" | base64 -D > "$signing/keyboard.mobileprovision"
  printf '%s' "$IOS_LIVE_ACTIVITY_PROFILE" | base64 -D > "$signing/live-activity.mobileprovision"
  python3 -B tools/release/ios_profiles.py validate \
    "$signing/app.mobileprovision" "$signing/share.mobileprovision" "$signing/keyboard.mobileprovision" "$signing/live-activity.mobileprovision" \
    > "$signing/profiles.json"
else
  : "${ASC_KEY_ID:?}" "${ASC_ISSUER_ID:?}" "${ASC_PRIVATE_KEY:?}"
  python3 -B tools/release/ios_profiles.py decode-key --env ASC_PRIVATE_KEY --output "$signing/asc.p8"
  python3 -B tools/release/ios_profiles.py fetch \
    --key-id "$ASC_KEY_ID" --issuer-id "$ASC_ISSUER_ID" --key-path "$signing/asc.p8" \
    > "$signing/profiles.json"
fi
