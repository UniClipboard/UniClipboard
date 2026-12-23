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
