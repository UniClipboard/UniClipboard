# 0053 step 8: Shizuku clipboard URI provider boundary

- Status: Full synthetic-provider acceptance passed on isolated API 36 and API 30 emulators. Minimum HEIF and denied-provider acceptance passed on API 24, 31, 34, and API 35 with a standard 4K page image. API 29 and 26 have partial passing cases but failed their full or minimum run before the denied-provider result was recorded. The API 35 16K first-install flow failed before Shizuku acceptance. Third-party providers remain unverified.
- Scope: the Shizuku shell-UID UserService image URI copy. The foreground, explicit, and Overlay paths retain their existing native results.

The current Android support floor is Android 11 (API 30), based on the Android OS version's initial release year. API 24, 26, and 29 results below are historical diagnostics. Their first failures and original receipt statuses remain unchanged; they are outside the current support scope. See the [support-floor receipt](0053-android-support-floor.md).

## Failure inventory before implementation

1. A UserService `ContentResolver` sends the app package with shell UID and Android rejects the provider open.
2. The caller supplies an arbitrary URI or a clipboard version different from the current system clip.
3. The clipboard changes after metadata selection but before the selected URI is opened.
4. The provider denies the shell identity, returns no descriptor, returns a sliced asset, or closes mid-stream.
5. A declared length differs from streamed bytes, or an unknown-length stream exceeds 128 MiB.
6. A failed copy leaves a partial staged file, advances an observation baseline, or falls back to File or PNG.
7. A failed version is retried by the 500 ms poll loop without a new clipboard version.
8. The provider reference, asset descriptor, input stream, or output descriptor leaks on an error.
9. A log or receipt exposes a clipboard URI, body, or provider exception message.
10. Passing representative Android API levels is incorrectly reported as support for every API 24–36 level or for third-party providers.

## Acceptance gate

Build the current Android app and an isolated clipboard fixture. On an isolated emulator, publish a new encoded image URI while Uni is in Shizuku background mode. Record the selected MIME, source and committed hashes, status, build identity, and first failure. Exercise a terminal wrong-container or denied-provider case and verify no history commit or partial staged file. Mark each Android API level and provider type `PASS`, `FAIL`, or `NOT_RUN` separately. The machine receipt is the repeatable artifact.

## Implementation boundary

The shell-UID UserService reads the current `ClipData` item again and rejects a clipboard version change before and after copying. It accepts only a `content://` URI from that item. RikkaW HiddenApi compat 4.4.0 acquires and releases the external provider. The provider call uses the shell package and UID: `openAssetFile` uses an `AttributionSource` on API 31+ and package and attribution tag on API 30. A provider `getType` call can supply an image MIME when a single current clipboard item has no advertised image MIME. The user confirmed that a single URI with Provider `image/*` MIME selects image capture; this does not establish producer origin. Native evidence for third-party file-style URIs remains absent.

The copy bounds all streams at 128 MiB, checks a declared length, closes the provider and descriptors, and deletes a failed staging file. The controller emits only fixed failure codes. The Engine import boundary maps its JSON error code to the same fixed set. The UserService logs exception classes without messages or stack traces. Release R8 keeps only the two HiddenApi provider methods used through reflection. Its exact missing-framework-class suppressions are scoped to HiddenApi compat 4.4.0; `compileOnly` HiddenApi stubs did not make those classes available to the app's R8 pass.

## API 36 native receipt

The [machine receipt](0053-step8-shizuku-api36.json) records every source-file SHA-256, the release and installed APK SHA-256, fixture APK SHA-256, UserService UID/PID/version, source and stored image SHA-256, history sequence, fixed failure codes, staging file count, and screenshot SHA-256. The receipt SHA-256 is `094303be2320c74353ff19c5fbee2067254887dd975dac3059b9312ece2f326c`.

| Case | Status | Native observation |
|---|---|---|
| Explicit `image/heif` synthetic URI | PASS | History seq 43→44, `kind=image`, 544 source/stored bytes, equal SHA-256. |
| Single synthetic image URI advertised only as `text/uri-list` | PASS | Provider MIME lookup returned `image/heif`; history seq 44→45, 536 source/stored bytes, equal SHA-256. This does not establish third-party file-style URI behavior. |
| Two synthetic URI items advertised only as `text/uri-list` | PASS | No image history commit; history remained seq 45 and residual staging file count 0. This result only covers this synthetic input. |
| PNG bytes advertised as HEIC first | PASS | Exactly one safe `invalid_argument` report; history remained seq 45; residual staging file count 0. |
| Synthetic Provider `openFile` throws `SecurityException` | PASS | Exactly one safe `permission_denied` report; history remained seq 45; residual staging file count 0. This does not establish non-exported or third-party Provider authorization. |
| Synthetic unknown-length pipe emits 128 MiB + 1 byte | PASS | Exactly one safe `limit_exceeded` report; history remained seq 45; residual staging file count 0. |

The accepted release APK and installed base APK both have SHA-256 `91ab45aeaa16eec8ec4ba623241eb9a081d129bb8efb39cbb96e1490fcf74250`. The fixture APK has SHA-256 `3f51ba13a578fa41b1a771e8063e05cb682c6b0592f9f8398b3636c3406200cd`. Shizuku loaded UserService version 6 as shell PID 3323 after the final APK install. The screenshot remains at `/private/tmp/unic2738-step8-api36-final-all/final.png` with SHA-256 `eeac8dcae308362cdadd6c3e49895cde17bc7df484d1e178d16c61fe53b8ca39`.

The first private-provider negative fixture failed before Uni read the clip. Android rejected `setPrimaryClip` because that non-exported fixture Provider did not allow URI grants. Its original failed receipt remains at `/private/tmp/unic2738-step8-api36-final/receipt.json`. An AndroidRuntime rejection was observed during implementation, but the raw exception log was not saved with that receipt. The fixture was then changed to an exported Provider that denies `openFile` for one synthetic path. This first failure is a fixture setup failure and supplies no product acceptance evidence. The isolated emulator also showed one System UI ANR during startup; the first screenshot remains at `/private/tmp/unic2738-shizuku-step8-initial.png`. The later final APK run completed without that ANR.

The first full run after the 128 MiB + 1 byte fixture change failed before its oversize case: its initial HEIF case produced no history item. The receipt remains at `/private/tmp/unic2738-step8-api36-oversize/receipt.json`. A `bindUserService` timeout was observed in logcat during that run, but that log was not saved as a separate machine artifact. After stopping only the isolated AVD's duplicate UserService processes and restarting its Shizuku server, an older APK completed an oversize-only run. That historical result does not establish the final APK behavior; the final six-case receipt above does.

## Reproduction

Use only an isolated `Unic2738_Image_API*` AVD. Install the Shizuku manager APK used for these runs (SHA-256 `6e273ab0e991c4e79bc8b1bbb9b9dd739ccac1a8712a541a214078886b7b790f`), start its shell server, and select Shizuku background reading with background upload and automatic capture enabled. Build the release app and the synthetic fixture from this worktree. A disposable fixture signing key is created locally, so a new checkout can produce a different fixture APK SHA-256.

```sh
bash app/expo/e2e/fixtures/android-clipboard/build.sh /private/tmp/unic2738-android-shizuku-fixture
cd app/expo/android && ./gradlew :app:assembleRelease -PreactNativeArchitectures=arm64-v8a --console=plain
adb -s emulator-5580 install -r app/build/outputs/apk/release/app-release.apk
adb -s emulator-5580 install -r /private/tmp/unic2738-android-shizuku-fixture/ClipboardFixture.apk
cd ../../..
python3 app/expo/e2e/android-shizuku-original-image.py \
  --device emulator-5580 --out /private/tmp/unic2738-step8-api36-repeat \
  --app-apk app/expo/android/app/build/outputs/apk/release/app-release.apk \
  --fixture-apk /private/tmp/unic2738-android-shizuku-fixture/ClipboardFixture.apk

```

The harness checks the AVD name, active Shizuku UserService, selected reading mode, and installed APK hash before publishing any clip. It reads the disposable app's history through emulator root without changing that history. It records a machine-readable receipt and a screenshot. It clears the isolated emulator's log buffer before each negative case. One fixed failure code supports a single reported attempt during the observation window.

## Native coverage boundary

All passing cases used the final APK SHA-256 `91ab45aeaa16eec8ec4ba623241eb9a081d129bb8efb39cbb96e1490fcf74250` and fixture SHA-256 `3f51ba13a578fa41b1a771e8063e05cb682c6b0592f9f8398b3636c3406200cd`. Each receipt records the installed binary hashes and shell UserService PID/version. The API 24 receipt uses the current harness source SHA-256 `789e113eb22538701db7196d0952561c05a3c63360518fc3192ae51cc67f3ec6`. Earlier receipts record harness SHA-256 `12ae96c22afad359a47d0974c8657f642eada818bff2fad7920c181aaba0ea53` before API 24 preflight diagnostics were added; their product Kotlin and fixture source hashes still match the final tree.

| Isolated emulator | Scope and result | Receipt SHA-256 |
|---|---|---|
| API 36 | Full six-case synthetic Provider run PASS; [receipt](0053-step8-shizuku-api36.json) | `094303be2320c74353ff19c5fbee2067254887dd975dac3059b9312ece2f326c` |
| API 35, standard 4K page image | Minimum HEIF plus synthetic denied-provider cases PASS; [receipt](0053-step8-shizuku-api35-4k.json) | `02fa9adcd4a39185be7ddd411e2c31581f3683fc38efbd56bf580827b8bfeda3` |
| API 35, 16K page image | Shizuku E2E NOT_RUN after first-install flow FAIL on an older APK; [setup receipt](0053-step8-shizuku-api35-16k-blocked.json) | See receipt SHA-256 below. |
| API 34 | Minimum two cases PASS; [receipt](0053-step8-shizuku-api34.json) | `330f7183e9a57cd139d3dc00dd86791e9d570ab258bbfa392ca50097a5787926` |
| API 31 | Minimum two cases PASS; Provider MIME fallback NOT_RUN; [receipt](0053-step8-shizuku-api31.json) | `4e00140ff84149fb39892cae67f3a673047a341170660783253c621a4d4b3168` |
| API 30 | Full six-case synthetic Provider run PASS, including single-item Provider MIME fallback; [receipt](0053-step8-shizuku-api30.json) | `81c5fd74b0b9395e0312d9abd39c89fbc2d1b3d94a2d0b01be5ed3e88a810124` |
| API 29 | Full run FAIL after four PASS cases; independent oversize case PASS. [first failure](0053-step8-shizuku-api29-first-fail.json) and [oversize](0053-step8-shizuku-api29-oversize.json) | `a1ca8a0cc98183fd77c03996045dfbf6b9d24f6342235ea2a85090f962b41592`; `0326a662d77af6a9c17fb03dc80001f5b5167293fb768a884bd55bb9ab9aae45` |
| API 26 | Minimum run FAIL after HEIF case PASS; [first failure](0053-step8-shizuku-api26-first-fail.json) | `f7a790ebf1dfc91776225797b346cd848a1c8a1b90b7fe53e47bba5b7993c138` |
| API 24 | Minimum two cases PASS after two harness preflight fixes; [receipt](0053-step8-shizuku-api24.json) | `ef8ced7d3f74420fedf2468a69034492c2ad01c9bb128de2d6c1d43b2eaf8ee7` |
| API 25, 27–28, 32–33 | NOT_RUN. | — |
| Real third-party image Provider and file-style `text/uri-list` URI | NOT_RUN. | — |

The API 29 first full receipt records explicit HEIF, single-item URI-only Provider MIME, the two-item synthetic counterexample, and wrong-container `invalid_argument` as PASS. The denied-provider case then raised `CalledProcessError` before a case result was appended. The old harness saved only the exception type, so the failed adb command and its stderr cannot be reconstructed. One implementation-side targeted denied-provider run later reported `permission_denied`, but it has no standalone machine artifact and does not turn the full run into PASS. The independent API 29 oversize receipt records one `limit_exceeded`, no history change, and zero residual staging files. Its first full failure remains unresolved.

One later API 29 [diagnostic receipt](0053-step8-shizuku-api29-diagnostic-repro.json) ran all six synthetic cases with the harness that records safe adb failure details. All six cases passed with the same final APK SHA-256 `91ab45aeaa16eec8ec4ba623241eb9a081d129bb8efb39cbb96e1490fcf74250` and fixture SHA-256 `3f51ba13a578fa41b1a771e8063e05cb682c6b0592f9f8398b3636c3406200cd`. The diagnostic receipt SHA-256 is `17a25a5cc0114ec6f671f35a54620b8bb8ffd2194928b7c14bd11b392a140af2`. The earlier `CalledProcessError` did not recur, so its command, exit code, and cause remain unknown. API 29 is not cleared for release by this diagnostic run.

The API 26 first-install Maestro flow failed because a new-version dialog covered `main-tab-Preferences`; its original artifact is `/Users/mark/.maestro/tests/2026-12-07_112028`, with failure screenshot SHA-256 `ad0a50bc81931197aebbdeda22cc21d043f32ec2d5acff8f8d1ed34b6399347c`. After closing that dialog, the shell UserService started and the HEIF case committed matching source bytes. The denied-provider case then raised `CalledProcessError` before a result was saved. The old harness again did not record its adb command or stderr, so this minimum run stays FAIL with an unresolved cause.

The API 24 harness first failed before capture because Android 7.0 `ps` rejects `-A`; the [first preflight receipt](0053-step8-shizuku-api24-preflight-fail.json) has SHA-256 `a931b62f4b3715a87947f3b84e3cbc8af75359ab0e66c186b933b7078205d5e8`. The next preflight failed because that image lacks `sha256sum`; the [second preflight receipt](0053-step8-shizuku-api24-preflight-hash-fail.json) has SHA-256 `211cd65f202673931ea57ecf66db51af78dc52b2e3e8238bac285a2896120bb4`. The harness now uses `ps` and hashes root-read installed APK bytes on the host for API 24. Neither preflight failure started a capture case. The final API 24 receipt then passed both minimum cases.

The API 35 16K [setup receipt](0053-step8-shizuku-api35-16k-blocked.json) has SHA-256 `3446e9b8bfb12e825a890d5455187db93cb9730d5951ad62d648c26510b7e9c9` and binds an older APK SHA-256 `42817b88392a8f0ce0a43b339ec328597e844988fa6061be5b8563d3a570bbb9`. The saved Maestro screenshot proves that the first-install flow did not complete. An `UnsatisfiedLinkError` mentioning `libgojni.so` and `DT_HASH` was observed during implementation, but the raw exception log was not saved with the receipt. This is a setup observation, not a Shizuku result or evidence against the final APK.
