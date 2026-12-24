# Desktop UI migration progress

[Execution plan](plan.md) · [Production inventory](file-map.csv) · [Test inventory](test-map.csv)

Use this file to pick up the work on another machine. The plan records the
baseline and dependencies. The architecture pages describe the current tree.
A case marked NOT_RUN still needs evidence for that endpoint.

## Next stage

13. Move the Devices workspace, review state and pairing controls.

## History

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
