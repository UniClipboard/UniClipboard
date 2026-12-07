# 0053 step 7: Android native clipboard image acceptance

- Decision: [original clipboard images](../../../contracts/original-image-contract.md).
- Environment: isolated `Unic2738_Image_API36`, Android API 36, `emulator-5580`. No physical device was used.
- Source identity: base commit `c81014efefb32ad3671866e92e3e9cf0249c05f3` plus the dirty Android file hashes in the [machine receipt](0053-step7-android-native.json).
- Final tested APK SHA-256: `7898e126ccb4a44f19143216aff321b33c44bd7e4bbfb6894489cfd9a0984dcc`.
- Go AAR source commit: `16eb7ccab8a87e69a2a6123b4c788af1c5b9115e`. AAR SHA-256: `761c4ded9fc050616a820ef65d812d8c68d551ffff258861052ea2d4c189f343`.
- Final fixture APK SHA-256: `088abdb33f440bb346498754ca7daaf5fb76091d3eca2d16750f47ffb8c98b32`.

## Failure inventory before fixture changes

1. An image URI advertises several MIME values, but the selected MIME does not match the bytes.
2. Android supplies a synthetic MIME or a URI stream different from the advertised source.
3. An invalid or oversized selected image falls back to another MIME, PNG, or File kind.
4. The host records an image under Files policy or changes its bytes before Engine storage.
5. Foreground automatic and explicit routes observe different MIME or bytes.
6. Overlay or Shizuku fails to observe a background image or accepts a partial staged file.
7. A non-PNG history image reports a successful clipboard write without byte-preserving native support.
8. A native build or screenshot is mistaken for proof of Engine history or export bytes.
9. A shared emulator or physical phone is modified by the test.
10. Android returns `null` when clipboard access is denied; an empty-baseline update loses the pending read.
11. Focus handoff causes repeated reads or repeated imports of the same failed clipboard version.
12. A true empty clipboard and a denied read both return `null` and cannot be distinguished with the available API.

## Results

| Route | Result | Native evidence |
| --- | --- | --- |
| Foreground automatic | PASS | Seven formats, PNG/JPEG/TIFF/WebP/GIF/HEIC/HEIF, committed as `image`/`rep` with equal source and stored SHA-256. Final APK. |
| Foreground wrong container | PASS | PNG bytes advertised as `image/heic,image/png` selected HEIC, produced no new history item (`seq=25`). A new HEIF clipboard version then committed at `seq=26`. Final APK. |
| Explicit clipboard upload | PASS | HEIC and HEIF equal source/stored SHA-256 on the earlier APK `37e66aa8dbbd1f755997ff8ecf9050877a3020bc91552732442d4f073a1aa374`; not rerun on final APK. The explicit route source did not change. |
| Overlay timed polling | PASS | Background HEIF 528 bytes, `seq=27`, source/stored SHA-256 `05c8df4e797cd46c8df410176048618178a28a67e9f98ef60db2fd63992bb28c`. Final APK. |
| Overlay ADB events | PASS | Background HEIF 520 bytes, `seq=28`, source/stored SHA-256 `05fd08a2a6dfe66a55c724cceb307d21113fd23c5aa3241aedaa43e3752c0fea`. Final APK. |
| Shizuku image URI | FAIL | First attempt had no history item. A second attempt with stable UserService and a new HEIF also had no history item. Later diagnostics isolated `SecurityException` in `ContentResolver.openInputStream`, before any bytes were copied. |
| Non-PNG native write-back | NOT_RUN | The host still declares PNG-only write support. No non-PNG native read-back was run on the final APK. |
| Engine export on Android | NOT_RUN | The fixture compared source bytes with SQLite history bytes. It did not call the Engine export API. |

All successful final-APK history items had `kind=image`, `origin_kind=local_system`, and `sync_allowed=1`. The SQLite schema has no separate policy column; Images policy follows the image content kind. The full per-format source/stored hashes, sizes, sequence numbers, source file hashes, screenshot hashes, and commands are in the [machine receipt](0053-step7-android-native.json).

## First failures and limits

The isolated emulator first showed a System UI ANR during build setup. Its first screenshot and timing remain in `/private/tmp`. The one stability recheck passed. Foreground HEIF automatic capture first missed a focus handoff: `onActivityEntersForeground` ran while `hasWindowFocus=false`, and the 800 ms startup window ended before the Activity gained focus. The final host now schedules a pending read on focus gain. A `null` clipboard read remains pending, with one delayed retry per focus or clipboard event. A failed nonempty clipboard version is recorded and is not staged again until the version changes. The startup wait still defers Engine activation until the foreground baseline attempt finishes or 800 ms expires.

The first Shizuku image failure occurred at `08:49:15` on 2026-12-07. A controlled second new-content attempt occurred at `08:58:32` after the shell UserService and background service were stable; it also produced no history item. Temporary diagnostics on further new-content copies showed the UserService read the system clipboard, entered the image branch, and failed at `ContentResolver.openInputStream` with zero copied bytes. The sanitized Android exception was: `Given calling package app.uniclipboard.shell does not match caller's uid 2000`. The shell `content read` command could read the synthetic provider URI with equal SHA-256, but that command is not a product fallback. The attempted `createPackageContext("com.android.shell")` did not change the resolver's attribution. It and all temporary diagnostic logs were removed from final source. Shizuku's UserService runs as shell UID in a process that is not an ordinary Android app process; a separate design and cross-API native acceptance are needed for encoded URI reads. The settings page's Ready state checks permission and restriction, not UserService connection. The controller also records the clipboard stamp before a successful URI copy, so a failed copy does not retry the same version.

Android cannot reliably distinguish `getPrimaryClip()==null` caused by a true empty clipboard from a focus denial. The foreground host keeps such an observation pending. This avoids losing a denied read but can defer observation of a real empty clipboard until a new focus or clipboard event. No claim is made for 64/128 MiB bounds, unknown-length streams, native export, cross-device transfer, or write-back in this receipt.

## Reproduce

Use only an isolated API 36 emulator. Build the Go AAR from this worktree before the Android release APK. The commands below create the synthetic provider fixture and run the foreground cases. The E2E harness reads only the disposable app's SQLite history through `su 0`; it does not change that history.

```sh
bash app/expo/e2e/fixtures/android-clipboard/build.sh /private/tmp/unic2738-android-fixture
adb -s emulator-5580 install -r /private/tmp/unic2738-android-fixture/ClipboardFixture.apk
cd app/expo/android && ./gradlew :app:assembleRelease -PreactNativeArchitectures=arm64-v8a --console=plain
adb -s emulator-5580 install -r app/build/outputs/apk/release/app-release.apk
cd ../../..
python3 app/expo/e2e/android-original-image.py --device emulator-5580 --out /private/tmp/unic2738-android-final-foreground --formats png,jpeg,tiff,webp,gif,heic,heif --negative
python3 app/expo/e2e/android-original-image.py --device emulator-5580 --out /private/tmp/unic2738-android-final-after-error --formats heif_alt5
```

For Overlay, enable background auto-sync and upload in the app UI. Grant the Android overlay permission. Select Timed polling in Background reading, put `still-alt4.heif` with `ClipboardFixture`, and compare history `seq=27` with the source. Select ADB events, grant one-time log access, put `still-alt3.heif`, and compare `seq=28`. The machine receipt records both hashes. Screenshots and the first Shizuku failure are retained under `/private/tmp/unic2738-android-*` with hashes in the machine receipt; those local paths are not portable across hosts.
