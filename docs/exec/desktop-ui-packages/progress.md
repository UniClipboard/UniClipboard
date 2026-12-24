# Desktop UI migration progress

[Execution plan](plan.md) · [Production inventory](file-map.csv) · [Test inventory](test-map.csv)

Use this file to pick up the work on another machine. The plan records the
baseline and dependencies. The architecture pages describe the current tree.
A case marked NOT_RUN still needs evidence for that endpoint.

## Next stage

11. Move Audit and its page-local checks. Keep cross-page checks in the shell.

## History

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
