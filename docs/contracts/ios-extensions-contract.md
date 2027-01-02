# iOS Keyboard and Share Extension contract

> The [iOS host](../architecture/overview.md#mobile-clients-and-in-process-engine) and its extensions share an App Group.
> Only one process owns the Engine profile at a time. Respect permissions and foreground lifetimes.
> Use [Engine receipts](engine-clipboard-contract.md#62-提交与操作) for delivery. Never log clipboard content or pairing material.

| Task | Rules |
|---|---|
| `unic.lock`, startup and background deadlines | [App Group ownership and background sends](#app-group-ownership-and-background-sends) |
| Full Access, word selection, pasteboard | [Keyboard Extension](#keyboard-extension) |
| `SendHistory`, LAN readiness and receipts | [Shared extension sender](#shared-extension-sender) |
| `NSItemProvider`, queue limits and retry | [Share Extension](#share-extension) · [Staging and delivery](#staging-and-delivery) · [App queue](mobile-client-contract.md#incoming-share-queue) |

## App Group ownership and background sends

The development app, Share and Keyboard use the same [variant-specific
App Group](device-contract.md#mobile-nearby-pairing) on iOS devices
and Simulator. The host resolves the Engine profile, incoming shares and
keyboard snapshots from that container. The production legacy import group
is separate from the active production profile.

The keyboard guide treats the system keyboard list as an installation hint.
Only the extension checks current Full Access. A trial can report a writable
App Group heartbeat from this visit for up to one minute. Backgrounding
invalidates the observation. Focus and input mode changes trigger checks.
Typing does not reload preferences or send keystrokes.

The iOS main app and keyboard take turns holding the Engine's App Group data
directory lock. The main app admits its normal Engine startup when iOS reports
the app active. It defers a pending initialization until the app becomes active
again. The keyboard admits startup while its view is visible. Lifecycle
callbacks revoke the current startup generation before queuing shutdown.
Engine close attempts storage shutdown before releasing the data directory
lock. An error in either step leaves release unconfirmed.

The main app lets admitted sends, including Relay uploads, run for up to
25 seconds in the background, reserving five seconds of the available time
for Engine release. The iOS host updates the existing Live Activity from
Engine byte counts during this window. It ends the activity when sends
finish or the window closes. The host retains active sends until completion
or Engine release. The foreground transfer center reads operation snapshots
on registration, operation events, resync and activation. It consumes the
last background snapshots before retiring them. A new Engine never looks up
an old operation. Without a terminal receipt, release leaves the delivery
unconfirmed. Resetting the profile or terminating the process clears this state.

Keyboard snapshot refreshes run while the app is
active. During handoff, a pending refresh checks the short snapshot budget
between items and before publishing. The last complete snapshot remains
available if the refresh cannot finish. The keyboard releases its Engine under
a scoped system activity after its view closes. The Shortcuts background entry
requests execution time before opening an independent Engine. It leaves time
for release and keeps its work budget separate from normal foreground startup.
[Shortcut target selection and delivery](../architecture/pipeline.md#current-behavior) use the shared
profile. An unavailable App Group cannot select a different profile.

The iOS host records Engine close success or failure in the local system log.
A host that cannot confirm a close keeps ownership of that instance and stops
opening replacement instances through the same entry point.
See the [Engine lifecycle contract](engine-contract.md#4-生命周期).

## Keyboard Extension

The keyboard and Share use the [device connection rules](../architecture/identity-and-trust.md#device-connection-refresh).
Only a current keyboard snapshot with at least one online peer turns the
global indicator green. Its accessibility description includes the count.
Each target shows its own state. Local history loads and manual refresh
progress leave connectivity unchanged. Read failure or degraded startup
clears stale online indications. A new keyboard appearance starts with
unknown status and ignores results from earlier appearances.
With Full Access, Retry after a startup error starts the session again with
the current sync preference. During startup, repeated taps cannot start
another session. A live session refreshes its snapshot in place.

The iOS Keyboard Extension targets iOS 16.4, matching the host app.
Without Full Access, it reads text and links from the
local App Group snapshot and inserts them through the active text input.
The keyboard tracks consecutive text and space insertions for undo up to
4 KiB per insertion. Larger inserts clear the stack because undo invokes
one deletion per character. Before
deleting, it checks the document identity, empty selection and fingerprints
of the expected text on both sides of the cursor. A mismatch, cursor scrub
or keyboard dismissal discards the stack. This includes cases where the
host truncates the expected context. Replacing a selection or joining
an existing character also clears undo history.
Full Access enables image clipboard actions, changes to pins, and live sync.
The app and keyboard both fetch up to 50 recent records and 25 pinned records
independently. The snapshot keeps their union in recent-first order, storing
each ID once. Both windows share the 20-image limit. The pinned tab and its
badge show at most 25 pins after local changes.

Each keyboard history row shows a single tail-truncated line. Tapping a text
row inserts its message, including the surrounding message for a verification
code. Up to two local suggestions insert just the selected field. The keyboard
uses contextual patterns on the first 320 characters for these shortcuts.
The app and extension keep up to 64 KiB of UTF-8 preview text. If the preview is
truncated, the snapshot can reference a complete text file of at most
1 MiB in the shared media directory. Missing or invalid files never fall
back to inserting the preview. Loading a file checks its content digest,
the active row and the input context. Dismissing the keyboard cancels
pending insertion. Text up to 256 KiB goes directly to the input proxy.
Above 256 KiB through 1 MiB the user must confirm first. For larger or
unavailable text, the keyboard directs the user to copy from the app.
These limits also apply to text selected in the word picker. The proxy
does not report whether the receiving app accepted the entire string.

A left swipe or the More button reveals row actions. Opening another row or
scrolling closes the previous one. Text rows offer word selection by swipe
or long press. Long-pressing an image opens its preview.

The picker uses the system tokenizer and preserves source offsets across
word and character modes. VoiceOver exposes each token as a button with
its selection state. Activation uses the same selection as a tap.
A tap toggles a token, horizontal dragging paints
a selection and vertical dragging scrolls. Long messages use pages of 1,000
characters. Select All covers every page. The picker also checks the first
2,000 characters for additional fields and named entities on the device.
Insertion uses the same undo checks as a text row.

With Full Access, Send To lists trusted devices in two columns. Icons use
the reported device kind. The keyboard updates the status on existing peer
refreshes. The status reflects connections on enabled, authorized bindings.
A tap selects a retained history ID and one trusted device. A sync summary
can advance the revision of the same record. It must not block a second
recipient or a retry. The panel checks that the history row still exists.
Engine validates the retained content on submission.
The panel stays open. Each device button tracks its own attempt. Other
devices remain selectable. Only a retryable result allows a retry on that
button. An attempt can update only its original row and device. Closing the
panel clears completed results. Active attempts survive history window
changes and continue after dismissal until completion or keyboard shutdown.
An attempt that finishes offscreen leaves the button available on the next visit.

### Layout and clipboard writes

The iOS Keyboard Extension places its dismiss button immediately after Delete
in the edit row. The dismiss button remains visible when history is empty or
Full Access is off. The edit row uses an icon-only undo key with the same width
as the category sidebar. The space key fills the remaining width and narrows
as the keyboard narrows. A separate globe row appears only when iOS requires it.
On iPhone, the extension sizes the keyboard from the height of its current
display in points. It uses bounded portrait and landscape ratios and a smaller
height without Full Access. The category sidebar stays to the left of the
history. A tap selects a category directly. Each downward swipe inside the
sidebar selects the next available category. Each upward swipe selects the
previous category. The highlight moves to the selected category, and the
sidebar scrolls to bring that category fully into view when needed. The Sync
button stays in the sidebar footer and responds to taps.
The extension recalculates during layout and stores no display dimensions.
Before the display is available, it uses the fixed fallback height. iPad keeps
its fixed height.

The iOS main app and Keyboard Extension use local-only pasteboard writes for
received content and history application. They relate a successful write to its
native snapshot and share the observation state through the App Group. See the
[clipboard observation and application contract](engine-clipboard-contract.md#8-剪贴板观察应用与防回环).
The shared Engine compares automatic captures with recent authenticated
paired-device receipts, including when a host deferred the clipboard write. See the
[clipboard pipeline](../architecture/pipeline.md#current-behavior).

The iOS Keyboard Extension observes captures through the Engine and keeps a
bounded send queue while it is open. A capture retained as local only stays out
of that queue. For the current capture, the keyboard
resends the existing history item once to each peer whose initial relay send
failed with a retryable error and whose peer session is now connected. It
checks both operation and device events, so either event can arrive first.
A manual retry uses up that peer's automatic retry. Closing the keyboard clears
the queue.

## Shared extension sender

Both extensions use the Swift sender in
`app/ios/Host/Extensions/`. It reads the selected device's
enabled routes and submits the existing history ID on the host's Engine
queue or actor. If that device has an approved LAN binding but no usable
connection or Relay route, the picker waits before the first submission.
It checks readiness every 500 ms for at most 30 seconds. A changed LAN grant
or loss of trust ends the wait. Only a committed `no_targets` without an
operation can trigger another submission after a route becomes available.
No queued or ambiguous request is replayed.

Each active operation has its own event observer with a 750 ms fallback.
Observations expire after 30 seconds without progress. The sender matches
the request, operation, history when present, and target before applying a
result. The ring uses reported byte counts. Finishing a write or entering
the queue does not establish delivery. Only a remote receipt confirms
delivery. Relay storage means waiting for reception. A discarded target,
an unconfirmed result and a retryable failure have separate labels.
An explicit target superseded in the waiting slot before any receipt
is retryable. An interrupted send or an unconfirmed local write still
requires a receipt check before resending.
Manual sends never enter the automatic capture batch or its retry queue.

## Share Extension

When the iOS app shares diagnostics, history or selected text, it adds an
empty representation specific to its own Share Extension. The matching
extension completes immediately without opening the shared profile. After
the system sheet closes, the host checks the completed activity identifier,
stages its original items and publishes them to the inbox for **Send To**.
Cancellation and other activities leave the inbox unchanged. The marker
alone cannot import data or authorize a send.

For shares from other apps, the iOS 16.4+ Share Extension presents its
SwiftUI device picker in the source app. The picker fills the system extension container. It does not present
a second sheet. Device discovery and input staging run in parallel. While discovery runs, noninteractive placeholders reserve the
first row of device cards. Reduce Motion disables their pulse and fade.
The picker shows devices without displaying the shared content or decoding
image thumbnails. Compact layouts use smaller avatars. The send button stays below the scrolling
content. Local trusted devices are selectable before networking starts.
Send accepts the selection while staging finishes. Dispatch requires a
ready draft, a running Engine and a fresh trust check.

The app, keyboard and share targets link one app-embedded dynamic
`UnicCore.framework`. Only one process can own the initialized App Group
profile at a time. The extension uses the same bounded lock acquisition as
the keyboard. Clipboard observation and application are unavailable. The
extension only requests app activation when the user taps **Unic ↗**. It
never reads clipboard contents.

The app, Shortcuts, keyboard and Share Extension use the same
[iOS format list](../../app/ios/Host/IOSClipboardFormats.swift)
for plain text, HTML, PNG, JPEG, TIFF, WebP, GIF, HEIC and HEIF. The
clipboard and Shortcuts image selectors use the image subset. Native image
write-back remains PNG-only. The Share Extension advertises no write
formats. Its input comes from the source app's item providers. The system
matches a data representation on every attachment so an HTML-only provider
can appear alongside links and files. The extension checks the combined
item count and selects the representation before loading it.

### Staging and delivery

Each presentation privately stages up to 20 text, URL, image, movie or file
providers. It reserves space across active drafts and published items under
a short lock, with a 64-item total and a 256 KiB limit per text item.
File copies use the provider's suggested name or source name and preserve
the bytes. File URLs use the source extension for type inference. A live
directory lock protects each draft from abandoned-draft cleanup.

Selection starts empty. Only Send commits each item locally, checks for a
retained history ID and calls `SendHistory` with the selected trusted devices.
The iOS extension and the app's incoming share sheet mark only that send as
a system share. Android imports supported encoded image streams as images.
The Engine sets `send_intent` to `share` for every content type on this path,
including images shared from Photos or a file manager. The receiver decides
whether to save a file. Later history sends use `explicit`.
Each recipient has a separate ordered queue. The extension reuses one local
history entry per item. The shared extension sender handles readiness and
submission for each recipient. A ready LAN or Relay route can send
independently of P2P. A waiting arc shows
no percentage. Transfer percentages use only Engine byte counts. Only `remote_received` confirms a
remote commit. Relay storage and refusal have separate outcomes. A local
write waits for a receipt and remains unconfirmed if none arrives. Only
retryable pairs reuse the same history ID for a user-requested retry.
Stopping cannot undo a delivery. An unconfirmed close retains the Engine
and prevents another acquisition. Unpublished drafts are released after the
last provider callback. No background delivery is promised.

**Unic ↗** only requests app activation. The extension releases its Engine
before asking its window scene to open the matching app variant. The URL
carries no share data. Opening Unic does not publish the draft, send content,
or request another picker. If iOS declines, the extension stays open and
shows an inline message. It can reacquire the profile to retry failed
targets using the saved history IDs. Successful targets stay complete.
The action is disabled during delivery.
A commit without retained history stops the batch.
