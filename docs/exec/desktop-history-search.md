# Desktop history search separation

## Stage 0. Reference behavior

The reference checkout was clean at `e72922b3f3069117916369810faae00d941d1a3b`.
The host ran macOS 27 on arm64 with Go 1.27.4. The [Desktop runner](../../app/desktop/e2e/README.md)
froze each source tree, enabled the race detector and used private profiles.
Run each selector from the repository root with `make desktop-e2e CASE=<selector>`.
Use a short temporary path on macOS. Run native cases only in an available
desktop session with the suite's isolated directory clipboard.

The main window and Quick Panel both reached `liveState.loadHistory`.
That method admitted a single read, tested the service revision, traversed
history, projected rows, loaded unrelated metadata and updated the view.
Initial panel results could appear before metadata. The main window
waited for metadata. Preserve this ordering during the extraction.
The [search contract](../contracts/history-search-contract.md) defines the
predicate, selection, paging, resource and privacy requirements.

The [Desktop builder](../../app/desktop/build/main.go) uses `unic_split` for
the launcher. Helper also uses `unic_client,mygo_nowebview,mygo_noinspector`.
Native acceptance adds `desktop_e2e`. The shared query code has no OS build
constraint. macOS image backing and original image handling, other platforms'
original image handling, and native panel focus, placement and paste in
`internal/quickpanel` stay outside the query workflow. The software driver
uses production bindings on the test thread. Only the native driver opens
the product window for search and copy.

| Claim and forbidden effect | Driver and endpoint | Desktop selector | Reference |
|---|---|---|---|
| Literal terms, phrases, filters and misses. No duplicate result read | Production editors against one real service | REUSE `search-contract` | Both editors passed all 13 edits and the ordered ID assertions |
| Reconcile a changed query and restart. No obsolete selection or unbounded paging | Software list, isolated service and controlled event stream | REUSE `incremental-browsing` | Passed, including recovery after a dropped event and preview contention |
| A service change wakes each idle view. No heartbeat | Software views with a real service | REUSE `event-wakeup` | Passed for both views |
| Replacing a blocked search must complete without a third edit. No overlap or extra read on resize | Hold the second real response through cancellation. Advance only the software renderer after release | EXTEND `event-wakeup` | Observe through the new selection, two resizes and two more seconds of UI time |
| Keep resident Helper, launcher, demo and renderer dependencies separate | Built Desktop pair and demo | REUSE `production-boundary` | Passed |
| Verify the visible list, copied bytes and clearing the filter | Native main window and directory clipboard | REUSE `history-search-copy` | Passed with seven screenshots and a recording |
| Run Desktop search without linking mygo. No service access from an inert result view | Application process and separate software view | EXTEND `search-contract` and `production-boundary` | The original process links desktopui even when it never opens a window |

The process receipt recorded 13 result reads per editor, zero additional
candidate reads after warmup and zero unsolicited panel count reads.
The median time until the fixture observed the requested page was 43 ms
in the main window (20–44 ms) and 42 ms in the panel (21–44 ms). The
driver checks every 20 ms and settles the panel edit explicitly. These
values include polling delay and exclude native paint and panel debounce.

The extended wakeup case ran against unchanged product code. It observed
the first row selected at 50 ms and the requested replacement selected
40 ms after release. It counted three result reads (open, cancelled,
replacement), three status reads, three revision probes, three candidate
reads, one count read and two content reads. Ancillary reads can complete
at different times. Only the result count, order and selection determine
acceptance here. The driver allows 15 seconds per observation.

Keep the native workload and process observations separate. Use
`./bench compare desktop.interaction,desktop.startup --base "$BASE" --json`
with the full reference SHA above for the standard paired comparison.
The workload measures browsing and populated startup. Use the editor
receipt for query count and result order. Inspect the executed selectors,
snapshot hashes, cleanup and first failure in the runner's report.

The single-round reference run completed `desktop.interaction`.
`desktop.startup` rejected the `gui-requested` milestone. The
[benchmark](../../tools/bench/internal/scenarios/startup.go) expects
`service-ready` before `gui-requested`. The [Helper](../../app/desktop/internal/helper/roles.go)
starts service acquisition asynchronously and requests the window immediately.
That ordering is unconstrained. The receipt lacks individual event timestamps
and process IDs to distinguish the two possible checks that failed.
The run gives no valid startup latency. Use `startup-lifecycle` for the
independent process ownership check. Keep the original startup timing
markers in place during the extraction.

## Stage 1. Main-window first page

The [history session](../../app/desktop/internal/desktopapp/history/session.go)
accepts a query and the previous selection. It issues one result read for
each settled edit. The serial owner discards obsolete completions, starts
the last queued edit and resolves any activation received during the read.
The [binding](../../app/desktop/internal/desktopui/internal/history/live_history.go) applies
the accepted page. It retains the existing metadata barrier, detail cache,
scroll actions and startup observation points.

The Quick Panel still delivers its initial page before metadata. During
debounce it suspends polling. The first implementation left an old
completion queued there. The owner could not release the read slot.
The panel now invalidates the old edit and drains queued work when the new
edit settles. Selection, superseded requests and deadline replacement
each passed five consecutive race-enabled runs after this correction.

The macOS arm64 run passed all ten selectors. The six reference cases were
`search-contract`, `event-wakeup`, `incremental-browsing`, `production-boundary`,
`history-search-copy` and `startup-lifecycle`. The additional cases were
`token-search`, `search-disclosure`, `quick-panel` and `data-binding`.
Every report recorded a stable source snapshot and successful cleanup.

| Observation | Reference | Stage 1 |
|---|---|---|
| Main window and Quick Panel, 13 settled edits each | 13 reads each | 13 reads each |
| Additional candidate reads after warmup | 0 | 0 |
| Open, blocked read and replacement | 3 reads | 3 reads |
| Observed main-window median and range | 43 ms (20–44 ms) | 43 ms (42–45 ms) |
| Observed panel median and range | 42 ms (21–44 ms) | 44 ms (20–65 ms) |
| Standalone application and disconnected list | No standalone workflow | 13 pages matched at both widths |
| Standalone owner with three rapid submissions | No standalone workflow | Two reads and one published result |

The [process driver](../../app/desktop/e2e/historydriver/main.go) uses the
same private service as the editors. It checks late activation and rejects a
completed read after invalidation. A separate software list renders the
results at widths of 960 and 720 without a service client. The native copy
case uses a different fixture and the directory clipboard. The editor
timings above include fixture polling. Use them only to identify gross
delays during replay.

The next stage owns background refresh, cursor reconciliation, suggestions,
counts, independent panel browsing and metadata scheduling. The current
service still owns search semantics and the index. No local API, persisted
state, command or role protocol changed.

## Stage 2. Independent browsing

Start from a clean `636c82b5947f62e246be08b8ed31f80a0e59a8b9`.
Use the same macOS lab, isolated profile, race build and root command as
stage 0. The Desktop runner freezes the source and records checksums,
cleanup and the first failure in `.build/desktop-e2e/<run-id>/index.html`.
The process driver gets at most 45 seconds. Each software wakeup observation
gets 15 seconds within the two-minute scenario. Record only request counts
and outcomes in the public receipt.

| Action and forbidden effect | Owner, roles and input | Desktop selector | Starting observation | Candidate evidence |
|---|---|---|---|---|
| Hold the device candidate response after a real search. Preserve the different first-page error paths | Software main window and panel, controlled transport to one private service | EXTEND `event-wakeup` | A fault injected before the refactor reproduced both paths | PASS. Both made one search and one candidate read. The main window had zero rows and a read error. The panel kept two rows without a read error |
| Submit a history row and save a color change. No unrelated probes through completion and resize | Production event stream and two software views | EXTEND `event-wakeup` | The reference used one shared dirty flag | PASS. One new result read and zero unrelated requests for a new record. Zero history, tag or result reads for a color change |
| Navigate separate results. Close the panel with its response queued. No cross-window selection or late publication after reopen | Standalone application driver, same service as the editors | EXTEND `search-contract` | Both editors and one headless session passed | PASS. Four reads, three current results. The main selection survived panel closure and service recovery |
| Traverse both directions. No duplicate page, lost anchor, stale cursor or lost retained selection after a dropped event or restart | Production scrolling and private service | REUSE `incremental-browsing` | Passed | PASS. All 621 records, a 500-row limit plus one retained selection, reverse paging, 60 insertions, a dropped event and a service restart |
| Remove selected results. No activation of a stale or unrelated row | Main window and panel | REUSE `history-delete-selection` and `quick-panel` | Both passed | PASS. Both selectors retained their existing selection and activation rules |
| Keep service access out of the model and UI dependencies out of browsing and event routing | Production build tags and transitive Go imports | EXTEND `production-boundary` | Stage 1 checked the history package and driver | PASS. The launcher and Helper use separate dependencies. Both application packages and the process driver exclude UI libraries |

The [search replay](../../app/desktop/internal/desktopui/acceptance_history_replay_test.go)
records the ordered IDs and active selection after 13 input changes and
three filter removals. Each input used one result read in each editor.
The application driver read 16 pages. The disconnected list rendered
all 16. A burst of three edits produced two reads and one published
page. A settled panel revision check made zero result requests.

The first build failed because the binding omitted a required type in a
struct literal. The first running replay omitted filter removals. That
made two adjacent searches identical and the session coalesced them.
The corrected replay includes those transitions. It exposed a second
issue. The panel treated an unchanged metadata refresh as a new page.
The binding now keeps page delivery separate from label updates. The
scenario checks both result publication and actual request counts.

The full race run then exposed three fixture setup paths that still
waited for a second result page. They now wait for the first page and
the device catalogue. Their interaction checks and timeouts are unchanged.

The main window and standalone panel used separate native windows on
macOS arm64. The `history-search-copy` and `standalone-quick-panel-native`
selectors verified mixed-script matching and exact bytes in a private
directory clipboard. The `idle-event-wakeup` selector verified native
delivery without user input. Linux amd64 and Windows amd64 received
static dependency checks only. No physical paste or system clipboard
behavior was assessed.

At the end of stage 2, detail reads, previews, edits and delivery decisions remained in their
existing bindings. The panel still uses its editor and preview state.
It opens its own history session without constructing a main window.

## Stage 3. History content and edits

Run each selector with `make desktop-e2e CASE=<id>`. The existing txtar
scenarios drive a private service and directory clipboard. The process
driver receives fixture criteria on stdin. The software views use the
production scheduler. Keep the first failure, the source manifest, the
cleanup receipt and the report checksums together.

| Failure to exclude | Existing scenario and driver | Plan |
|---|---|---|
| An obsolete completion publishes content or a metadata edit opens it again | `search-contract`, independent process and software views | EXTEND the serial owner replay. Hold a completion, cancel it, accept the replacement and check exact content reads within the driver deadline. |
| A late or cancelled read frees a slot early, leaks a response or replaces selection | `image-previews`, `incremental-browsing`, software views and recorded service requests | REUSE the four-read bound, selected priority, 429 recovery, stream, image budget and disposal checks. |
| An annotation changes copy content, or a tag edit evicts valid content | `history-link-preview`, `history-smart-previews`, `data-binding`, service and software views | REUSE source, preview and read-count checks. |
| A write repeats, edits another item or resurrects a deleted target | `history-favorites`, `history-delete-selection`, `tag-editor`, `tag-manager`, `quick-panel`, native favorites and software views | REUSE the existing action, selection and activation checks. |
| The application requires a renderer or the resident role links a window | `production-boundary`, production dependency graphs | EXTEND the import check to cover the content path. |

A passing software case cannot certify GPU upload or physical paste.
Keep those observations separate from the serial owner replay.

The clean stage 2 reference timed out on a Quick Panel JPEG file in
`image-previews`. A diagnostic replay let pending updates settle before
the fixture wrote the selection fields directly. It reproduced the stall
on an animated WebP file. The target was cached with zero readers, while
the view still selected the previous ID. The driver now invokes the same
row selection and wake as keyboard navigation. It checks the original
tier before the existing dimensions and pixels. Deadlines are unchanged.

The first `search-contract` replay tried to start a detail read on the
disconnected list. The detail owner now skips admission without a client.
The replay delivered 16 pages to the disconnected view. The separate
selection and annotation probe opened content twice, including the
superseded selection. The metadata edit needed no additional body.
The action menu fixture now initializes its history session before input.

The first `history-favorites` run and the clean reference both retained
the tag dialog for the entire 20-second dismissal check. A reference trace
recorded Done, a closed request and only one exit frame. The sheet now
finishes both animations at the BoardUI deadline if frames stop. Reopening
or disposal cancels that deadline. Native favorite removal passed with
the original timeout. `history-search-copy`, `image-previews`,
`history-link-preview` and `history-smart-previews` passed in the same
replay. The isolated clipboard does not establish physical paste.

## Stage 4. Settings and devices

Use the same private Desktop runner and existing txtar scenarios.
Extend `settings-shortcuts` at the service boundary. Start two writers
from one revision. Reject a concurrent edit before another PUT. Hold the
first response, cause a real 409 and reject the late result. Inject a
saved-but-unapplied response after a real successful PUT. Check the
returned revision and restart notice before the next write. No operation
can retry a PUT or overwrite a newer observation. Use the scenario's
three-minute deadline.

Reuse `settings-backup` for a revision-bound restore, `data-binding` for
tag and peer refresh, and `pairing-inline-approval` for explicit approval
and reviewed identity. No scenario may grant OS permission or export a
ticket to a report. Keep failure logs, source identity and cleanup receipts.

### Stage 4 verification

The first race run failed when the panel received a second stack mode
toggle before the first reply. The settings session now retains the latest
choice separately from the immutable request. The existing rapid-toggle
check passed with the race detector. The private service recorded exactly
two PUTs for two opposite clicks, with the final mode and revision matching
the panel. A superseded or rejected response cannot submit another edit.

The first grouped run timed out during remote ticket export in
`peer-device-info` and before pending approval in `data-binding`. Neither
failure recorded the transport outcome. The clean stage 2 comparison
passed both cases. The scenarios now distinguish a refused Desktop action,
a failed pairing request and a missing pending state. The ticket diagnostic
records only the error code and type. The focused run passed without
changing the original deadlines. It verified that stale generation,
revision and fingerprint values cannot authorize the pending peer.
A fresh run passed both cases again, including the inline approval and
reconnect scenarios. The initial timeouts remain unexplained.

## Stage 8 — independent roles

A startup change can open a second process, close a borrowed service, or leave a
registration active. A late reply can replace a newer setup choice or unblock an
unconfirmed install. A role can accidentally pull the window toolkit into a
decision package or the service client into the renderer. Cue can hide a newer
slot. Stack can paste twice or lose the active target.

Use the installed launcher and Helper build tags in `production-boundary`.
Check the transitive graph in both directions. Keep existing process, native
setup, software view, shortcut, update, notification and coordinator checks.
Run the native cases with private profiles and the isolated clipboard. Record
real target paste separately. A simulated target cannot prove focus delivery.

### Stage 8 verification

The macOS run covered first launch, partial migration, later migration,
independent windows, lightweight shutdown and standalone Quick Panel.
The first run exposed two errors in the test environment.

- The directory clipboard assigned a new file list generation at write time.
  The adapter fixture hid it. The fixture now exposes that generation.
  The replay restored the original file and blocked a replacement during
  target activation.
- The short Cue ended 124 ms before the service started the background
  interval. The scenario now waits for the first active resident sample
  before launching Cue. The replay recorded Cue and Stack separately.

Both fixture failures also occurred on the stage 2 revision. A later
process run completed update deferral and duplicate confirmation with a
simulated installer. A subsequent GUI restart failed to resolve the peer
executable. Normal shutdown passed 150 cycles. Forcing the owner to exit
between the operating system's PID and path lookups reproduced the failure
in all eight cycles. Reconnecting once for the read-only probe detected
the closed owner in all eight cycles. Each cycle sent one close command.

The installed dependency checks passed on macOS. The launcher and Helper
also built for Windows and Linux. Windows ran the headless role checks.
The notification fixture uses the operating system's temporary directory
so its socket also works on Windows. Native Windows and Linux windows,
real cross-application insertion and real software installation remain
outside this run.
