# Desktop history, clipboard and file contract

> [Desktop runtime](../architecture/desktop-runtime.md#window-ownership) gives each window its own reads. Discard stale results.
> Use the [service](local-service-contract.md#scope) for clipboard operations. Never invoke `unic` from Desktop.
> Preserve user-owned files. Only the [history ledger](history-contract.md#unified-cleanup-and-storage-budgets) can authorize deletion of managed payloads.

| Task | Rules |
|---|---|
| History list, grid, search, Quick Panel | [Toolbar and details](#history-toolbar-and-detail-views) · [Browsing](#incremental-history-browsing) · [Search reads](#search-reads) |
| Cache, thumbnails, Quick Look | [Detail prefetch](#history-detail-prefetch) · [Previews](#history-previews) · [Source](#history-source-application) |
| Clipboard image formats, restore, Send To | [Image writes](#desktop-clipboard-images) · [Restore](#restore) · [History sends](#send-from-desktop-history) |
| Directory snapshots, Downloads and `CacheDir` | [Directories](#directory-capture-send-and-receive) · [Ownership](#file-ownership) · [Cleanup](#cleanup-invariants) |

## History toolbar and detail views

The list and grid retain a scrollbar gutter, stable IDs and viewport reporting.
The 44-DIP toolbar integrates `SplitViewProps.SearchCentered` and
`TokenSearchFieldProps.Unified`. Windows and Linux reserve 30-DIP caption
buttons. The 10-DIP leading inset aligns to the 48-DIP rail. On macOS
the traffic lights sit at `(14, 14)` DIP.

`desktopkit.ToolbarLayout` uses available width after sidebar, zoom and
host controls. The thresholds are cumulative.

| Width | Layout |
|---|---|
| Below 600 DIP | Tighten spacing, hide decorative shortcut pills and compact the single-pane back button. |
| Below 480 DIP | Show a search trigger or active-filter badge. Click, `⌘F`/`Ctrl+F` or filtering opens full-width search. Keep caption controls accessible. Empty Escape or outside blur collapses the field without losing filters. |
| Below 360 DIP | Move secondary commands to overflow. |

The history toolbar retains command hit targets, search disclosure and list/grid switching. The search model in `desktopui/internal/browse/editor.go` handles @ devices, # tags, / types, on: time and ext: extensions; candidates, counts, badges, keyboard completion, literal fallback and caret-preserving edits share the existing filter state. One Escape clears the search text and conditions and dismisses open candidates. Escape in an empty focused search returns focus to the history area in the wide toolbar. In the narrow toolbar, it collapses search and focuses the search trigger. Badge removal resets its dimension; Backspace in an empty query removes the last badge while preserving other dimensions. Native modifiers remain host-specific.

The inline search slot requests 456 DIP before the toolbar distributes spare width to the surrounding spacers. The slot shrinks when the heading, history commands or host caption controls need room. The search field fits full condition badges or their short labels into the measured slot while budgeting 120 DIP for query text and reserving space for the clear button. If short labels do not fit, the filter button retains the active count and its popover lists the active conditions with individual removal controls. Resizing retains the query and selected conditions.

Switching list and grid slides horizontally by 28 DIP and reveals or hides
the grid card-size slider. Respect `ReduceMotion` throughout.

- `GroupedList` uses inset `ItemListItem.CardRow` rows, a blue selection
  border, source icons with kind badges or thumbnails, deduplicated excerpts,
  tags and hover copy. The detail pane includes a link card, three-column
  facts, directional transitions and a floating action dock.
- `GroupedGrid` uses source identity or a content-kind fallback, short text,
  inset code and file previews, enriched link and video cards, full-bleed
  images, tags, pin state and hover actions. `SplitViewProps.Drawer` opens a
  full-height detail card over the trailing title-bar band with 8 DIP inset,
  12 DIP corners, a 48-DIP top bar and a pager. Retain the drawer during exit
  and recede the canvas. Show preview, facts, tags, delivery and actions.

## Incremental history browsing

When switching between list and grid, History paints the results in place at
full opacity. The grid uses the retained content area's width for its first
frame, then follows its own measured width on resize. The toolbar can animate
the layout selection and card size slider independently.

Last Recorded orders the main window and Quick Panel by recording order. Each row shows the last occurrence time.
Recently Used also considers the last successful restore and displays its time when it is later than the last occurrence.
Creation filters still use the first creation time.

Desktop loads history in 50-entry cursor pages as the list or grid approaches its loaded end. It retains a 500-entry sliding window, bounded cursor checkpoints and one selected detail outside that window. Scrolling toward an evicted newer page reloads it automatically. Stable item keys retain surviving scroll anchors.

When a replacement query publishes results, the main history list or grid scrolls to the first group header. If the results contain an item that Desktop has requested to reveal, Desktop scrolls that item into view instead.

The [tag manager sheet](../../app/desktop/internal/desktopkit/sheet.go)
keeps its modal scope and selection through the exit animation. The native
owner schedules the end of that animation at the BoardUI deadline so input
returns to history even if the host stops delivering frames. Reopening the
sheet cancels the previous deadline.

### History detail prefetch

Each window owns a [detail scheduler and content cache](../../app/desktop/internal/desktopapp/history/details.go).
The list, grid and search results share it. The scheduler queues visible items first.

| View | Visible items | Extra loaded items per side |
|---|---|---|
| Main History | Inclusive `ListState.VisibleRange`, excluding group headers and accounting for grid columns | Up to 10 |
| Quick Panel | Intersecting rows or the nine displayed image cells | Up to 3 (one grid row) |

Near the loaded tail, the main list requests the next result page to fill the lower buffer.

The selected detail has first priority, followed by visible entries and then buffer entries. At most four content reads run concurrently. Repeated frames reuse cached content and in-flight reads. Selecting a ready entry displays its cached detail in the same frame. An image first displays its cached thumbnail while a separate read loads the selected preview. Annotation revisions refresh [Smart Preview metadata](#history-previews) through that cache. An initial read, fast scrolling ahead of prefetch, or unavailable content can still show the existing loading/error state.

Leaving the window cancels obsolete reads and clears payload references from both the cache and entry projections. The currently selected detail retains one additional payload while its row is outside the window. Switching selection releases that exception. Canceled reads retain their slot until completion. Late results cannot repopulate an obsolete window or query. A change to kind, size or parts invalidates content. A metadata revision retries failed reads and refreshes eligible annotations. Otherwise unchanged background reconciliation preserves them. Neighbor images retain thumbnails with an edge of at most 256 pixels. A 32 MiB conservative reservation for thumbnail CPU pixels, mip levels and encoded reconstruction data determines a smaller power-of-two edge for larger windows. The existing original-resolution selected path is bounded by 32 MiB of encoded data and 16 million pixels. Changing selection downgrades the previous preview; stale tier completions cannot replace the current tier.

The GUI and Quick Panel use the same [history image preview](#history-previews) logic for image representations and single-image files. It supports PNG, JPEG, TIFF, WebP, GIF, HEIC, and HEIF, and retains BMP file previews. Animated GIF and WebP previews show the first frame. The image preview keeps the oriented original dimensions for labels. The Quick Panel offers actual-size display when the preview retains those dimensions. Copy and export use the history item and its original representation. An unavailable preview leaves the image record and its original export usable.

The [preview binding](../../app/desktop/internal/desktopui/internal/browse/details.go) retains only render resources alongside the content cache. The [bitmap owner](../../app/desktop/internal/desktopui/internal/browse/images.go) follows a picture across projections and retained selection. The GUI list, grid, detail pane and Quick Look share the Quick Panel's bitmap paint callback. It schedules mygo `Bitmap.ReleasePixels` after an accelerated paint. A preview drawn in software keeps its decoded pixels while the view owns it. The bitmap retains its encoded reconstruction data for lost GPU textures. Undrawn thumbnails keep their small CPU raster. No recurring rendering timer is added. Each UI process owns a cancellation-aware image request/decode slot through response close, decoding, scaling and re-encoding; the four-content-read limit still applies. The independent GUI and quick-panel processes reuse this code with separate queues. Existing per-entry text and manifest bounds remain in effect. Failed previews stay cached for the current window and can be retried after leaving and reentering it. This cache is local to the desktop session and does not change Engine history or transfer ownership.

Run `make desktop-e2e CASE=search-contract` for real-service viewport scheduling, immediate cached selection, eviction, reverse scrolling, query replacement and quick-panel process evidence. This process scenario supplies viewport indices directly and does not establish native scrolling or visual timing. Run `make desktop-e2e CASE=image-previews` for real-service thumbnail and selection, the shared format matrix, original-byte export, EXIF and serial image reads. See the [prefetch receipt](../exec/history-detail-prefetch.md) and [memory receipt](../exec/desktop-memory.md). Normal GUI close terminates its process. The independent quick panel drops its windows and history binding between activations. After window teardown, it clears the cancelled history binding and projected rows from the old view, so retained window callbacks cannot keep those history payloads alive. Historical selected-original input allocation and native costs are recorded in the [quick-panel receipt](../exec/quick-panel-memory.md).

### History previews

Hovering a history list row reveals the quick-copy button. Hovering the
button switches both its icon and label to `text-on-accent` on `accent-500`.
DesignSpec checks the hovered label against the button fill in both themes.

When copying a history item returns `unsupported`, Desktop tells the user that
the device cannot copy the content. Only pairing should suggest switching
sync channels for an incompatible ticket.

Desktop keeps link-tagged items as text. The list, grid and selected detail use a valid stored `link_preview.v1` annotation for the link preview. Without an annotation, they show the original text. When enrichment updates an item's revision, Desktop refreshes its cached annotation and assets through the local service while retaining the cached clipboard content. See [history enrichment](../architecture/pipeline.md#asynchronous-history-enrichment).

The history list, grid and both detail layouts use stored Smart Preview annotations for verification codes, colors, JSON, QR codes, archives and tables. The verification code detail includes the original message. Color previews use swatches and show HEX, RGB and HSL in detail. JSON previews show the top-level count and a bounded, collapsible field tree. The original JSON text is available in the detail. QR previews keep the image and display the decoded text in detail. The user can select the decoded text or explicitly open an HTTP(S) link. Archive cards show up to 12 top-level ZIP/TAR entries. CSV/TSV and XLSX cards show at most four columns and five data rows; an XLSX without a readable grid shows sheet names. Copy and send use the original history item. Items without an annotation use the normal content presentation.

Web link previews use available artwork as the full-card background in the grid and selected detail. The list uses a compact preview. In the grid, enriched links without artwork and video metadata cards use solid tinted backgrounds. The video play emblem retains its hover feedback.

Image preview admission occurs before `HistoryContent` can open or materialize a
response. Each UI process owns one slot through response close and decode completion.
The independent GUI and Quick Panel reuse this implementation but have separate
queues; this is not service-wide admission. Selected originals take priority over queued
neighbors. Cancelling a queued request removes it without opening a response; a
cancellation racing admission returns the transferred slot. Each view retains its
four-job bound and cancels one pending neighbor when selection needs that job.
Text and directory metadata do not take the image slot. Single-file candidates
also take it because their image MIME/name can be known only after response open.

The [prefetch window](#history-detail-prefetch) limits neighboring images.
One second after the last image job finishes, with no detail reads pending,
Quick Panel returns unused Go heap pages in the background if the backed heap
is at least 32 MiB. The selected original and visible thumbnails stay available.

History and Quick Panel share the same preview loader. When the service refuses
to open a content stream with `resource_exhausted`, the loader waits 25, 50 and
100 ms before successive retries. The same view job, cancellation and deadline
cover all attempts. If the service stays busy, the view pauses further neighbor
prefetches. Changing the selection or query lets the view retry those entries.
Rendering another frame does not restart the read. Preview retries never replay
a copy or paste.

One preview policy selects a supported image representation from history and
detects the encoded format of a single image file from a bounded prefix. It
handles PNG, JPEG, TIFF, WebP, GIF, HEIC, and HEIF, and accepts BMP files.
Animated GIF and WebP show their first frame. A file preview keeps the file
kind. Copy and export retain all original bytes, including later frames.

Streaming thumbnails use one 64 KiB input buffer over the shared byte limiter.
This separates codec read sizes from local-socket reads and permits short reads.
They stream the existing 32 MiB-bounded input through the existing
image codec and EXIF handling. Only inspected dimension-header bytes are replayed;
ordinary encoded images are not first copied into a whole-input buffer. The header
replay buffer uses the same encoded-input budget. Full decoding starts only after
the existing 16-million-pixel dimension check. A bounded remainder read detects
trailing input beyond the byte limit. Context checks cover reads and codec/resize
phase boundaries; a running codec/resize call is not preempted. Selected streaming
previews retain full dimensions and encoded reconstruction bytes within
32 MiB. An offset GIF frame generates a full-size PNG for reconstruction.
For a selected
original, a fixed 64 KiB copy buffer bounds individual read requests when the
response supplies a valid length. On macOS, PNG originals with a length hint
from 2 to 32 MiB use a read-only mapping of an unlinked private file for
reconstruction bytes. The bitmap owns that mapping until collection. Other
originals reserve their known buffer size once. Unknown or over-limit lengths
keep the bounded fallback. The actual byte limiter and raster check stay
authoritative when a hint is inaccurate. Neighbor thumbnails keep their streaming
path. See the [image implementation receipt](../exec/desktop-image-memory.md) and
[independent quick-panel receipt](../exec/quick-panel-memory.md).

JPEG, TIFF, and WebP image representations, animated WebP files, and all
HEIC and HEIF previews stage encoded input in a private temporary file.
Desktop limits staged image representations to 128 MiB and file previews
to 32 MiB. The staged decoder
checks dimensions before decoding. The source limit is 20 million pixels and
8,192 pixels on either edge. Selected previews have a longest edge of 1,024
pixels. macOS Image I/O handles staged JPEG and TIFF. The Go decoders handle
HEVC primary images, still WebP, and the first composited frame of animated
WebP. Desktop previews and cross-platform clipboard rendering share HEVC, animated WebP and first-frame GIF decoding in `internal/imagecodec`. Mobile
bindings reuse the shared bounded TIFF decoder. PNG, GIF, BMP and
single-file JPEG, TIFF and still WebP use the
streaming limits above. The GIF preview places the first frame at its
original offset on the logical canvas. Receiver history uses the same local
preview policy for content from direct connections, DERP and Hybrid Relay.

The GUI history list, grid, detail pane and Quick Look use the same bitmap
paint callback as the Quick Panel. They schedule CPU-pixel release after
accelerated painting. Software previews reuse their decoded pixels while the
view owns them. The bitmap keeps the encoded preview or original image for
texture recovery.

Windows history detail and Quick Look offer **Copy image** for a single file
with a supported, decoded image preview. GIF and animated WebP use **Copy
first frame**. The detail menu and Quick Look retain **Copy file**. Enter,
list actions, Quick Panel and automatic receive use ordinary restore semantics.
The GUI sends only a history ID to the [local service](local-service-contract.md).
The adapter reads the leased original and verifies the native clipboard
before showing success. The [image contract](original-image-contract.md)
defines the supported formats, limits and preservation rules. The dock shows
the completed action for 1.5 seconds. Copying the file leaves the image
button unchanged.

The Quick Panel keeps an available row thumbnail while loading the selected
image preview. When selection moves, it can restore that thumbnail immediately
and release the larger preview without fetching the thumbnail again.

Quick-panel reopening invalidates its cleared row projection even when the
service reuses an unchanged query/revision. It preserves the service cache and
reconstructs the real result list and satellite instead of an empty panel.

History events trigger revision checks. Configuration, peer, candidate and operation events wake their own readers. A 30-second bounded recovery probe detects missed notifications. An unchanged revision does not reload search results. Stream failure renews cursors, while query changes cancel stale generations. See [event delivery and idle history recovery](local-service-contract.md#local-event-delivery).

When the first result remains visible and singly selected in the main history list or grid, Desktop follows incoming results from the first page, selects the new first result, scrolls to the top and updates its detail. Otherwise, background reconciliation preserves the selection and scroll anchor. Filters and open detail state persist. Deleting the selected item closes its detail and preview. See the [search contract](history-search-contract.md#incremental-desktop-browsing) and [execution receipt](../exec/desktop-incremental-browsing.md).

## History source application

The history detail header shows the stored source application's icon and name immediately after device/time.
It uses `HistoryItem.SourceApplication`, including metadata received from another device.
Application identity stays separate from the clipboard preview image and source-device label.
Desktop uses the supplied display name, or the application identifier if the name is empty.
A missing or malformed PNG uses the existing generic package icon; unknown application metadata adds no header item.
Long names stay on one line within a bounded area. The tooltip retains the full name and identifier.
Application names are never translated. The accessible group label uses the desktop locale.

The History list, grid, detail, and Desktop and Quick Panel source filters localize the built-in `local` and `migration` source IDs using the current Desktop language. Service catalogue labels cannot override these two display strings. Other catalogue labels, including device display names, are preserved. Source IDs, matching aliases, and stored history stay unchanged.
The [source application contract](source-application-contract.md) defines capture and storage semantics.
The [Desktop source application receipt](../exec/desktop-source-application.md) records view acceptance and native evidence limits.

## Search reads

Quick Panel hides the result count while a search is pending. With no rows,
it centers a single spinner and search status in the results area. With
previous results still visible, a thin progress bar in the search field
indicates the update. The search icon stays in place in both layouts.

The main window and Quick Panel search persisted history through the service. Each opening owns a [browse.Editor](../../app/desktop/internal/desktopui/internal/browse/editor.go). It tracks the editable text, rune selection, active filter word, ranked suggestions and accepted filter IDs. The windows share the editor implementation and keep independent input and request state. While matching suggestions are open, the active word stays out of the text terms. An unquoted `#favorite` activates the Favorites filter immediately.

The editor projects accepted filters, free text, sidebar scope and sort order into `desktopmodel.HistoryCriteria`. Both windows use the tokenizer and query builder in `desktopmodel/history/query.go` for results, pagination and empty-result suggestions. Main-window filter previews use the same builder. The sidebar constructs separate scope queries. The filter menu and empty-result actions use the same edits for previews and accepted changes. Complete candidate pages survive search edits. History and device changes invalidate them.

Each window constructs its own `history.Session`. The session accepts one active traversal. A new query cancels that traversal and keeps the latest edit until the old worker releases its slot. Returning a result checks the generation, window lifetime and requested query. The owner processes each completion on its serial queue. The view supplies stable visible IDs and the current selection. The session resolves activation, selection after removal and whether to follow a new head row. Explicit activation takes priority. A main-window refinement retains an existing match in the same scope. Quick Panel resets its active row for a new query. A delayed hover preview does not change that row.

A service event marks only the affected readers. History changes schedule a revision probe. A new revision renews the tag list, counts and candidate catalogues. A peer change updates device facts. A configuration event also covers plugin and backend changes. A sort change yields a new query key. Color changes reuse the current page. The operation reader retains its own schedule. A broken event stream invalidates pending work before the owner applies queued results. The next reconciliation starts with fresh cursors.

On first open, the main window publishes the rows after the auxiliary reads. A failed first read, including a failed device candidate lookup, keeps the unfiltered History page in an error state with a Retry button. Until a successful read, the window uses the host language setting and hides the count and sample-copy prompt. A manual retry uses the same read slot as automatic recovery. The error stays visible while that read is pending. Quick Panel publishes the rows first and keeps them if the auxiliary read fails. Its metadata reader admits only settings, paired device status and tags. It skips pairing candidates, plugin lists, actions and sync backends. The binding retains raw record references for existing detail and action handlers. The panel uses a separate binding for these controls and opens no main window.

The `search-contract` process runs both sessions without a renderer. It holds a result while closing and reopening a panel and checks the main selection after recovery. The software list replays pages without a service client. See the [execution record](../exec/desktop-history-search.md).

In the main window, the toolbar owns focus, grouped badges, the filter menu and the narrow layout. The sidebar updates scope counts and their accessible labels in place. A count update between pointer press and release preserves the click.
Escape clears the active query and filter tokens. When the field is empty, Escape closes an open filter menu or leaves the field. Focus returns to the narrow toolbar's search button or to the history region in the wide layout.
The [detail scheduler](../../app/desktop/internal/desktopapp/history/details.go) owns one bounded cache per window. It gives the selection first access to four read slots. Cancelled jobs hold their slots until the owner receives their completions. A process-wide queue admits one main image or single-file read before opening its stream. Thumbnail sizing and encoded preview bytes have separate 32 MiB bounds. Search counts and content reads have independent cancellation and never share the desktop mutation queue.

The [reader](../../app/desktop/internal/desktopapp/history/content.go) selects representations, validates annotation payloads and closes streams. Only confirmed missing, expired or changed content marks an item lost. A busy service pauses prefetch after bounded backoff. The renderer prepares rich text and bitmaps on the worker and installs them on the serial owner after the ID, revision, query and viewport checks. The [native adapter](../../app/desktop/internal/previewhost/original.go) supplies optional mapped storage and platform decoding. A successful bitmap owns its mapping until the renderer drops it. Software paint retains CPU pixels.

History owns favorites, tag edits, accepted deletions, restore, action results and original-byte export. The binding keeps selection gestures, prompts and visual progress. The main window supplies file pickers and external open actions. Quick Panel uses its own open action. These writes retain the existing request identity and use the same local service as the read session.
Quick Panel keeps its compact field, horizontally scrollable filters, separate suggestion flyout and 300 ms typing delay. It supports multiple types and sources. It can display its first results before device and settings metadata arrives. It skips sidebar counts. Both windows require every selected tag and every text term in one item.
Search edits that cancel a request keep the latest query pending until a search slot is available, even when trimming whitespace leaves the query key unchanged.
The Quick Panel highlights the current filter suggestion across the full row with a BoardUI accent fill and on-accent text in both color schemes. The highlight follows arrow-key navigation.
Unsupported OS paste and semantic classifications remain separate from retrieval. See the [search contract](history-search-contract.md) for current checks. The [original acceptance record](../exec/desktop-search-implementation.md) covers the earlier implementation.

## Desktop clipboard images

The desktop adapter and standalone Quick Panel declare the same local write
capabilities. Each host prefers native writes and accepts a ticket for a derived PNG when a single image
has no native write path. The host verifies the full-resolution PNG after
writing it. Preview scaling never applies. See the [clipboard pipeline](../architecture/pipeline.md)
and [image contract](original-image-contract.md).

For example, when applying a single TIFF, the service stages the leased TIFF,
decodes the first frame at its original dimensions within the
[image limits](original-image-contract.md), and verifies the
clipboard against the generated PNG. History, export and later sync continue
to use the TIFF.

## macOS clipboard images

The native adapter in `unicd` reads the pasteboard's advertised PNG, TIFF or JPEG representation. TIFF and JPEG stay in their original encoding. The capture path stages their bytes in a private temporary file for the in-process Engine import. History restore and automatic application write the original representation under an Engine application ticket. The adapter verifies the native generation and the bytes it reads back before it advances the observation baseline. The Quick Panel reuses this path for history application. See the [local service contract](local-service-contract.md#adapter-session).

## Restore

`unic history use` accepts a history ID or `@N`.
The command waits up to 60 seconds for its own send operation, when one exists.
JSON output contains separate `restore` and `send` objects. Text output includes the local result, network disposition, operation ID and send outcome.
An incomplete send reports exit code 4 after printing the result. A local clipboard write remains applied.
`unic history action` also waits for its own send operation; `--apply` adds the desktop clipboard adapter requirement.
The CLI can supply `--request-id` for retry deduplication and `--json` for machine-readable output.
The host keeps up to 1024 restore results for 30 minutes per daemon instance.
A full result cache rejects new requests instead of forgetting a result early.
A restart ends that deduplication window. The application does not promise durable exactly-once delivery.

Engine authorizes resend with the last successful history apply token.
`SyncRestoredHistory` dispatches existing content without a new commit or captured processor call, excluding the origin peer when restoring a `remote_device` history item so received content is not bounced back to its sender.
The stored processor prohibition still blocks resend.
Applying an Action result uses the local-only apply path and does not trigger a second send.
Global sync, global file permission, backend policy, limits, and trust still apply.
A network failure cannot undo the local clipboard write.

## Send from Desktop history

Send To and Retry send the existing history item to explicitly selected paired devices.
Desktop expands All Devices to its paired device list, including offline devices.
The service uses Engine `SendHistory` for submissions with both a history ID and a device selection.
The transfer updates delivery status on the original item and does not create a new history item or rerun its processors.
Directory references are prepared for the transfer. Stored snapshots are sent from their retained content.
When a user copies a file that exceeds the cross-network file limit, the file stays in history. The user can choose Send To from the history entry's context menu and select a paired device. Engine requires a separate LAN Direct approval for that device. A cross-network pairing alone cannot send this file.

Retry shows activity in the button the user presses. It preserves the position of the button and the other delivery rows.
When the service reports the retry operation, the existing delivery card shows progress on the matching target row and preserves delivered receipts of other targets.
The history detail action dock stays in place during Retry and after completion.
Send To can open the device picker during Retry. The picker disables device selections until the retry completes.
History delivery details show LAN Direct when Engine uses that route, and Audit records the selected route for each target.
History detail shows per-item delivery status and offers Retry. Audit Log records retries. Desktop has no sidebar transfer center or popup.
Desktop waits for service admission before requesting cancellation.

## Directory capture, send, and receive

The directory flow follows the [directory contract](directory-contract.md). Default capture stores a cheap source reference. Desktop history distinguishes this reference from a frozen snapshot. Its send menu submits the selected history item and selected devices through the existing service. Scanning, preparation and sending have separate progress labels and an explicit cancel action. Linux settings disclose the identical-copy marker limitation. Native clipboard and visual acceptance are recorded separately in the [execution receipt](../exec/0024-directory-copy-and-send.md).

Default-cache directory application builds lease-owned views from retained members. Custom receives stage one complete batch under the configured destination, then publish it by rename. The host journals only its exact unpublished staging path in private profile storage before creation. Startup recovery uses those journals and validates destination identity; it never scans the custom destination or deletes published trees. Failed cleanup retains its journal. Existing custom destinations are never merged into or overwritten.

Before writing a prepared tree, the adapter rechecks the current clipboard against its observed baseline. A newer local copy defers the old application. Copying the same held paths again keeps their application lease while the new copy action is processed.

## File ownership

The desktop host supplies `DataDir/inbox/file-cache` through `Options.CacheDir` to reopen legacy managed files.
Engine also supports app-private receives for hosts with no receive callback.
Temporary import and receive staging remains separate from retained cache ownership.
Other hosts can supply a different app-private directory without exposing a user-selected destination to Engine.
Its SQLite ledger records payload identity, size, completion time, and availability.
Engine journals ownership before creating each payload directory.
Default-cache history, Received, and content leases share the retained payload.
Unified cleanup removes eligible history records and releases their managed payloads.
Capacity reclamation uses the same deletion path and tag exclusions.
If automatic cleanup is off or eligible records cannot free enough bytes, default-cache admission fails.
`parts[].available=false` reports unavailable default-cache content.
Reading or restoring unavailable content returns `resource_expired`.

The default Downloads destination and a configured receive directory both produce user-managed files.
The host supplies `Options.StoreReceivedFile` and `Options.StoreReceivedDirectory` for either destination.
The host opens the system Downloads directory on the first receive that uses the default.
Engine calls that callback with `ReceivedFile{Name, MIME, Size, Reader}` after processing the received content.
The callback consumes the stream and returns a readable `PersistentFileSource`.
The desktop host creates the file exclusively and owns its destination, permissions, and reference format.
For `send_intent=share`, text creates no file and files use the normal path.
A single image from Photos or a file manager uses the same destination and exclusive writer for an
independent copy of the encoded image. The receiver generates a unique
`Photo-<id>.<format>` name because image parts carry no filename. The history
entry remains an image and pastes normally even after the file is moved.
Automatic clipboard sync and ordinary history sends skip this write.
Ordinary received files keep their original basename when the local filesystem supports it.
If that name already exists in the receive directory, the host saves the incoming file in a new subdirectory under the same name.
The clipboard passes those paths to the file manager, which handles name conflicts in the paste destination.
Engine validates the source and stores its persistent reference without interpreting the reference.
A callback failure publishes no received item or history and does not fall back to the default cache.
The callback runs without Engine state, history, or content locks and must honor its context.
User-managed receives do not consume the retained managed payload budget.
Transfer limits, transient transfer resources, and disk-write errors still apply.
Custom finalization never silently overwrites an existing file.
The desktop host uses an opaque `desktop-received:` reference for custom received files.
`ResolveFileRef` resolves that reference after restart.
`FileReference` returns a checked host reference under a content lease.
`LocalFilePath` returns paths only for Engine-owned files and reports `unsupported` for host sources.
Only the desktop host decodes references for system clipboard writes and Quick Open
file actions. Quick Open obtains the checked file reference under a content lease
before resolving and validating the local path. The History list and grid reuse
the host reveal action when the user chooses Show in Finder or Show in folder
for a file or folder entry. The service resolves the first backed path on demand
and Desktop opens its existing location in the current graphical session. On
Linux the reveal command opens a directory in the file manager. On Windows,
Desktop checks the Directory and Folder default verbs on each reveal. With a
custom verb, Windows Shell opens the parent directory through the configured
handler. With the standard Explorer association, Desktop retains file selection
and quotes the full path. Neither route executes the received file.
Ordinary history responses, cache inventory, logs, and events contain no host references.
A partial custom destination from failed finalization remains for the user to inspect.

## Cleanup invariants

- Delete retained file content only when the default-cache ledger proves ownership and the open root confines the deletion.
- Use `os.Root` for cache publication and deletion. Refuse cleanup when the default-root identity changes.
- Reject a symlink as a managed root. Never follow a payload symlink into an external directory.
- Never scan a custom receive directory for old files, orphan files, or filename prefixes.
- Never unlink a custom received file on history deletion, history expiry, lease release, restart, or shutdown.
- Never enroll an earlier custom received file in cleanup after changing the active location.
- Keep payloads held by reads, sends, applies, or the clipboard.
- When a host defers startup cleanup, keep all cache payloads held. Admit new
  file reservations against available capacity without reclaiming held bytes.
- Service restart invalidates prior clipboard leases; persisted history and current content holders retain their own managed files.
- Admit headless file receives without waiting for a desktop baseline.
- Run bounded age/count cleanup after startup, policy changes, commits, and every 30 seconds while running. Each pass deletes at most 256 eligible records.
- Remove independent file-retention settings and payload-only eviction. One switch governs age/count cleanup and capacity-driven history deletion.
- Keep excluded records and their managed files. Manual deletion and explicit per-item expiry remain available independently.
- Delete logical records first. Reclaim physical payloads only after the final history reference and content/clipboard holder are gone.
- Keep failed-deletion bytes charged until physical deletion and ledger removal succeed.
- Do not run cache cleanup in offline migration mode.

The daemon no longer scans `clip-*` paths in the configured receive directory.
Temporary receive staging stays under the daemon's application storage.
After acquiring the profile lock, Engine removes plain `unic-content-*` and `unic-recv` directories from its InboxDir through `os.Root`.
This startup scan does not follow symbolic links, inspect the custom receive destination, or reclaim retained cache payloads.
Cleanup does not enumerate unknown default-cache directories merely because their names resemble generated IDs.

## Storage and restore code map

- `app/service/cmd/unic/history.go`: explicit history restore, Action execution and retry key.
- `app/service/cmd/unic/requirements.go`, `session.go`, `sendwait.go`: command requirements, generation-bound service usage and own-operation completion.
- `engine/clipboard.go`, `engine/internal/clipboard/restore_service.go`: token-authorized resend without a new commit.
- `engine/internal/content/file_cache.go`: private-cache ownership, quota reservation, pins, orphan reclamation, and host callback validation.
- `engine/internal/history/cleanup_service.go`, `engine/internal/history/retention.go`: unified age/count cleanup, tag exclusions, and capacity-driven record deletion.
- `app/service/internal/host/received_files.go`: service destination validation, custom file writing, and reference encoding/resolution.
- `engine/content.go`: separate access to Engine-owned file paths and opaque host references.
- `engine/internal/content/cache.go`: the shared directory-sync helper used by cache finalization and history imports.
- `internal/store/file_cache.go`: durable ownership and availability transitions.
