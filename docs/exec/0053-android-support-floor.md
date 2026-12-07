# Android support floor for issue #2738

- Decision: Android 11 (API 30) and newer. The cutoff uses the Android system version's initial public release year, starting in 2020. A phone launched in 2020 with Android 10 (API 29) is outside this policy until it runs Android 11 or newer.
- Scope: Expo Android application build and the Shizuku image URI reader. Existing API 24, 26, and 29 receipts remain historical observations, not current support claims.

## Failure inventory before implementation

1. The source configuration sets API 30 but Expo prebuild omits the Gradle property.
2. Debug and production prebuilds disagree on the minimum API.
3. The generated Gradle property says API 30 but the final APK still declares a lower minimum.
4. An API 29 emulator accepts the new APK, or an API 30 emulator rejects it.
5. Removing the pre-30 provider signature breaks the API 30 or API 31+ Shizuku path.
6. An existing native receipt is silently reclassified as passing or failing under the new policy.
7. A regenerated native project loses the support floor.

## Acceptance gate

Generate the Android project from source configuration. Inspect its Gradle property and the final APK manifest. Install the APK on an isolated API 30 emulator and reject installation on an isolated API 29 emulator. Run the existing API 30 synthetic-provider E2E if the isolated Shizuku setup is available. Record build hashes, commands, and first failures in a machine-readable receipt.

## Result

Both default and production Android prebuilds emitted `android.minSdkVersion=30`. The Release APK build passed. Its manifest declares minimum API 30 and target API 36. The APK SHA-256 is `18af4f3e90937d3428ed575913fd1c994dc5c6c3140ad52cff7c1bb7c9bb26cc`.

The isolated API 29 emulator rejected installation with `INSTALL_FAILED_OLDER_SDK` and a requirement for API 30. The isolated API 30 emulator installed the same APK; its installed APK SHA-256 matched the build. The [installation receipt](0053-android-support-floor-install.json) records both results.

The first API 30 Shizuku E2E preflight stopped before capture because the rebooted emulator had no running Shizuku server or clipboard UserService. After starting the installed Shizuku shell server, the [native E2E receipt](0053-android-support-floor-api30-e2e.json) passed: a synthetic HEIF URI committed 544 unchanged image bytes, and a denied Provider reported `permission_denied` once with no history advance or staged file. The E2E receipt SHA-256 is `1a67c5488fb3909f2999c9903781883890eff7378335db2166ebcfe572e64720`. Its simulator screenshot remains at `/private/tmp/unic2738-android-api30-floor-e2e/final.png` with SHA-256 `ffa53886446ad628c641e47c7b22aee2b2e9d1736046e772faacf58fa9185111`.

This run does not revalidate API 31+ or third-party Providers. Existing API 31+ synthetic Provider receipts remain separate evidence. API 26 and API 29 first failures remain unresolved historical results outside the current support floor.

## Reproduction

Run `npx expo prebuild --platform android --no-install` in `app/expo`, then build the Release APK with the command in the installation receipt. Use only the isolated `Unic2738_Image_API29` and `Unic2738_Image_API30` AVDs. Install the APK on each AVD and inspect the install result. For Shizuku E2E, start the installed Shizuku shell server, confirm the clipboard UserService process and Shizuku background mode, install the synthetic Provider fixture, and run `python3 app/expo/e2e/android-shizuku-original-image.py --device emulator-5580 --out /private/tmp/unic2738-android-api30-floor-e2e --app-apk /private/tmp/unic2738-android-api30-support-floor.apk --fixture-apk /private/tmp/unic2738-android-shizuku-fixture/ClipboardFixture.apk --minimal`.
