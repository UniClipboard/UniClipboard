# Native mobile client contract

> The [mobile host](../architecture/overview.md#mobile-clients-and-in-process-engine) owns permissions, clipboard access and UI.
> Engine owns trust, history and dispatch. Never expose credentials or clipboard data in diagnostics.
> Apply asynchronous results only to their active view. See [iOS extensions](ios-extensions-contract.md) for shared profile ownership.

| Task | Rules |
|---|---|
| Locales, root titles, sheets, history cards | [Navigation and layout](#navigation-and-layout) |
| Telemetry, Cloud, Relay, Send To | [Settings and accounts](#settings-and-accounts) |
| Thumbnails, photo library, search | [History and devices](#history-and-devices) |
| Subscriptions, `reopened` and foreground refresh | [Events and refresh](#events-and-refresh) |
| Clipboard generation, Android SMS, incoming shares | [Clipboard and shares](#clipboard-and-shares) |
| SwiftUI, EngineHost and iOS builds | [Native iOS application](#native-ios-application) |

## Native iOS application

The [native application](../../app/ios/README.md) builds
`Unic.xcodeproj` directly. Its Release configuration uses the isolated
development identity. The app, Keyboard and Share support iOS 16.4.
Live Activity requires iOS 17. The main app embeds one dynamic UnicCore
framework. Keyboard and Share link it from the containing app.

SwiftUI drives the native frontend in `app/ios/Unic`. [EngineHost](../../app/ios/Host/EngineHost.swift) serializes access to the in-process Engine. The same queue owns
startup, the host subscription, foreground restoration and close. Views
request Engine work through that queue. The Engine owns trust decisions
and validates approval revisions. Scanner results start requests only.

The app and keyboard use [the same snapshot builder](../../app/ios/Host/KeyboardSnapshotBuilder.swift)
and [snapshot types](../../app/ios/Host/KeyboardSnapshotModels.swift). Each host
owns its Engine session and checks that it can still publish before saving.

iPhone and iPad history details read up to 2 MiB of UTF-8 text. When the
Engine reports truncation, a notice above the body identifies character
and line counts as preview-only. Both views count Swift characters and
treat CRLF as a single line break. The views lay out long bodies in lazy
sections of at most 4,096 characters. Counts span all sections and exclude
layout wraps. Long-press Copy on a section or a truncated preview uses the
original history record, just like the toolbar. Only complete, single-section
text enables native text selection.

The native app reads the previous AsyncStorage preferences for capture,
automatic application, history layout and appearance on first use. It preserves the
released app's preference store. Setup uses the mobile migration session.
The development App Group retains the existing profile across an in-place upgrade.
Android retains the installed application identity and uses the in-process Go Engine through its native host.
[The shared runner](../../app/mobile/e2e/README.md) checks both platforms.
Its iOS receipt includes the Xcode project digest. Android records the npm lockfile.
Both record the application, source and mobile driver identities.

The iPhone interface retains the existing navigation and gestures. The [Swift shell](../../app/ios/Unic/Chrome.swift)
hosts [the floating tab bar](../../app/ios/Unic/FloatingBar.swift), which owns
minimization, quick actions and the global clipboard prompt. Quick actions
block the underlying page through menu removal. A selection continues after
the removal animation on iOS 17 and later or menu disappearance on iOS 16.
Closing the menu or leaving the active scene cancels a pending choice.
Clipboard, Devices and Settings share a root header.
Search owns its focus across detail navigation. The Swift target reuses
the same UIKit menu and [avatar renderer](../../app/ios/Extensions/share/DeviceCat.swift)
and builds mobile translations from the shared locale files. The app
keeps the native setup screen separate from the three-page welcome flow.

The host publishes changes to the displayed Engine snapshot. A refresh with
equal values still checks for incoming shares and automatic application.
Each history window owns its query, ID lookup and ordered pages. The default
grid inserts new pins after earlier pins. List sections group each added page
once and rebuild on replacement, calendar, locale or day changes.

History cards and rows show local press feedback and recognize a 350 ms hold.
[HistoryTaps](../../app/ios/Unic/HistoryPresentation.swift) defers the detail
action for 180 ms after a tap. A native double tap recognized in this window
cancels the pending action before requesting a single copy. Slower taps can
open the detail. Selection and the default accessibility action bypass the
wait. Tapping a compact search result starts dismissing the keyboard
during this window. In compact windows, the
[detail presentation](../../app/ios/Unic/HistoryPresentation.swift) uses
SwiftUI's native zoom navigation transition on iOS 18 and later. Each card
or row is a transition source keyed by record ID. The system handles Back,
interactive dismissal, cancellation and Reduce Motion. Older systems use
a sliding overlay and skip the slide with Reduce Motion. Larger windows
keep the detail sheet or persistent tablet pane.

[History actions](../../app/ios/Unic/HistoryPage.swift) offer copy for available
plain text within the 4 MiB restore limit, supported image representations
and single image files with a decoded preview. The source type must match an entry in
`IOSClipboardFormats.images`. TIFF requires at most eight bits per sample.
A file must fit the conversion
limits of 8192 pixels per side and 20 million pixels overall. Larger files
can still show previews. Only revision-keyed eligibility survives suspension.
The binding restores native PNG or an Engine-authorized full-resolution PNG.
Files keep their original save and share actions. Copy and Send require one
selection. Share and Delete use the entire selection. A browser link is
available only after validation of the complete, untruncated detail text
within 2 MiB. The 768-byte card preview supplies styling only.

The Remote filter matches stored remote device and external origins even
after unpairing. The Images filter requests images and files together in
Engine order. Each requested page contains up to 40 candidates. A single
available file of at most 32 MiB needs an image header and a successful
[thumbnail decode](../../app/ios/Unic/HistoryPreview.swift). A bounded cache
reuses successful checks by item and revision. The grid, list and detail show the
decoded image. A file retains its Files filter, original and stored
`builtin:files` tag. The `builtin:image` tag applies to image representations. Load more advances the mixed cursor even if the
current page has no matches. The empty state waits for the last page.

Clipboard access and share favorites use a paged guide with scrollable
instructions and fixed actions. The [keyboard guide](../../app/ios/Unic/KeyboardSetup.swift)
presents one illustrated step at a time. Users can tap a step or swipe the
illustration to learn how to enable Unic, grant optional Full Access for sync,
and try the keyboard in a test field. Browsing steps never grants access or
marks a step complete. The app reads keyboard status on return from Settings.

The native client opens Nearby on the foreground pairing methods screen. It selects a
live handle within the current window and requires explicit fingerprint
review before approval. Settings and Advanced Network can start the system web
authentication session directly. The account page also supports reauthorization.
The app checks the callback URL and pending state before the binding exchanges
the temporary grant. Only the Advanced Network relay switch requests relay
activation during sign-in. The account page shows monthly usage for the official
relay and keeps account management separate from network configuration. External access re-reads status on foreground admission and
clears any displayed token when the scene becomes inactive. While saving an
individual preference, iOS keeps unrelated controls visually stable. A change
to external access can update its service status. A write to a different
preference preserves the port draft. A port save also preserves edits made
after submission. Keyboard and External Access serialize independent switch
edits against the last confirmed values. A later successful edit cannot
dismiss an earlier save error. Leaving External Access clears its
queued edits. A conflicting account or report action shows a wait message.
Approval and destructive actions require explicit input after the wait.

The [release workflow](../../.github/workflows/release-ios.yml) resolves the production
identity from the release manifest. It signs one Swift application and three
extensions. The [tablet workspace](../../app/ios/Unic/TabletWorkspace.swift)
uses the window width to choose compact navigation, a detail sheet or a
persistent detail pane. An inactive window uses the same foreground and
clipboard admission rules after focus returns.

## Navigation and layout

Swift compiles native string tables from the JSON files, including the iOS-only `settingsIos` namespace.
The compiler fills missing transfer labels from equivalent mobile actions
and delivery states. Swift tries the selected language's plural form, base
key and other form before English. It substitutes arguments once.

Clipboard, Devices, and Settings align their root titles within each platform.
On iOS, Clipboard, Devices, and Settings share the same `RootTitle` component
using a compact `title2` (22pt bold) title on the leading edge aligned to the
16pt content margin and detached 44-by-44-point native Liquid Glass circular
action buttons on the trailing edge of the same row (Search and More on
Clipboard, Refresh on Devices). On iPhone, all three root tabs float this header
over full-bleed scrollable content with a soft top scroll-edge fade veil, and
the More button uses a native UIKit `UIMenu` with a window-level dismiss shield
to prevent outside-tap pass-through. Long titles can wrap within the leading
area. Root headers reserve their rendered height. Body text, labels and actions
follow Dynamic Type. At accessibility sizes the iPad tabs occupy a separate
centered row and dense controls can stack or scroll. Illustrations and glyphs
keep their own geometry. Icon controls reserve at least 44 points inside
their button labels on the pairing, detail, context, send and clipboard prompts. See Apple's guidance on
[toolbars](https://developer.apple.com/design/human-interface-guidelines/toolbars)
and [buttons](https://developer.apple.com/design/human-interface-guidelines/buttons).
At window widths of 600 points or more on iPad, [TabletTabs](../../app/ios/Unic/TabletWorkspace.swift)
centers the three root destinations in the header. Tap or drag across the text
labels to switch sections. The clipboard title reflects the selected type.
Add stays at the lower left. Search and selection replace the root controls.
On iPhone and narrow iPad windows, bottom navigation uses an icon-only Liquid Glass floating capsule paired
with a detached trailing `+` circle (62pt expanded, collapsing symmetrically to
48pt circles on downward scroll and expanding on upward scroll, tap of the
minimized active-tab circle, tab switch, or return from sub-pages). Tapping `+`
rotates it into a close button, tucks the tab capsule and Home floating dock,
and expands a staggered stack of Liquid Glass action pills.
While Unic Cloud reports `reauth_required`, the Settings icon shows a yellow
dot and exposes the localized status to VoiceOver. The dot stays on Settings
when the capsule collapses with that tab selected. Signing in again or signing
out clears it.
Android uses the tab navigator header. Clipboard search and selection use
their own controls. Tab changes use a brief fade and respect the platform's
Reduce Motion preference. In windows narrower than 600 dp, Android uses the
same scroll thresholds as iPhone on Clipboard, Devices and Settings.
Downward scrolling collapses the bar to the active tab and shrinks the idle
Clipboard FAB to a matching 48 dp circle. Tapping the tab, scrolling up or
returning to the tab expands the bar. The FAB still opens its menu directly.
At 600 dp and above, the navigation rail stays fixed. In compact windows,
opening the add menu hides the floating navigation bar.
Choosing an add action closes the menu and clears the bar's
hidden state before a native picker opens.

On iPhone, the history detail page hides the tab bar while open. Dismissing
the send sheet leaves the detail page visible. The native entry animation
slides the page into place and fades in the backdrop. SwiftUI owns the navigation stack and interactive back gesture.

On iOS, the account page opens with Danger Zone collapsed. Expand
the row to see the account deletion action and its explanation. Starting
account deletion requires two confirmations.

The Add Device sheet on iOS and Android and the iOS onboarding pairing step
anchor the static pairing methods (QR scan, 6-digit code/ticket entry, and local
code/QR) at the top and place dynamic LAN Nearby discovery below them so
discovery transitions (probing, scanning, discovered peers, duplicate labels,
timeout, or unavailable LAN) never shift primary controls vertically. The heading
points users to these methods if they cannot find a nearby device. The pairing code sheet opens at the large detent.

Android first-run setup opens Nearby first. Keep the cross-network action
at the bottom while searching, after discovering devices and when discovery
is unavailable. The alternative page offers scanning, six-digit code or ticket
entry and local code generation. Selecting a temporary label or submitting a
code requests a connection. Approval still requires explicit fingerprint review.
Allow skipping pairing and returning to setup from the system permission pages.

Android 在 `AppBottomSheet` 首次测得有效高度后才开始入场。键盘关闭时，弹窗根视图至少占满窗口高度，避免原生窗口首次测量偏小时面板悬空。已配对设备详情使用 `0.88` 的固定高度比例，为 Compose 开关和按钮预留空间，内容可滚动。保存按钮所在的原生容器完成布局后，详情面板才开始展示。关闭时保留设备内容至退场结束，期间不再更新面板位移所用的高度。Android CI 在同一段 `shell` 录像中检查五次打开，拦截遮罩前提前露出的面板和入场回跳。参见[设备详情动效验收](../../app/mobile/e2e/README.md#android-device-sheet)。

Long-pressing a history card opens a three-zone context overlay. A top rail shows the
source device, relative time, tag entry, pin toggle, and close control; the
centered preview card supports vertical scrolling, a detail shortcut, and
drag-to-dismiss; the bottom action dock pairs primary Copy/Send actions and an
inline timed delete confirmation with a horizontally scrollable secondary chip
rail that expands into a bounded two-column grid so long action lists never
overflow the viewport. Android's back action steps through cancelling delete
confirmation, collapsing the grid, and closing the overlay.

### Android updates

In direct Android builds, the main navigator owns the new-version dialog and APK download
state. The daily startup check and the manual check in About open the same
dialog when a newer version is available. The dialog shows the installed and
available versions, release notes when present, and the R2 and GitHub download
options. Both downloads use the APK selected from the same FlareRelease
build in the device's preferred ABI order (`arm64-v8a`, `armeabi-v7a` or `x86_64`).
Choosing either source switches the same dialog to download progress. The
indicator starts indeterminate, shows progress when available and switches
to installation preparation at completion. Dismissing the dialog leaves the
download running. About shows progress and lets the user cancel the download.

## Settings and accounts

On iOS, Settings → About opens the published iOS privacy policy in the
system browser.

iOS onboarding ends with an optional telemetry choice. Android shows that
choice after the introduction, including when the user skips the introduction.
Both actions save the choice before proceeding. Android checks the saved
preference before opening Nearby. The iOS settings preview shows the same
page without changing the saved preference. Settings → Privacy
can change the choice after onboarding. The consent page opens the iOS privacy
policy on iOS and shows a local privacy explanation on Android. The F-Droid
Android distribution completes onboarding with uploads disabled and omits the
consent page and telemetry settings. Its local diagnostic capture and export
remain available. Google Play and F-Droid builds delegate Android updates
to their stores. Only direct builds expose the APK updater. See the
[Android release workflow](../architecture/releases.md) for distribution settings.

### Settings persistence and Relay

Live settings use the Engine's revision-checked settings API. The mobile
binding saves user-facing Engine settings in `mobile-settings.json` and manual
self-hosted relay keys separately in owner-only `mobile-relay-secret` (mode
`0600`, target-bound `{"target", "access_key"}` JSON). Each file is replaced
independently via temp-file write/sync/rename; if persistence fails on
`UpdateSettings`, the binding attempts best-effort restoration of the prior
secret file and in-memory Engine settings state (ignoring restore errors). On
startup, `loadRelaySecretForTarget` admits a persisted key only when its
recorded canonical target matches the loaded `sync.relay.url`; unattributed
legacy records, target mismatches, or malformed records are rejected and
scheduled for removal before networking starts. Only the owner of the
profile lock can remove an invalid record or correct `has_access_key`.
Before writing a repair, the binding checks that the settings and credential
still match its startup reads. A competing app or extension leaves both
files untouched and can retry after the owner releases the profile.
An extension defers startup cleanup and validates its snapshot under
the lock before starting. This prevents a stale retention policy from
evicting history during an ownership change. While cleanup is deferred,
the extension can still receive files within the available storage budget.
Existing cache files remain held and provide no credit for new reservations.
The binding also manages Unic Cloud PKCE session exchange,
`cloud-session.json` persistence, scoped relay device credential rotation,
HTTPS-only advertised `relay_url` binding, non-blocking admission via
`engine.Options.RelayAuth`, and authoritative revocation inside the in-process Go
runtime shared with headless background services and the iOS Keyboard Extension.
The shared Cloud manager saves a private request ID beside the old refresh
token before dispatch. A started refresh can finish after its caller leaves
the foreground, bounded by the original deadline and eight seconds. If the
reply or local write fails, the next owner reloads the same operation under
the profile lock. Cloud can return its still-current successor without
rotating twice. See [Cloud session recovery](hybrid-relay-contract.md#cloud-session-recovery).
The mobile binding reports the stored Relay setting separately from the
effective setting. The Engine uses the stored setting to distinguish profile
withdrawal from a temporary credential hold. See the
[clipboard pipeline](../architecture/pipeline.md#current-behavior).

On iOS and Android, Settings > Advanced network > Hybrid Relay includes a
**Self-hosting guide** link below the server address controls. The link opens
the guide in the browser even when Relay is off. The guide is in Chinese
when the app uses Chinese and in English for all other app languages.

In Developer Options, the transport section subscribes to the policy fields,
settings availability and relay enablement. Switches show pending edits locally.
The active route reflects confirmed settings. The settings queue applies each
edit to the latest revision. A failed edit rolls back without disabling unrelated
switches or refreshing the smoothness monitor. On iOS, the route reserves space
for the localized three-channel summary so wrapping does not move the switches.
On Android, the summary uses at least two lines of supporting text below the
title. See the [outbound policy](engine-clipboard-contract.md#developer-outbound-transport-policy).

### Send To and private files

The existing mobile Send To sheet selects paired devices for explicit file
sends. The Engine selects LAN Direct for an eligible file batch over the
cross-network limit. Both devices must approve LAN independently. A cross-network
connection cannot carry this file transfer. On Android, a seekable Storage Access Framework file with
a persisted read grant can remain an external history reference. The Engine
reopens its descriptor and reads chunks by offset. Both mobile hosts publish
standalone LAN Direct files and folders in their private inbox and keep references in history.
The mobile binding opts into `internal/privateinbox` at exclusive startup.
It inventories completed roots before receiving new transfers. History removal
and the last content release check remaining references before unlinking a root.
Desktop downloads and external sources keep their original ownership.
See the [mobile private inbox policy](history-contract.md#mobile-private-inbox).
Mobile shows a send state while byte counts are unavailable. Once byte counts
arrive, the progress indicator uses the reported bytes and the total. The
delivery state still follows the receipt.

### Cloud sign-in

Browser sign-in uses SecRandomCopyBytes on iOS and SecureRandom on Android for the PKCE
verifier and OAuth state, and its native SHA-256 digest for the S256 challenge.
On iOS a callback received in the background waits up to ten seconds for the
host to resume the Engine in the foreground. The host keeps the grant in
memory, exchanges it once after resumption, and discards it on timeout,
shutdown, or resumption failure. The normal background release frees the
shared profile for the Keyboard Extension.
The mobile clients pass only temporary authorization parameters to the
Go binding and receive secret-free status snapshots without retaining tokens or
relay keys in presentation state, while official relay settings hide manual key
controls and self-hosted URLs keep write-only key entry (separate from Cloud web
`/account/api-keys` and `/account/devices` acceptance). The native bridges run
Cloud status and monthly relay usage reads outside the serial Engine queues.
The iOS host checks the Engine, foreground generation and sign-in before
publishing a result. The sign-in includes the account, origin and sign-in time.
Engine shutdown cancels pending usage reads. Cloud serializes token refresh
and revocation with session changes, and performs the usage GET outside the
session lock. The settings cache belongs to the current sign-in.
Replacing the session drops pending usage results, and Engine `operations`
events make cached usage eligible for refresh on the next settings read.
Emulator/simulator UI
and cold-start checks over preset interrupted disk states pass, whereas live
mid-write `SIGKILL` crash injection, exhaustive filesystem error recovery,
native browser PKCE callback redirects, signed App Group / Keyboard Extension
handoff, Android background renewal, and physical-device two-peer sync remain
separate unverified boundaries. The host stores automatic clipboard detection
and automatic application separately. Android observes clipboard changes only
while the app can read the clipboard. iOS offers an explicit read after
detecting a change.

## History and devices

Android and iOS include both `remote_device` and `external` in **Other devices** with or without a keyword. The [source filter](history-search-contract.md) uses stored origins, so unpairing a device leaves its retained history searchable. Android also offers **External source** alone. Its search shortcuts and source menu share the same options, and results and counts use the same query.

The history views obtain file names through short-lived content leases.
Android history uses the mobile binding for single-image file previews. The mobile binding checks the image header against the file extension
and limits each file preview input to 32 MiB and PNG or JPEG previews to
16 million pixels. For a single HEIC or HEIF file, the history view asks the
local system decoder for a PNG thumbnail with a longest edge of 1,024 pixels.
Android uses its decoder on Android 9 and later when it supports the image.
The binding publishes the validated thumbnail in the private preview cache.
Android checks the file name even when the MIME type is generic. For WebP,
GIF, BMP and AVIF, the [Android host](../../app/android/host/src/main/java/app/uniclipboard/engine/AndroidEngineRpc.kt)
checks a single leased file against the 32 MiB limit and stages it under
an opaque temporary name in app cache. Android ImageDecoder checks the
format and the 16 million pixel limit before decoding a still frame where
supported. The host removes the temporary source after decoding or failure.
File previews
keep the file label and name, including when the grid displays an image.
Detail and long press decode at most 1,024 pixels on the longer side for
these files. The send panel uses the list thumbnail. Compact rows skip decoding.
The file card remains usable if a preview is unavailable. Export and send
use the original file.
The [iOS app](../../app/ios/Unic/HistoryPreview.swift) checks up to 64 KiB
of a single file with Image I/O, regardless of its name or declared MIME type.
The host releases the Engine lease after export. Within a foreground history
snapshot, it reuses up to eight temporary file originals totaling at most
32 MiB, keyed by item and revision. Missing or incomplete files require a
fresh export. History changes, suspension, migration and preview cleanup
discard the cache. A viewer or decoder can finish with an evicted file.
The last reference schedules deletion. Grid, list and detail previews use
the primary image. File preview bitmaps are limited to 16 million pixels. An unsupported
or unavailable image keeps its file card. Filtering, saving and sending preserve the original file.

Android and iOS route explicit Copy on a single image file through
`BeginCopyFileImage` and the Engine's local-only `AsImage` ticket. The shared
codec validates the leased original by content, preserves valid PNG bytes
and converts JPEG, TIFF, GIF, WebP, HEIC or HEIF to a full-resolution PNG
(first frame for animations). A preview never supplies clipboard bytes.
The binding hashes the PNG as it writes it and takes a temporary file-backed
lease before publishing the output. Android verifies the write marker on the
FileProvider URI. iOS compares the pasteboard bytes with the rendered PNG.
Only a confirmed write reports the PNG lease and the native copy ID as the
observation baseline. Both hosts release the lease on success or failure. The file stays in history. The write cannot
trigger restore sync or a new clipboard submission.

The iOS Keyboard Extension includes eligible PNG
and JPEG files in both live history and the shared snapshot. It uses the same
thumbnail and image-copy limits as other keyboard images.

In the iOS history list and compact list, [row swipes](../../app/ios/Unic/SwipeRow.swift)
wait for 20 points of movement so the native list can start vertical scrolling.
Vertical drags must leave row actions closed.

The [iOS history grid](../../app/ios/Unic/HistoryItem.swift) keeps visible
thumbnails during tab switches and compact detail transitions. A card reuses
its bitmap when the record revision and pixel width still match. Scrolling
a card off the active grid clears its preview and render key. The card must
decode again on return. Clearing this state does not guarantee immediate
deallocation of the previous image.

The grid and both detail layouts share a
[serial image decoder](../../app/ios/Unic/Media.swift)
outside the main and Engine queues. It reads the preview source at
the display width in pixels and accounts for orientation and square cropping.
The requested long edge is at most twice that width. The full-screen viewer
keeps the current bitmap during a gesture. At the end of a zoom it reuses
the bitmap if its long edge already matches the requested pixel count,
including further zooms beyond the source resolution.

For upright RGB images with 8 or 16 integer bits per component, the viewer
draws directly into a Core Graphics bitmap when the requested long edge
exceeds half the source length. The bitmap keeps the source color space
and component depth. At native resolution the draw uses no interpolation.
Smaller thumbnails, rotated or mirrored images and unsupported bitmap
formats use Image I/O thumbnail generation. Display resizing never rewrites
a stored representation.

An original TIFF representation uses the same private preview cache. The mobile
binding stages the leased bytes on disk and serializes thumbnail generation. It
accepts TIFF supported by the Go codec up to 128 MiB, 20 million pixels and 8,192
pixels along either dimension. The codec performs a full 8-bit decode before
scaling. The binding publishes only a PNG with a longest edge of 1,024 pixels.
A failed preview keeps the image card and the original TIFF export available.

Photo pickers stream the supplied file bytes through the Engine's existing file
submission path. iOS requests the current photo representation from the system.
Android camera capture supplies its JPEG file. The iOS camera uses its file URL
when available and uses a bounded PNG representation when it supplies pixels.
These file submissions follow the existing file sync policy. The photo and
document exporters stream the saved parts with their original bytes. System
sharing uses native share sheets. Directory details show up to 200 entries from
the stored snapshot or the direct children of a live reference.

Android [add actions](../../app/android/src/main/java/AddActions.kt) route
selected content through the host and the Engine. The former Android picker
recovery scenario is still an acceptance requirement. Treat it as unverified
until the original binding, expiry, cancellation and remote receipt cases
have been replayed on the native build.

### Events and refresh

The client coalesces Engine events by kind. History, device and status reads
run independently. Startup, foreground reconciliation and resync refresh all
collections. Pulling to refresh on the clipboard home screen also requests a
Relay mailbox query and wakes any SSE reconnect backoff. Local refresh finishes
independently of network completion. Later receive events update the history.
See the [Relay receive contract](hybrid-relay-contract.md#45-relay-receive-buffer-and-consumption).
When the iOS host reports that it reopened the Engine, the client
adopts the current Engine snapshot before reading the collections again. The
device list refresh includes connection changes made during the transition, and
subsequent device events use the new instance ID. The client discards device
reads superseded by a newer request or an Engine instance change.
Image previews use a private cache limited to 120 files and 100 MiB.
Reconciliation removes previews for deleted or expired history.
Explicit cleanup can partially succeed before returning an error. Regardless of
its result, the client invalidates preview caches and superseded history
requests, clears cached preview URLs, and releases the pagination loading state.
A preview response from an older cache epoch cannot repopulate the cache.
Opening Storage or completing cleanup refreshes the disk estimate. On iOS,
[Storage](../../app/ios/Unic/Preferences.swift) requests a fresh estimate
when the cleanup attempt ends, including after partial removal. It restores
the cleanup action and lets the original error reach the app alert. The binding
measures the profile and cache. Android uses per-UID storage statistics and iOS
counts the application bundle and private containers. The managed storage
limit excludes the private inbox. A save reads the original private file directly.
Android holds an open descriptor during the picker. On iOS the binding creates
a temporary hard link under the export name. The storage estimate counts these
bytes once, under received files while the inbox entry exists and under cache
if only the temporary link remains. The picker or Photos can open it
even after background shutdown releases the Engine lease and the last history
reference expires. Completion or cancellation removes the link. Sharing uses
separate bytes.
The mobile history menu offers photo-library export for a single available image
or video part. Received files can have a generic MIME; the client uses the file
extension to offer the action, and the native host validates the staged original
before saving it to the photo library. Image details also expose the action in
the More menu. Other file exports remain available through the system document picker.
See the [mobile settings and media receipt](../exec/0031-mobile-m2-receipt.md).

### Pairing and migration

The device screen reads pairing operations on Engine operation events,
resync, and foreground reconciliation. Both peers compare the shared
fingerprint for a new identity. The Android and iOS approval sheets use the
same choices as Desktop. Describe the built-in paths by capability (direct
sync on the local network and cross-network sync), without backend names.
For an existing trusted peer they explain the LAN
request without another fingerprint check. An authorized Tailcat path stays
authorized. When both paths are pending, show both as the initial selection.
The Change menu updates the selection without submitting it. Only the primary
button approves the displayed scope. Keep rejection visible. Submission, rejection and cancellation have distinct feedback.
The local device row displays the Engine
device ID. The ticket view clears on close, expiry and backgrounding.
On iOS, Add Device and code entry close the pairing sheet before opening
the native QR scanner. Only a scan request starts the scanner after the
sheet finishes dismissing. The Devices page opens the scanner directly.
On Android, tapping a tab or releasing a drag on the navigation pill switches
pages. All three root pages share one navigation pill so its selection
indicator travels continuously between tabs. Selecting the current Devices
or Settings root again leaves its data and scroll position intact. The
refresh button still reloads the page. Settings waits for its own host snapshot
before displaying Auto-copy received and Auto-send copied. A Devices snapshot
has no host values. During refresh, both switches keep their last appearance
while the rows temporarily block writes. Only the incoming page animates, including when returning from a settings page or device detail. The scanner waits for the activity to regain focus after the pairing sheet closes. The [device card](../../app/android/src/main/java/DeviceStatus.kt)
shows connection status and a scanner shortcut. Refreshing the device list
keeps the Add device and scan buttons active. Edits that depend on a device
revision wait for the refreshed data. Saving still disables both buttons. Add device opens a sheet
with Nearby on supported systems, scanning, code display and code entry.
The sheet closes before opening the selected method. The secure code dialog focuses the input on
open. Selecting a recommendation requires confirmation before sending a
candidate request. It never grants trust.
[Nearby](../../app/android/src/main/java/PairingNearby.kt) uses the
[foreground discovery window](device-contract.md#mobile-nearby-pairing)
on Android 14 and later. Available approval buttons name the exact paths.
Android 17 and later require local network permission. Code pairing remains
available independently.
History tags use revision-checked updates and Engine tag queries.

## Clipboard and shares

Mobile history displays the last persisted occurrence of each record. Content identity and the latest source device come from Engine.

Mobile hosts include the native clipboard generation and available write marker in the local copy identity. Android allows explicit image reads and new image generations through its fingerprint filter. Engine checks the current verified write before admitting a capture.

Android keeps one private digest of the most recent timestamped clipboard
version it observed or verified after a write. When the sync process restarts,
a matching readable snapshot establishes a baseline without automatic capture.
The digest cannot authorize a write or replace a live read. A new copy made
while the process was stopped has its own generation. Explicit reads and
snapshots without an Android timestamp retain the usual capture rules.

For the first new automatic change on Android, the Engine can wait for
an existing independent LAN grant to authenticate when no route is available.
The [startup deadline](sync-backend-contract.md) includes time
spent initially suspended. A retained baseline does not count as a change.

Clipboard application and history copy use the same Engine decision as Desktop.
The binding carries `derive_png` in the apply ticket. On authorized writes it
reads the original through the ticket lease and publishes a complete PNG file
for UIKit or the Android content provider. Clipboard generation checks, write
confirmation and original-byte sync remain independent of conversion. See the
[image contract](original-image-contract.md).

Android SAF copies the selected v1 backup to private cache before passing
it to the existing migration session. Android share intents stage
items for import in the main application. Both platforms cap pending share
payloads at 4 GiB and keep separate item-count limits.

### Incoming share queue

The host reads the queue on mount and activation.
The iOS native host defers queue reads and saves while it is in the background
and prompts another scan after it restores the Engine in the foreground.
The host defers unreadable entries until another activation or handoff and
continues scanning later entries. It removes an item only after the app
accepts its decoded history record. If removal fails, the running app retries
cleanup without reopening the sheet. The last dismissal or failed scan
restores the manual clipboard probe.

In the standalone Android Dev build, [HomeActivity](../../app/android/src/main/java/HomeActivity.kt)
routes cold and warm share intents to [ShareCoordinator](../../app/android/src/main/java/ShareCoordinator.kt).
The Binder connection announces the share before foreground activation, including
after reconnect. A private inbox entry retains its request ID across retries.
Only a panel opened from this queue marks a history resend as a system share.
An unsaved draft stays open until dismissed.

For existing inbox entries and Android shares, the main application saves staged content to local Engine history without
requesting network dispatch. Once saved, the item opens in the same device
send sheet as the history action. The first saved item in an incoming batch
advances an open send sheet to the shared item without a manual dismissal.
The host waits for a visible sheet to finish dismissing before it presents the
shared item. Other items in the batch remain queued. Dismissing the sheet keeps
the history record. Both entry points require an explicit device selection and
reuse the stored record when sending. The sheet reads transfer status from the Engine.
The Android [recipient tile](../../app/android/src/main/java/SendAvatar.kt) draws
progress clockwise on a rounded rectangle around the avatar. Its corner badge
distinguishes device type, receipt, relay storage and failure. The history send
sheet keeps the preview and broadcast controls outside the scrolling grid
when the window has enough height.
When local dispatch rejects the send for exceeding a size limit, the sheet
directs the user to Settings → Storage to adjust the single-file or total
content limit.
Each opening of the in-app sheet ranks trusted devices by descending local count of explicit
sends queued from the sheet. Ties use the Engine's device creation order.
The app saves the counts on this device across restarts. The ranking uses the
counts from when the sheet opened. Connection and relay availability update
on the existing cards without changing their order.
The sheet counts connected trusted devices as available. A disconnected
trusted device also counts when it has a ready relay route, Relay is enabled
and the outbound policy allows Cloud. Broadcast targets these devices.
When LAN Direct is allowed but Cloud is unavailable, broadcast preserves
the previous target set of connected trusted devices and trusted devices
with a ready relay binding. The binding limits the scope of the attempt.
It does not establish LAN reachability. Only the Engine knows LAN candidates.
When the attempt includes additional devices, the sheet shows the number
of targets separately from the known available count. Device status and
iOS Live Activity estimates do not infer a LAN route from a relay binding.
Explicit selections still go to the Engine. Broadcast filtering does not
restrict progress tracking for accepted operations. Reported operation
routes take precedence over estimates. The iOS send sheet and Home use the same
rule for a multi-target send, including after the sheet closes. The Live
Activity leaves the route blank while any target route is unknown. Once all
routes are known, it shows the common route or `hybrid` for distinct routes.
Opening the same history item in a new sheet shows only ongoing transfers
from earlier sheets. Completed and failed results stay in the sheet where
the user started the send.
The user can dismiss the sheet during preparation, queueing, transfer, or
confirmation. On iOS and Android, the app continues submitted transfers
after dismissal. Queued transfers start when ready. The user can cancel a
selected transfer with the device tile's cancel action.
The iOS transfer center also follows camera, photo picker, file and clipboard
operations by their Engine targets. A local save alone creates no transfer.
The history menu and the dock open one sheet on the main screen. It stays
open when the last send finishes and the dock disappears.
Retry submits only the failed device with the original history ID and
preserves the system share intent. The Live Activity uses aggregate progress
without exposing names, identifiers or previews.
A late file picker or clipboard result cannot start another send from the
closed sheet. Saved history and completed deliveries keep their results.

### Foreground capture and application

When clipboard detection is enabled, the iOS host probes for text or images
after the main screen subscribes and when the application returns to the
foreground. Auto-push reads eligible new content through the Engine clipboard
observation pipeline. With Auto-push off, Home offers a manual read. If an
automatic read cannot obtain the content or the observation fails, Home offers
the same manual read. The automatic observation pipeline follows the Engine
automatic sync policy and suppresses clipboard writes made by the app or its
keyboard. A successful read clears the Home prompt for that clipboard version.
The foreground host reports clipboard reading as available after it reads a
supported payload from outside the app. It keeps that result across Engine
reopens in the same app process and updates it when a supported payload cannot
be read. The paste permission buttons in onboarding and Settings read and
discard the clipboard payload.

The Android foreground service keeps the app-owned Engine active
while the service runs. Clipboard observation still requires the foreground
conditions reported by the host.

For a manual clipboard upload, iOS reads existing HEIC, HEIF, JPEG, or PNG
data from the pasteboard. Android reads encoded image data from the clipboard
URI. The hosts keep the encoded bytes. iOS imports PNG within the Engine
representation limit as a clipboard image. Android selects among seven
advertised image MIME values and streams the selected URI under its format
limit into an image representation. A single clipboard URI with a Provider
`image/*` MIME also enters that path when the clip advertises only
`text/uri-list`; explicit picker and camera files retain File kind. Android
submits manual uploads through its clipboard observation pipeline and
bypasses the recent peer fingerprint comparison for those reads. When iOS receives only pixels,
it renders a standard-range PNG with a longest edge of at most 3072 pixels
and checks the resulting size against the Engine representation limit.

The mobile host detects a system share before it resumes automatic clipboard
work. Send To holds the share session through import and dismissal. While the
session is active, automatic clipboard capture and application pause. Remote
receipts remain available for manual copy. On Android, the UI reports the
share session to the Engine owner before it reports foreground activation.
After dismissal, iOS offers manual capture for the clipboard content that
was already present. The native Share Extension stores the pasteboard
change counter in the App Group before enabling Send. At dismissal it
atomically refreshes that counter. If the refresh fails, the original
counter still protects the earlier copy. Unic requires manual capture for
a matching counter or an unreadable record. A newer copy follows the usual
capture policy after a direct share. After an in-app handoff, the first
probe after dismissal treats the current copy as manual even if its counter
changed during the handoff. Android uses the
next readable clipboard snapshot as a baseline. Subsequent copies use the
ordinary capture path.

Immediately before an automatic write, each mobile host checks for an
unobserved local clipboard change. The host defers the write on a conflict.
It also defers application of a Relay catch-up receipt after a local clipboard
change in the current foreground session. The clipboard and an explicit send
can progress independently of mailbox download and local receipt commit.

Android can capture verification codes from new incoming SMS broadcasts.
The setting defaults off and requires the operating system's incoming SMS
permission. The native receiver accepts only a single unambiguous code. It
submits the code as plain text through the automatic capture pipeline, without
writing to the system clipboard. The Android host applies the existing
background runtime, upload, network and automatic capture gates. Engine
applies its automatic sync and backend text policies. The sender and message
body are discarded after recognition. See the
[Android SMS acceptance procedure](../exec/android-sms-verification-capture.md).
