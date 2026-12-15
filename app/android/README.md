# unic Android

The mobile UI is shared with the other mobile platform in
[`app/expo`](../expo/README.md). This directory contains platform guidance only.
Do not create a separate native application here. Expo generates its native
project under `app/expo/android`.

The in-process Go Engine (`unic-engine.aar`) is integrated through the Expo
local module `app/expo/modules/unic-engine/android` and follows the
[Engine contract](../../docs/contracts/engine-contract.md).

The [Android release workflow](../../docs/architecture/releases.md#mobile-candidates)
builds signed `arm64-v8a` and `armeabi-v7a` APKs for FlareRelease and GitHub Releases. Both require
Android 11 (API 30) or newer. Check for updates under **Settings → About** on either architecture.
The optional Google Play AAB includes `arm64-v8a` and `x86_64`.
