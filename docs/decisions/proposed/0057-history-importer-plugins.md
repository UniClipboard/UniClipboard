# 0057 · History importer plugins, starting with Maccy

- Status: accepted; implementation in progress.
- Date: 2026-12-09.
- Request: [Issue #578](https://github.com/UniClipboard/UniClipboard/issues/578). The maintainer approved the importer capability and selected the official `unic-plugin-importer` repository on 2026-12-09.
- Target living documents: [pipeline](../../architecture/pipeline.md), [desktop runtime](../../architecture/desktop-runtime.md), [plugin contract](../../contracts/plugin-contract.md), [history contract](../../contracts/history-contract.md), and [local service contract](../../contracts/local-service-contract.md).

## Context

Issue #578 asks to move Maccy history into UniClipboard. It does not specify an export format, an online import, or a UI flow. Maccy 2.x stores `HistoryItem` and related `HistoryItemContent` models in a SwiftData store. Its [storage code](https://github.com/p0deje/Maccy/blob/4f63376667ef8f104f3e211d615551b1983df0ef/Maccy/Storage.swift) uses `Maccy/Storage.sqlite` under the application support directory. Maccy [2.0 changed from Core Data to SwiftData](https://github.com/p0deje/Maccy/releases/tag/2.0.0). A [Maccy import/export request](https://github.com/p0deje/Maccy/issues/1336) remains open, so there is no confirmed export contract on which this design can depend.

UniClipboard already has an offline `Engine.ImportHistory` path. It retains source times and tags, owns imported bytes, records a durable `(Source, RecordID)` mapping, and does not process, synchronize, or apply imported content to the system clipboard. The existing v1 migration demonstrates target locking, per-record commits, retry, and reopen verification. The plugin SDK has no importer capability. Its `processor` and `action` capabilities operate on live or existing UniClipboard content and do not carry an archive record with its original metadata. Calling either one an importer would change its behavior and violate the history import contract.

## Decision

### 1. Add one source-facing capability

Add `history_importer` as an explicit Go plugin capability. Reuse the existing installed artifact identity, digest verification, handshake, and binary framing. Add an importer-specific stream purpose and authorize it only for the active import operation. An importer is launched only after the user selects that installed importer. It does not join `plugins.order`, receive clipboard events, or start with the ordinary Engine. Its instance must not enter `Options.Plugins`: the current `Engine.New` starts supplied plugins even in `MigrationMode`. An absent importer causes no source scan or plugin process at startup. The first importer targets macOS Maccy 2.x in the official, independently distributed `unic-plugin-importer` repository.

The importer exposes a small operation-local interface:

1. `Open(source selection, private work directory)` validates a source, creates a consistent read-only snapshot, and returns an opaque session handle plus a preview of supported, unsupported, and missing records. The preview contains counts and byte totals, not clipboard bodies or file paths. The host calculates destination-policy impact separately.
2. `Read(session)` streams one source record at a time. A record contains a source record ID stable while that source item exists, original times, supported tags, optional source application metadata, and bounded MIME parts. Body bytes use the importer-specific binary stream. The importer has no interface to call `ImportHistory` or write the target store.
3. `Close(session)` closes the source. The host removes the entire private work directory after normal completion, cancellation, or process exit, and reaps stale directories after a host crash. A retry opens a new snapshot and relies on the target's durable import mapping.

The importer owns source-specific schema checks and content conversion. The host owns source selection and confirmation, installed-plugin authorization, target lifecycle and lock, import progress, destination policy, calls to `Engine.ImportHistory`, and reopen verification. It never gives the importer a target database path or an Engine history-writing handle. This is an interface boundary, not an OS sandbox: an external Go executable is trusted local code under the current plugin contract. Distribution and user consent must reflect that trust level.

Use the existing plugin API version with capability-gated methods. An older host rejects the unknown capability; existing plugins need no new methods. The exact manifest, RPC DTOs, error codes, and local-service operations belong in the public contracts after this draft is approved. Do not create a second database writer or a second migration ledger.

### 2. Keep the import offline and resumable

The Desktop entry point is **Settings → Storage → Import history**, next to the existing **Migrate from v1** entry. The CLI uses the same host coordinator. Both can present Maccy as a source when its importer is installed. Source detection runs only after the user opens import. The user selects or confirms the Maccy store and reviews the preview before any target write. First-run setup can call the same coordinator; it does not redefine the existing v1 pending-migration state.

The host stops its owned runtime, rejects an independently owned runtime that still holds the target, and opens the destination with `MigrationMode=true` under the existing exclusive lock. It records each import through `ImportHistory`. It closes the Engine, reopens the destination, and verifies imported IDs and content through public history APIs before reporting `complete`. `partial` means at least one source record could not be imported or verified. `cancelled` and `failed` retain committed records for an explicit retry. Reimport never overwrites a target edit or revives a deleted target record.

The preview must also show the effect of the destination's age and count cleanup rules. Offline import skips cleanup, but ordinary startup can remove old records. For a new profile with no explicit history policy, follow the existing mobile migration precedent and persist a no-age-limit policy before import. For an explicit destination policy, require a choice: update that policy to retain the imported history, or keep it and show how many records ordinary startup may remove. Show any required increase in target capacity before confirmation. After acquiring the target lock, recalculate policy and capacity impact against the actual target state. If either changed from the preview, require a new confirmation. Persist the selected policy before importing. A successful import receipt reports records retained after normal reopen, not only rows inserted offline.

### 3. Give one-shot importers a task UI, not a runtime UI

The host renders the import flow. An importer supplies only its identity, supported source description, supported platform, and source data through the importer interface. It does not supply executable UI. The existing settings Schema is for persistent plugin configuration, not a selected source path or per-run import choices. Maccy needs no persistent plugin settings.

The marketplace gains an **Import and migration** category. Its Maccy card says **macOS only**. Before installation, its primary action is **Install**. After installation, its primary action is **Import history**. The installed-plugin detail shows **Installed · Run on demand** and the same import action, plus update and uninstall where available. It does not show an enable switch, running version, restart requirement, processing policy, sync policy, or the existing zero-config instruction that points to a history-item Action menu. An import in progress is shown as task progress in the import flow, not as a persistent plugin-running state. A host on an unsupported platform marks the importer unavailable instead of offering a failing install or import action.

The shared import flow has four steps: select or confirm the source; review counts, unsupported content, file-reference behavior, retention and capacity impact; confirm the temporary runtime pause and start the import; then show progress, cancellation, final counts, verification, and retry for partial results. Source paths and the choice to copy current referenced files are operation inputs. They are not saved as plugin settings. The Storage entry and plugin-detail action open this same flow. If no importer is installed, the Storage entry links to the importer category in the marketplace. Closing the flow never silently starts an import.

The current plugin-management UI assumes a long-running plugin: it derives **Running** or **Disabled** from `RunningVersion`, always offers an enable switch, and tells zero-config plugins to use the history-item Action menu. The new capability therefore needs explicit host UI branching and task progress from the import coordinator. Merely adding `history_importer` to a manifest would not make its UI usable.

### 4. Map Maccy records without inventing content

The Maccy adapter starts from valid parent `HistoryItem` records and follows their `contents` relationship. It never scans orphan `HistoryItemContent` rows as independent records. [Maccy issue #1496](https://github.com/p0deje/Maccy/issues/1496) documents orphan rows that could retain deleted sensitive content. An unknown SwiftData schema fails closed. The initial compatibility claim is limited to Maccy 2.x schemas for which Maccy-generated fixtures pass acceptance; 1.x and 0.x are separate format work.

| Maccy source | UniClipboard target |
| --- | --- |
| Store and item identity | Opaque `Source` and `RecordID`; never a path, mutable whole-database hash, or clipboard text. Use a verified persistent store identity or a host-generated binding retained by the target. A moved source without a verified identity requires explicit rebinding. A record ID must remain stable while its source item exists. |
| `firstCopiedAt`, `lastCopiedAt` | `CreatedAtMs`, `UpdatedAtMs`. |
| `pin` | Reserved local `favorite` tag. The shortcut key itself is not a UniClipboard history field. |
| Supported `HistoryItemContent.type` and `value` | Alternative text, HTML, and encoded-image representations of one history item. Preserve original image bytes when the Engine supports their MIME type. Identical duplicate MIME values may be folded; conflicting values make that record unsupported instead of silently losing a value. |
| `application` | Optional macOS source application identity when it passes the existing validation. Use `foreground` attribution for Maccy's captured bundle ID; do not invent a name or icon. |
| `title`, `numberOfCopies` | No direct target field. The title is a generated preview and can contain image OCR text; it is never substituted for missing content. |
| `public.file-url` | One or more external file references, not embedded bytes. Copy each readable current file only after the user confirms file import. Count missing, unsupported, oversized, and changed-since-preview references explicitly. Maccy cannot prove that current bytes match the original copy time. |

The adapter ignores transient pasteboard types. It never turns an unsupported representation into fabricated plain text. RTF-only and directory records require a verified conversion to a supported representation or an explicit `unsupported` result. Each skipped record counts toward `partial`. Maccy can replace an item with a new row when the user copies similar content again. A later import treats that new row as a new source record. It does not delete or overwrite the previously imported target record, and it does not deduplicate by content.

Before using the importer, harden offline `ImportHistory` to validate UTF-8 text and encoded PNG bytes, enforce cumulative target capacity, and preserve `ContentInput.SourceApplication`. The current implementation does not perform those checks or persist that metadata. Keep per-part and tag limits in the Engine. These are corrections to the existing offline path, not new Engine methods.

For a live Maccy store, create a consistent snapshot with SQLite's [online backup API](https://www.sqlite.org/backup.html) and read that snapshot for both preview and import. Copying only `Storage.sqlite` can omit recent [WAL](https://www.sqlite.org/wal.html) data. The snapshot copies the whole database, including orphan rows that the adapter will exclude. Check source size and free disk space before backup; apply a documented snapshot budget and fail explicitly when insufficient. Use a host-owned private work directory and remove it after process exit or crash recovery. Neither source data nor its location enters logs, events, analytics, errors, or receipts.

## Alternatives considered

- **Use `processor` or `action`: rejected.** Neither carries original source identity and timestamps or runs under the offline import contract.
- **Let a Maccy plugin write UniClipboard SQLite: rejected.** It duplicates Engine ownership and bypasses durable mappings, quotas, and history validation.
- **Make every importer a built-in CLI command: rejected as the extension model.** It repeats the v1 migration source code path for each product and makes third-party formats require a host release. A built-in Maccy adapter remains an acceptable first distribution if external-plugin trust or packaging is not ready; it must use the same source-facing interface.
- **Depend on a Maccy JSON/CSV export: deferred.** No stable official export contract was verified. A future export adapter can implement the same importer capability.

## Acceptance and implementation gates

Before implementation, record the failure modes: unknown schema; live WAL writes; source mutation between preview and import; a large orphan-filled database; duplicate records and conflicting MIME representations; a source row replaced after another copy; multiple, missing, or changed-since-preview file references; invalid UTF-8, PNG, or MIME; oversized records or exhausted cumulative capacity; broken source identity; interrupted stream; disk full; cancelled import; plugin crash; target lock conflict; target edits or deletions before retry; cleanup on normal reopen; and provenance loss. Do not silently report any of these as a complete import.

Build a minimum end-to-end path with a Maccy-generated text fixture, the real importer process, the production CLI or Desktop coordinator, a real target Engine, and a machine-readable receipt. Extend the same end-to-end path to HTML, images, pins, application identity, files, partial failures, retry, and cleanup policy. Use synthetic fixtures; do not read a developer's personal Maccy store. The artifact records the fixture and binary digests, supported schema identity, imported and skipped counts, verification outcome, and a replay command with fixture-relative placeholders. It contains no source content, personal file paths, or credentials. Native Desktop acceptance is separate from process acceptance.

The maintainer approved the public contract change and implementation on 2026-12-09. The living contracts take authority as the implementation lands.
