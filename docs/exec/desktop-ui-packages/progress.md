# Desktop UI migration progress

[Execution plan](plan.md) · [Production inventory](file-map.csv) · [Test inventory](test-map.csv)

Use this file to pick up the work on another machine. The plan records the
baseline and dependencies. The architecture pages describe the current tree.
A case marked NOT_RUN still needs evidence for that endpoint.

## Next stage

10. Check nested-package discovery and capture the acceptance baseline.

## History

- Stages 0–9 ended at `06fe62c0ebfc030e820ff22c1b0a459a6fec21ad`.
  The worktree was clean. The main-window and panel applications already have
  separate sessions. The root UI directory contained 90 production files and
  121 test files across build tags. The plan and both maps cover that tree.
