# 0053 step 5: Android encoded clipboard image capture

- Source baseline: `db3269e7e` on `inspect-issue-2738`.
- Approved contract: [original clipboard images](../../../contracts/original-image-contract.md).
- Scope: Android foreground automatic and explicit clipboard capture, Overlay, and Shizuku routes that use the shared `stageClipboardImage` decision. Image files selected from camera, photo picker, or documents retain File kind and Files policy.
- Status: shared Android capture candidate and image extension mapping implemented. Kotlin compilation, Android AAR build, Go binding E2E, and Expo bundle verification passed; native device acceptance remains pending.

## Failure inventory

1. One of the four routes bypasses the common image selection and still rejects WebP, GIF, HEIC, or HEIF.
2. `ClipDescription` advertises multiple image MIME values and a chosen one does not match the `content://` bytes. The host must reject it without trying another MIME or converting to PNG.
3. A URI has unknown or incorrect length; a stream crosses the route cap, returns short/extra bytes, or loses permission. The host must return a stable error and avoid history publication and baseline advancement.
4. A selected encoded image is imported as File kind or follows Files policy.
5. A Shizuku staged file is truncated or replaced between capture and Engine import.
6. An expanded `ReadFormats` or `WriteFormats` declaration claims an unverified native route or byte-preserving write-back.
7. A received HEIC, HEIF, or TIFF image uses a `.png` temporary extension. A content provider may then advertise an incorrect MIME on clipboard write or history restore.
8. A large received image is loaded into Android heap to calculate its fingerprint before write-back.
9. A build or Go binding E2E result is described as Android foreground, Overlay, or Shizuku native acceptance.
10. Received apply or history restore reports `applied` for a non-PNG image after writing a FileProvider URI, without native same-MIME byte read-back.

## Before-change evidence and local verification

`UnicEngineHost.kt` currently has two `ReadFormats` declarations and one
`stageClipboardImage` selection list containing PNG, JPEG, and TIFF only.
`imageExtensionForMime` maps JPEG, WebP, and GIF, then defaults to PNG; it does
not map TIFF, HEIC, or HEIF. Foreground automatic and explicit capture call
`stageAndroidClipboardSnapshot`. Overlay and Shizuku deliver snapshots to the
same staging path. The Go mobile binding E2E already admits all seven encoded
MIME values and checks SHA-256 after import. It does not exercise Android
clipboard APIs.

After the edit, run the binding E2E from `bindings/`, compile the Android
`:unic-engine` Kotlin module, and verify the source diff. Record platform
runtime checks as `NOT_RUN` until a device or emulator runs each route.

## Implementation and receipt

The shared `stageClipboardImage` decision now admits WebP, GIF, HEIC, and HEIF
alongside PNG, JPEG, and TIFF. Foreground automatic and explicit clipboard
capture, Overlay callbacks, and Shizuku staged-file callbacks all use that
decision. Engine validates the selected bytes before commit. The import keeps
Representation kind and Images policy. Photo, document, and camera file imports
still use File kind and Files policy.

`imageExtensionForMime` now maps all seven image MIME values. An unknown MIME
fails instead of silently using `.png`. Received apply checks the selected
representation MIME before export. History restore checks the first image
part's MIME before export. Both paths report `unsupported` for a non-PNG
image before writing an exported file or clipboard URI. The PNG path remains
unchanged. History restore also checks the exported part MIME before writing
the clipboard. This keeps an unverified FileProvider write from being reported as
original-byte application for JPEG, TIFF, WebP, GIF, HEIC, or HEIF.

Both received-image and history-image write paths now calculate the same
`img:<sha256>` fingerprint through a 64 KiB file-stream buffer. They no longer
load the entire exported image into the Android heap for hashing. The stream
is closed before the clipboard write. A file-read failure ends the apply
attempt without reporting `applied`.

Both `ReadFormats` declarations remain PNG/JPEG/TIFF. `WriteFormats` remains
PNG only. The four new capture candidates and the new extension mapping are
pending native device evidence before capability expansion. A successful Go
binding E2E or Kotlin build does not prove foreground, Overlay, or Shizuku
clipboard behavior.

Run from the repository root:

```sh
cd bindings && GOWORK=off TMPDIR=/private/tmp go run ./e2e/image-capture
cd ../app/expo/android && ./gradlew :unic-engine:compileDebugKotlin --console=plain
cd .. && npm run verify
cd ../../bindings && GOWORK=off ANDROID_HOME=/Users/mark/Library/Android/sdk \
  ANDROID_NDK_HOME=/Users/mark/Library/Android/sdk/ndk/27.1.12297006 \
  PATH="$PWD/.bin:$PATH" .bin/gomobile bind \
  -target=android/arm64,android/amd64 -androidapi=24 -tags=sqlite_fts5 \
  -trimpath -ldflags='-s -w' \
  -o /private/tmp/unic-issue2738-step5-android.aar \
  github.com/uniclipboard/unic/bindings/mobile
```

The [machine-readable receipt](0053-step5-android.json) records the exact
source and AAR SHA-256 values, command outcomes, and the four native `NOT_RUN`
routes. The standalone AAR build used the repository's `gomobile` and `gobind`
with Android arm64 and amd64 targets and wrote only
`/private/tmp/unic-issue2738-step5-android.aar`. Its first invocation failed
with `gobind was not found` because its `PATH` lacked `bindings/.bin`. The
second invocation added the same `PATH` prefix used by the repository build
script and passed. The npm verification is JS/bundle evidence only. The
first pre-change finding was the old three-format selection list and the
missing TIFF/HEIC/HEIF extension mapping. No Android native failing run was
performed in this environment, and no device receipt is claimed.
