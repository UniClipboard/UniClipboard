# Desktop UI migration progress

[Execution plan](plan.md) · [Production inventory](file-map.csv) · [Test inventory](test-map.csv)

Use this file to pick up the work on another machine. The plan records the
baseline and dependencies. The architecture pages describe the current tree.
A case marked NOT_RUN still needs evidence for that endpoint.

## Next stage

19. Enforce the final boundaries and replay the integrated release checks.

## History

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
