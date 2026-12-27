# Desktop UI migration progress

[Execution plan](plan.md) · [Production inventory](file-map.csv) · [Test inventory](test-map.csv)

Use this file to pick up the work on another machine. The plan records the
baseline and dependencies. The architecture pages describe the current tree.
A case marked NOT_RUN still needs evidence for that endpoint.

## Integrated replay

Stages 10 through 19 have landed locally. Resolve the tip with
`git log -1 --format=%H -- docs/exec/desktop-ui-packages/progress.md`.
For a clean checkout, run all three disjoint shards with
`make desktop-e2e SHARD=1/3`, `SHARD=2/3` and `SHARD=3/3`.
Use the same local DevLoop reservation and a separate directory board
for each run. Compare the union of case IDs with the isolated entries in
the generated [catalogue](../../../app/desktop/e2e/CASES.md). Check cleanup for every case.
Run the local LAN case only on a suitable link. Guest-only checks require
their own authorized lab. See [Desktop acceptance](../../../app/desktop/e2e/README.md)
and the [measurement guide](../../architecture/desktop-benchmark.md).

The integration of main `071d7d7a2` with `779f7d758` retains the two
window entries and all five page packages. The catalogue now has 102
isolated cases, one same-host LAN case and twelve guest-only cases.
The Settings editor checks a recorded copy sequence against a newly
opened panel using the same service. The panel suite checks dispatch,
navigation, keycaps and clipboard effects with a private fixture.
The first integrated boundary run found a MyGo import through
`desktophost/history.go`. Moving the dialog and browser callbacks to
the launcher removed that import from the Helper graph under both
production and acceptance tags.

Keep the macbook integration evidence under
`.artifacts/desktop-main-integration/779f7d758/`. Run the full DesignSpec
matrix in both window packages. Replay the dedicated interaction and
contrast shards with both race binaries. The [Quick Panel memory issue](https://github.com/UniClipboard/UniClipboard/issues/3600)
remains separate from this merge. Retain its original limits and report
the measured outcome independently of functional checks.

The figures below cover the earlier pre-commit checks. Keep the clean-tip replay
and the final measurements with their actual revision in the local evidence
directory `.artifacts/desktopui-packages/06fe62c0eb/run/s19/continuation/`.
The original maps describe the starting tree.

## History

- Plugin fixture follow-up. On clean `24e1a0b51` the three shards
  `20261225T184320Z-acbfaa3e`, `20261225T190143Z-3f4d9332` and
  `20261225T192415Z-0137018c` passed 30 of 32, 31 of 32 and 34 of 34
  cases. Both invitation workflows passed. The separate local pairing
  check passed in `20261225T194302Z-af39fb0c`. All 1,544 evidence
  digests and the four cleanup checks passed.

  The compact plugin detail missed the German install label. In a
  controlled replay on another Mac, both themes briefly showed German.
  Reading the fixture's fixed Chinese configuration then restored Chinese
  in both views. Supplying the requested locale through the existing
  configuration reader fixed the label. All 14 screenshots matched the
  original passing control. That comparison also showed that all four
  compact light and dark pairs were identical. Supplying the requested
  color mode at the service fixed the dark renders. The ten other PNGs
  did not change. Both installation buttons were visible and disabled
  at 600 by 480 with 150 percent zoom. The control, forced refresh and
  final diagnostic were `20261225T190346Z-eee9e3e3`,
  `20261225T190523Z-4d88a39d` and `20261225T191958Z-00a244a2`.
  The optional-provider, cancellation and shared-update checks remain.

  The search case recorded a 1,871 ms submission against a 1,000 ms
  budget. The service and history driver matched the earlier 267 ms run.
  The separate Mac passed in 443 ms. In a diagnostic, a 32-query batch
  held the History visibility read lock for 363 ms. A concurrent submission
  waited 361 ms for the exclusive lock. The original run has no lock trace.
  Preserve the publication barrier and the original limit. Setup again
  reached verification after the 90-second deadline. The trace showed
  1,505 imports before the verification count appeared. The exact cause
  of the two original delays remains unknown.

  The clean, focused replays on the same host kept the original limits.
  In `20261225T194446Z-033cee20` the same service and driver passed all
  23 search checks with a 261 ms write. In `20261225T194526Z-f1163bbb`
  verification appeared after 80.48 seconds. The service returned all
  1,505 entries. The first failures remain separate.

- Native click follow-up. The first isolated replay of `c9ecacb44`
  passed 95 of 98 cases. Shard 1 passed all 32 in
  `20261225T155216Z-9b9378f0`. Shard 2 passed 30 of 32 in
  `20261225T161436Z-d1c0202b`. Shard 3 passed 33 of 34 in
  `20261225T164256Z-24b2f982`. All 1,521 file checks and all
  three cleanup checks passed.

  The external workflow stopped at the same invitation button as the
  earlier inline approval run. Both trees showed the unavailable nearby
  state. The recordings show unfinished dialog layouts. Neither captured
  the original hit target. Two controls held the covered window at the
  first unavailable layout and the first layout with a measured button.
  In `20261225T173011Z-62f2f624` the button had no size. In
  `20261225T173332Z-42c8e243` its center at 510.04 DIP was below
  the scroll boundary at 501.30 DIP. Both presses hit the dialog. No
  invitation started. A single immediate recheck still saw the old
  frame. The native driver now checks the center against the scroll
  ancestors and approaches an unreachable control before pressing.
  A rebuilt button must still match the unique role, label and parent.
  A sliding sidebar row must retain its ID. Both controls then reached
  approval with a single click and the same three-second preparation
  budget. The product and pairing policy did not change.

  Setup timed out waiting for verification. The recording showed
  1,378 of 1,505 imports before the deadline. The later failure tree
  showed 62 records already verified. The clean replay in
  `20261225T171312Z-3534d0d0` took 32.50 seconds to reach verification
  and confirmed all 1,505 records through the service. In the native
  process case, Quick Panel lost focus after reopening window 3 and
  before the checkpoint returned. The recorder lost that window.
  The instrumented pre-split control dismissed on blur during its
  first opening, before the planned focus change. The unmodified
  `20261225T171806Z-cce2bc82` replay passed both copies, retained the
  panel process and recreated the GUI. The exact source of the earlier
  slowdown and focus loss remains unknown.

  The separate local network run `20261225T170430Z-f118f303` timed out
  before mutual discovery. A diagnostic run and the clean replay
  `20261225T172410Z-07fc1c32` both completed the 12 checks using the
  same service binary. The first run lacked per-endpoint observations.
  Its discovery timeout remains unexplained. No deadline changed.

- DesignSpec fixture follow-up. Before the fixture correction, the clean
  `b0ba3d87c` matrix passed 2,043 checks, but the 1× default German
  History and plugin market captures each showed Chinese controls in one
  theme. Both cells ran after the 30-second history refresh. Bringing
  that deadline forward in an isolated run replaced German with the
  service's Chinese configuration in all four cells across the two
  themes. Each matrix cell now opens a separate fixture with the requested
  service language. All four refresh checks then retained German, including
  the rendered navigation label. The first fresh-window comparison
  found five differences in the History list. Some captures showed
  incomplete previews. Layout and hover now share the same viewport
  readiness check. The production renderer, recovery interval, scene
  list and visual tolerances are unchanged.

  The same pre-correction revision passed 97 of 98 isolated cases on its
  first pass. The standalone Quick Panel disappeared during the refocus
  step in `20261225T112515Z-382af805`. macOS reported focus leaving the
  panel before the step, returning briefly and leaving again. The case
  retained four screenshots and no playable recording. The exact dismissal
  callback was not recorded. A separate trace saw one focus command on
  the same process and no blur before Copy. In the fresh first shard
  `20261225T133154Z-a7017e48` the panel passed with 48 recorded frames.
  This time the invitation picker did not advance. No pairing request
  had been sent. Keep both 31-of-32 attempts. The other shards passed
  32 and 34 cases, and the local network case passed separately. No
  focus or pairing policy changed.

- Integrated native checks. On `b6eff540e` the first shard
  (`20261225T071545Z-afdca150`) passed 30 of 32 cases. The toolbar
  and frame-preference failures also occurred on `cb16a495d` in
  `20261225T074217Z-e42a7d98`. The native check still expected 52 DIP.
  After correcting the check to 44 DIP, the 600-DIP light window showed
  a 0.58-DIP overlap between the search and close targets during entry.
  The 16 ms view clock first observed a 0.30-DIP gap. An isolated 8 ms
  clock reproduced the overlap (`20261225T085254Z-38fa9656`). The
  8-DIP slide exceeded the compact toolbar's 6-DIP gap. Commit
  `6c89008a0` limits the slide to half the gap. The diagnostic passed
  with 3.45 DIP of clearance at 8 ms. All eight unmodified-clock cases
  passed in `20261225T085806Z-54fba5e4`. In both native themes the
  close button stayed fixed and the settled gap was 6 DIP.

  In `20261225T075546Z-c0b3e315` the Appearance row held the same
  translated bounds for 351 ms. Its center at (40.42, 129) landed on
  Devices. Waiting for geometry alone timed out in both themes in
  `20261225T090732Z-460a3b88`. The unoccluded control completed all
  six entrances. Simulated occlusion in the isolated mygo diagnostic
  `20261225T105104Z-bb1a844b` held all six animations without requesting
  another frame. The first failure did not capture OS occlusion.
  The driver moves the app pointer toward a clipped row, then requires
  the same row to clear the rail before clicking its observed center.
  The original timeout, one click per selection and checks for saved
  preferences, GUI recreation and service continuity remain in place.

- Stage 19. The five pages now have separate packages and explicit actions.
  The main entry owns composition and routing. Quick Panel has its own
  entry. The shared binding accepts a browser. Layout and wake code cannot
  import window models. Root production files went from 90 to 20. The
  corresponding feature sources grew from 39,439 to 39,822 physical lines
  across tags, excluding DesignSpec, Update and test data. The change
  isolates state without claiming a size reduction.

  The old guard accepted a panel importing the browser and an opening
  importing the panel through an alias. The final rules rejected 14
  controlled violations. One diagnostic matched Engine before the
  local client. The dependency graph confirmed that path. A separate
  negative run (`20261225T040851Z-176e5858`) found that Devices imported
  the identity key store. The display functions and existing vectors now
  live in `internal/identity/fingerprint`. All four avatar screenshots
  matched. The QR decoder and approval checks passed.

  The History send and action menus now have a navigation check through
  actual controls. Two write-only flags were removed. The six controls in
  `20261225T040255Z-e2e5e234` and five checks in
  `20261225T041258Z-2e56a4df` passed on macOS arm64. The latter includes
  native inline approval. The panel rerun `20261225T055118Z-8db39545`
  covers the localized fixture, panel screenshots and menu controls.
  The three runs share some scenarios. A local summary helper shadowed
  Python's locale module after the last run. After renaming that helper,
  the same report passed both the manifest and all 67 file checks.

  The original 49 UI scenario IDs and all 111 catalogue entries remain.
  The launcher and probe lists retain every baseline name, with 245 and
  246 tests respectively. Race checks passed in 28 packages with tests.
  The preview check, reopen probe, 42 benchmark CLI checks and 53
  test-selection previews passed. The two offline path comparisons agreed
  with their local merge previews. The package plan's CSV inventory
  selects full coverage. Hosted CI was not run.

  The initial full DesignSpec run passed 2,043 subtests and exported 2,188
  frames. Of 1,320 shared frames, 48 Audit and 43 panel frames differed
  from stage 18. The panel fixture also applied the requested locale
  after projecting dates. Only four of 24 date checks matched the toolbar
  before the change. All 24 matched after seeding the service first.
  The panel rerun passed 200 subtests and captured 408 frames. The
  merge scene waits for its selected preview. A second macOS arm64 host
  passed all 2,043 DesignSpec subtests after the fixture change. All
  433 selected inputs matched. With identical demo times, locale and content
  readiness all 1,320 frames matched the original pre-split baseline.
  The ordinary frames and diagnostic overlays remain separate.

  A local Bash 3.2 wrapper initially expanded empty argument arrays before
  execution. Its exit status was unusable. The corrected run verified 15
  binary identities and 15 dependency inventories for macOS arm64,
  Windows amd64 and Linux amd64. Windows amd64 also compiled both
  program pairs and the demo on a separate host. All three nonvisual
  build and identity test packages passed there. Four relevant source
  hashes matched the macOS worktree. No Windows GUI was launched.

  The Audit benchmark now requires a selectable trace row under the named
  list. Its smoke run verified 41 visits and 164 scrolls. The startup
  reader now accounts for overlapping GUI and service startup and checks
  both dependencies of the initial history load. The first corrected
  smoke run was invalid because the clipboard counter changed.
  The next startup smoke run verified both branches and an unchanged counter.
  Smoke runs do not supersede the stage 17 performance findings.
  Windows and Linux window interactions and system input remain NOT_RUN.

- Stage 18. Main History owns its controls, selection, layout, shortcuts,
  delivery feedback, tags and dialogs. The main entry supplies the current
  browser and actions. Audit can inspect and resend the same record. Settings
  can clear history through its existing confirmation without changing routes.
  The macOS arm64 run `20261225T005636Z-73bf7696` passed 34 cases across
  14 process, 15 software and five native cases. The additional 13 controls
  passed in `20261225T012051Z-032068e7`. All 619 file checks passed on the
  same candidate tree. Strict lint first found two shadowed names in tests.
  Lint, race, reopen, all 53 ownership previews and the original test
  inventory then passed. Launcher and probe lists contain 245 and 246 tests.
  All 1,337 DesignSpec checks passed with 1,320 frames. All 192 History
  frames matched stage 17. The ordinary matrix differed on 48 Audit and
  33 panel frames. All 456 Audit and panel frames matched when both builds
  used identical demo times and waited for the same loaded preview.
  The completed stage 17 panel comparison (`run-4144467930`) flagged
  cold standby CPU (0.153% to 0.199%) and production memory growth per
  close (1,000,422 to 1,560,952 bytes). Seven latency metrics were
  unassessed. These process totals do not identify a single cause.
  Keep the original results and repeat on the integrated revision.
  Native Windows, Linux and system clipboard checks are NOT_RUN.

- Stage 17. The launcher and demo now open `desktopui/panel` directly.
  Each opening binds its own browser, write admission and wake owner.
  The panel needs neither a main workspace nor a tray. The full 11-case
  subset passed in `20261224T215446Z-bc8dd2cb`. The wider macOS arm64
  run `20261224T224510Z-ae9c817b` passed 32 of 33 cases, including five
  native cases with directory clipboards. The new merge assertion expected
  one search hit after the merged row had already been committed. Both
  the previous and the new screenshots show two. A full-title comparison
  in `20261224T230223Z-81d35217` also failed because the search excerpt
  starts 24 characters before the match. The final check compares the
  measured viewport IDs before and after reopening, the complete satellite
  text, the ordered queue and the two target handoffs. That case passed
  in `20261224T231305Z-943ddc6e`. Only the assertion file changed.
  Race checks, strict lint, the reopen probe, all 53 ownership previews
  and the original test inventory passed. The launcher and probe lists
  now contain 244 and 245 tests. Both packages together retained all
  1,337 DesignSpec subtests and 1,320 frames. The media fixture now sets
  the locale on the bound session and supplies already loaded rows.
  After aligning the old fixture's locale, demo times and detail readiness,
  all 264 affected frames matched. The ordinary matrix ran independently.
  The stage 16 desktop interaction comparison detected no regression.
  Interactive operation, original-ready and visible latencies were
  unassessed. Native Windows, Linux and system clipboard checks are NOT_RUN.

- Stage 16. Each opening now owns one browsing view and one wake owner.
  Search editing, row projection, preview lifetime and source labels use
  the same implementation. The main list preserves its scroll anchor.
  The panel keeps its cursor separate from the delayed preview.
  The original 15 cases passed in `20261224T201235Z-e187f730`.
  Both offline lists now replay the same accepted pages. The extended
  panel recovery case passed on the previous stage in
  `20261224T203643Z-9e47df76`. The first candidate used stale test field
  names in `20261224T203813Z-a88c78f1`. Once corrected, the recovery
  event called an absent workspace callback in `20261224T204031Z-5f78bce6`.
  The session now retires workspace visits only when registered. The
  panel retains its query, selection and one successful content read.
  The test framework stops the active service even on a subtest panic.
  Runs `20261224T204200Z-e6751ed2` and `20261224T210717Z-41460b91`
  passed. All 20 cases passed on macOS arm64 in
  `20261224T205458Z-03ccb79b`, with 277 verified files. The independent
  native panel used the directory clipboard. Race checks, 237 launcher
  and 238 probe tests, the reopen probe and 1,320 DesignSpec frames passed.
  Of these, 73 frames differed before synchronizing sample timestamps and
  preview readiness. All 216 Audit and panel frames matched with those
  inputs aligned. Native Windows and Linux remain NOT_RUN.

- Stage 15. Settings owns the section selection, drafts, About, shortcut
  recording, permission views, backup review, diagnostics and embedded Stack
  previews. The host supplies native actions. Passive shortcut reads and
  explicit guidance have independent admission and ignore replies from
  replaced callbacks. The shared writer still owns all settings submissions.
  The 18 baseline cases passed in `20261224T184405Z-67e398d4`. Extending the
  checks exposed two failures in `20261224T185234Z-31611c6a`. The original
  deep link changed the section without publishing its revision. The old
  notification read remained active. The relay fixture also typed during
  an outgoing animation before its field had focus. The diagnostic run
  `20261224T185649Z-27c86922` confirmed both causes. The deep link now
  publishes the retained selection and page together. The fixture finishes
  the animation and checks focus before typing. Both cases passed before
  the move in `20261224T185833Z-ace15aa1`.
  On macOS arm64 all 19 cases passed in `20261224T192517Z-5ef4579c` and
  `20261224T193950Z-b653d00c` with 246 verified files each. The latter also
  checked that host errors are never formatted and that accepted shortcut
  changes reach the Wayland host callback only on the active section.
  The 237 launcher and 238 probe tests preserve all baseline names.
  Race checks, 25 targeted checks, 52 ownership previews, 37 workflow
  checks, the benchmark CLI and 1,320 DesignSpec frames passed. All 576
  Settings frames matched stage 14. Two of ten additional screenshots
  differed in the generated temporary path. With the same isolated path
  all four Wayland frames matched. The macOS native run used a private
  profile. Native Windows and Linux remain NOT_RUN.

- Stage 14. Plugins now owns marketplace navigation, instance forms, built-in
  editors, pairing controls and image caches. The window keeps write
  admission. On `846e93ec3`, opening an installed instance changed the
  detail but left its retained sidebar row unselected. The page now uses
  the same selection signal for all entry points. The separate 445-frame
  comparison shows the selected-row corrections and animation timing
  differences. All 144 plugin DesignSpec frames matched the prior stage.
  In `20261224T182039Z-6cb75f2d`, 12 of 13 cases passed. The icon check
  expected an optional heading absent from its fixture and inspected an
  offscreen order row. It now locates the named detail and scrolls the
  full page before inspecting pixels. All 13 cases passed on macOS arm64
  in `20261224T183041Z-b8f087df`, with 171 verified checksums. Race
  checks, 236 launcher and 237 probe tests and 1,320 frames passed.
  The earlier startup comparison stopped at the baseline milestone
  check. It has no candidate result. Native Windows and Linux remain
  NOT_RUN.


- Stage 13. Devices now owns the roster, invitations, reviews, fingerprints,
  and channel controls. The window uses the session's pending count and
  shares one channel snapshot. A placeholder missed the QR frame's two
  1 DIP borders on the previous stage. Matching the outer heights keeps
  the sheet stable throughout the transition. An offline cleanup fixture
  also needed its demo client for nearby discovery.
  In `20261224T174629Z-2b4c43e5`, 12 of 13 cases passed. The remaining
  assertion looked for the selected row under a closing modal. On
  `8a5e3e2e5` the ID and detail were current immediately, but the row
  became accessible only after the exit animation. The scenario checks
  the approval and selected device first, then advances the software
  animation clock to check the row. All 13 passed on macOS arm64 in
  `20261224T175656Z-fd961013`, including native inline approval and
  external sync. The 197 evidence checksums, race checks, 235 launcher and
  236 probe tests, and 1,320 DesignSpec frames passed. All 96 Devices
  frames matched the preceding stage. No benchmark isolates approval
  latency. Native Windows and Linux remain NOT_RUN.

- Stage 12. Each opening starts one observer and combines its own deadlines.
  The shell retires a route before mounting its replacement. The owner of a
  destructive action captures its targets before showing the confirmation.
  The old window retained a delete dialog after external navigation in
  `20261224T160943Z-12817ae4`. The corrected scenario verifies two separate
  Escape presses and external navigation without a delete. All 13 selected
  cases passed in `20261224T164137Z-3affd2a4`. In the expanded run
  `20261224T165309Z-9ec1f126`, 16 passed and `peer-device-info` timed out
  waiting for a pending request. The first run did not record admission or
  the HTTP outcome. The previous stage passed alone and in the same group.
  With a request count and HTTP status check, the candidate passed all 17
  cases in `20261224T171746Z-f5850d31` and all six Devices baseline cases
  in `20261224T172516Z-20efa9f6`. The cause of the first timeout remains
  unknown. No product workaround, deadline change or automatic retry was
  introduced. Race checks, 235 launcher and 236 probe tests and 1,320
  DesignSpec frames passed. After aligning the sample dates and detail
  readiness, 216 Audit and Quick Panel frames matched the previous stage.
  These runs used macOS arm64. Native Windows and Linux remain NOT_RUN.

- Stage 11. The Audit page owns its layout, controls, filters, charts and
  dialogs. The main window routes the original history ID and export
  destination. The private service, software view and native idle cases
  passed on macOS arm64. Runs `20261224T135322Z-ee7fd5a4` and
  `20261224T154305Z-396fdb50` covered 7 and 13 cases. All 234 launcher
  and 235 probe tests remain. Each list gained an Audit case entry.
  Race checks and 1,320 DesignSpec frames passed. The original run showed
  timestamp and preview readiness differences. With identical sample
  timestamps and the first detail ready, all 216 Audit and Quick Panel
  frames matched. The additional comparison used local fixture overlays.
  The first race run exposed a test that called only the browser update.
  The same failure reproduced twice on `da5b1bc99`. Commit `1cb77da98`
  restored both panel polls without changing production or assertions.
  Windows and Linux native acceptance remain NOT_RUN.

- Stage 10. The baseline at `0dcb828b3` and the updated tree each passed
  `production-boundary`, `i18n`, `boardui-production-migration`,
  `audit-management`, `audit-perf-view`, `history-delivery-status`,
  `sidebar-navigation` and `quick-panel-screenshots` on macOS arm64.
  Runs `20261224T114228Z-faa24c6d` and `20261224T122107Z-d172f006`
  include process and software-view evidence. The launcher and probe lists
  contain 234 and 235 tests across the UI tree. The preview page check and
  52 ownership replays passed. Disposable sources failed on an unknown
  renderer, a page importing a peer, an indirect Engine dependency and a
  missing nested translation. The dependency inventory covers macOS arm64,
  Windows amd64 and Linux amd64. Native Windows and Linux are NOT_RUN.
  No product code or runtime workload changed in this stage.

- Stages 0–9 ended at `06fe62c0ebfc030e820ff22c1b0a459a6fec21ad`.
  The worktree was clean. The main-window and panel applications already have
  separate sessions. The root UI directory contained 90 production files and
  121 test files across build tags. The plan and both maps cover that tree.
