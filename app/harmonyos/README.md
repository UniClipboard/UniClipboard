# Unic for HarmonyOS

This is the native arm64 development client for HarmonyOS 6.1.1 (API 24).
The ArkUI application uses the repository's Go Engine in the application process.
See the [host map](../../docs/architecture/overview.md#native-harmonyos-client) for its capabilities.

## Build on Apple Silicon

Install DevEco Studio or [Huawei Command Line Tools](https://developer.huawei.com/consumer/cn/download/command-line-tools-for-hmos) with the API 24 SDK, including the native toolchain. The verified CLI versions are 6.1.1.280 and 6.1.1.460. Use a JDK with `java` and `keytool`, plus `jq`. Use the repository Go version for host checks.

Obtain the [OpenHarmony Go port](https://github.com/sysit/ohos-go/releases/tag/v1.27.5-ohos) in a separate directory. This is a community toolchain. Verify the downloaded archive before use. The SHA-256 of the tested `go1.27.5-ohos-darwin-arm64.tar.gz` is `7182346a02a270ed1784b3fb3202da9f5725218dc6089faf405e1bbbfc474244`.
Do not change the system Go installation.

Set `CLI` to the extracted command-line-tools directory and `OHOS_GO` to the port's absolute bin/go path. Start in the repository root.

```sh
export OHOS_GO
export DEVECO_SDK_HOME="$CLI/sdk"
export OHOS_SDK="$DEVECO_SDK_HOME/default/openharmony"
export PATH="$CLI/bin:$OHOS_SDK/toolchains:$PATH"
cd app/harmonyos
./build-engine.sh
ohpm install --all
hvigorw --mode module -p product=default -p module=entry@default -p buildMode=debug assembleHap --no-daemon
./sign-emulator.sh
```

Both targets run `scripts/prepare-ui.sh` to copy the HarmonyOS identity mapping, pixel renderer, domain colors, navigation scroll thresholds, search dismissal distance, word selection helpers and app artwork into ignored build inputs. Run it again with `./scripts/prepare-ui.sh "$PWD"` if those files change between builds. Rebuild the shared library after changing the Go sources. The script produces an arm64 shared library and its C header. Native binaries and signing output stay outside Git. The signing script uses the public OpenHarmony SDK test certificate, verifies the result, and only signs the development bundle. Never distribute this package as a production build. Use DevEco Studio signing with the appropriate development profile for authorized devices.

## Launch

Use a dedicated emulator with a compatible image. Review the vendor agreements before the first start. Choose a free emulator port in the supported range. Keep clipboard sharing disabled. In a separate terminal with the same environment start the emulator.

```sh
Emulator -start "$HVD" -instancePath "$INSTANCES" -imageRoot "$IMAGES" -hdcPort "$PORT" -bootmode coldboot
```

From the application directory install the development package.

```sh
target="127.0.0.1:$PORT"
hdc tconn "$target"
hdc -t "$target" install -r entry/build/default/outputs/default/entry-default-emulator.hap
hdc -t "$target" shell aa start -a EntryAbility -b app.uniclipboard.harmony.dev
```

For automated acceptance use a fresh emulator without the development bundle. Follow [the mobile runner](../../e2e/mobile/README.md#harmonyos). Stop only the emulator created for the run.

## History

Open the top-right menu to select records, open active transfer results or change the display. The default grid uses two columns. List and Compact group records by local day. A layout change applies only to the current installation. Scroll down to collapse navigation. Tap the current icon to expand it or scroll back up. Drag along the expanded capsule to change tabs.

Tap Plus on the history screen to choose a quick action. The system paste button still controls clipboard access. Upload Clipboard opens the composer, where you can also enter text manually. Sync Now continues to destination selection after a successful paste into an empty draft. A pending draft takes precedence over new input. Review captured media before saving or sending it.

## Search history

Tap Search on the history tab. The suggestions offer types, time ranges and sources. Enter a keyword or choose a suggestion. The result bar combines one type, one time range, one source and one tag. The tag menu appears when tags are available. Text includes web links. The Link option narrows text to web addresses. File covers individual files. Archive covers groups and directories.

Terms separated by whitespace must all match the same record. The number above the collection covers loaded results. A plus sign indicates a remaining cursor. Clear inside the field removes only the keyword. Clear next to the count removes the filters. Pull down from the top or tap Close beside the field to leave search and return to the previous scroll position.

## Record detail and preview

Tap a card or row to open its full-screen detail. Use Back or swipe from the left edge to return. Hold a card or row for 350 ms, or swipe a list row to the left and choose More, to open the preview. Pull the handle down to dismiss it. The expanded action area groups export and organization commands. Preview deletion uses an inline confirmation that expires after three seconds. Deleting from the detail menu acts directly on the displayed revision.

Select Text opens the word picker. Links require a valid web address with no credentials. Image and file actions use system panels. Files support export and sharing. Directories list up to 200 entries and can be sent as one history record. Only text and image records can use the clipboard copy action. A successful verified copy leaves the page open and briefly changes the action label. A write without permission to read back has a separate message.

## Select and edit text

Open Select Text from a text or link detail or from the long-press shortcuts.
Tap tokens, swipe horizontally, or hold and drag to select a range. Drag a
selection endpoint to change the range. Switch between words and characters
without losing the corresponding selection. The picker shows at most 5,000
UTF-16 code units. It keeps Latin letter and digit runs together in character mode.

Tap the output or drag the panel up. Choose the original separators, spaces
or line breaks. Edit the output directly. Reset restores the selected text.
Clear removes the selection. Editing the output leaves the source unchanged.
Copy, Share, Send and web search use the current output. Web search opens
a browser with that text. Send still needs an explicit destination.

## Manage content and shortcuts

In selection mode, select text, images and files to share together. The app
joins complete text records with blank lines in history order. A mixed batch
includes the text as a UTF-8 file named Unic.txt. Text alone stays text. Directories
cannot be shared through the system chooser. Cancelling keeps the selection.
Incoming system shares accept one item for inspection in the composer.

Open Settings and choose Quick Actions. Use the arrows and switches for
Add, long-press shortcuts, detail and the word picker. Changes take effect
immediately and survive restart on the current installation. Add and the
picker each keep at least one action. Expand the preview actions or open
More in detail to find hidden commands. Restore Defaults resets every group.

## Devices and settings

Tap Add Device to start a local search inside the sheet. On the other device
open Add Device on the same network. Select the matching temporary label
and compare fingerprints. Stop keeps the pairing methods available. Back
from code entry or the local invitation returns to nearby search. Closing
the sheet or leaving the foreground stops the search. A four-digit label
identifies a nearby device only. Use the separate six-digit code for code pairing.

Pull down to refresh devices. Open a paired device to inspect its fingerprint,
change its local name or pause an authorized connection. Removing a paired
device requires confirmation. Adding or accepting a suggested device still
requires fingerprint review.

Settings includes device sync, clipboard access, local appearance, history
retention and tag exclusions, storage and preview cleanup, network limits,
sharing, diagnostics and information pages. Reducing retention can delete
old records. Clearing previews retains originals. The Demo shows a sample
account. The development package does not provide cloud authentication.

## Share diagnostics

Open Settings → Diagnostics → Share diagnostic report. Review the recipient,
record count, size and privacy notice. Confirm to upload. Copy the returned ID
to send to support. Expand Previous reports in the same bottom sheet to find
an earlier ID, check an uncertain upload or delete a report.

For a local ZIP, open Settings → Diagnostics and tap Share diagnostic bundle. Choose a trusted
recipient in the system panel or cancel to return to Diagnostics. The ZIP
contains redacted local Engine logs and a manifest with version information
and runtime state. Sharing does not require telemetry consent or enable uploads.
Demo only shows a message.

## Demo and scene capture

Build the separate demo from `app/harmonyos` using the same SDK and signing tools plus Bun. This build requires no Go toolchain. It uses the same ArkUI page and controls as the native application. Install the demo alongside the native application.

```sh
./build-demo.sh
./sign-emulator.sh build/demo
hdc -t "$target" install -r build/demo/entry/build/default/outputs/default/entry-default-emulator.hap
hdc -t "$target" shell aa start -a EntryAbility -b app.uniclipboard.harmony.demo.dev
```

Choose a scene from the catalog. Use Back to close an overlay or subpage and return to the catalog. To launch a specific scene, pass `--ps UNIC_DEMO_SCENE home` to the start command. The supported main and onboarding scenes come from [the demo registry](demo/demoScenes.json). Only the demo entry point reads the selector. Unknown names open the catalog.

The demo contains no native library or network grants. It stores changes in memory and simulates local copy, saving, peer review and sending. It cannot authenticate, scan, pair real devices, modify the system clipboard, export files or migrate a profile. The native package does not contain the catalog or demo seed. The HarmonyOS application starts with a new profile. The catalog omits the legacy setup stage used by other platforms. The settings and permission copy describe HarmonyOS behavior. For a reproducible screenshot set see [the scene suite](../../e2e/mobile/README.md#harmonyos-scenes).

## Invitation testing

Run **Prepare Release** with `platform=harmonyos` for an independent release.
Use `platform=mobile` to share one version and build number with Android and
iOS. Use a source that contains `products.harmonyos` in `release/products.toml`.
Review the generated changelogs and merge the release PR. Both channels
create a GitHub prerelease and submit only a Huawei invitation test. Before
merging, check for another Huawei review in progress. If the review limit
is reached, preserve the existing draft and reconcile it in the console.

For a direct release, publish on a main commit with a unique tag such as
`harmonyos/v0.1.0-build.4`. Use an increasing positive build number.
The version name is `0.1.0` and the version code is `4` in this example.
The workflow also accepts a published tag manually on main. Use that entry
point when publishing with GitHub Actions' built-in token, which suppresses
downstream release events. Check the dispatched run as well as the dispatcher.

The native release builds in a separate directory with bundle ID
`app.uniclipboard.huawei`. To check packaging locally, use the build environment
above and run `./build-release.sh 0.1.0 4` from this directory. Inspect
`unzip -p build/Unic-0.1.0-4-unsigned.app pack.info`. The emulator identity
and demo are independent. Keep signed packages and credentials private.

Restrict the GitHub environment `harmony-internal` to the main branch.
Store the Huawei CLI download URL as `HUAWEI_CLI_URL` and its SHA-256 in the
workflow. For signing, use base64 secrets `HUAWEI_KEYSTORE_B64` (PKCS12 alias
`unic`), `HUAWEI_CERT_B64` (distribution chain) and `HUAWEI_PROFILE_B64`.
Set `HUAWEI_PASSWORD` to the shared store and key password directly as 48
lowercase hexadecimal characters. Do not base64-encode this password.
Use `HUAWEI_CLIENT_B64` for the base64 developer-level API client JSON.
This APP administrator credential can manage other apps. Limit its use to
the fixed Unic app ID. Use the environment variable `HUAWEI_GROUP_ID` for the
Unic CI invitation group.

The [Testing API](https://developer.huawei.com/consumer/cn/doc/doccenter-connect-api/agc-help-test-api-guide-0000002236015562)
uses the previous version's metadata and a 14-day invitation window.
When configuring the test version, CI requests a share link
([`needShareLink: 1`](https://developer.huawei.com/consumer/cn/doc/doccenter-connect-api/agc-publish-api-data-testtaskinfo-0000002648371004)).
It binds the existing group without adding members or sending notifications.
Keep the group empty until testers are authorized.
Copy the share link from the Huawei console. Before sharing the plain link,
add the authorized testers to the Unic CI group. To invite testers by code
instead, append `&invitationCode=<code>` to the link using a valid code for
that group. Share either link only with authorized testers.
Review the package and version IDs in the run summary and check the Huawei
test version list. If upload or submission is uncertain, reconcile the IDs
in Huawei before retrying. Resume an existing draft in the console. A fresh
run uploads a new package and requires an unused version code.
