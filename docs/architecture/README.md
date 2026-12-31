# 架构（活文档）

这里描述系统**现在**的样子：每页回答“它是什么、必须成立的不变量、代码在哪、规格在哪”。它是后来者的入口，也是代码与 agent 引用的唯一叙述性来源；“为什么这么定”只在 `docs/decisions/` 里，且不被引用。生命周期见 [docs/decisions/README.md](../decisions/README.md)。

## 页面格式

每页（本文件除外）以 front matter 开头，由 `go run ./tools/docscheck` 校验：

```markdown
---
paths:
  - engine/pipeline.go
  - internal/store
---
# 标题

一句话定位。

## 现状
当前实现的行为，按事实写，不写计划。

## 不变量
违反就是 bug 的规则，每条一行。

## 代码地图
包/文件 → 职责。

## 规格与背景
- 契约：[xxx-contract](../contracts/xxx-contract.md)

## 缺口
已知未做的部分（没有就写“无”）。
```

## Verification

Update the affected architecture pages when behavior changes. Review each page
against the source under its `paths`. Add one trailer per reviewed page at the
end of the PR description, after a blank line:

```text
Docs-Verified: docs/architecture/overview.md
```

Add a trailer for a review with no page edits as well. Put the same trailer
block at the end of the PR branch tip's commit message, after a blank line.
The PR check validates the page names and tip trailers, then compares the PR
head and merge preview under each reviewed page and its tracked paths. Update
the branch and review those paths again if they differ.

Before merging, confirm that the repository docs check used
a merge preview of the PR head and the current target branch. If the target
branch has advanced, verify the affected pages against the new tree and wait
for the updated check.

The repository docs check also runs on merge queue candidates. To enforce this
check at merge time, require a merge queue and the repository docs status check
in the target branch rules. Without an enforced rule, a passing PR check can
describe an older target tree, and the docs check can fail after the merge.

For a two-parent merge, the main-branch check can use the branch tip's trailers
when each reviewed page and its tracked paths match the merge commit. For a
squash merge, copy the trailer block to the end of the squash commit message.
Keep `Docs-Verified` and `Co-authored-by` lines in one final block. A blank
line between them makes Git ignore the earlier block. Before merging, save
the proposed message to a file and run `git interpret-trailers --parse < message.txt`.
Check that the output includes every reviewed page.

When rebasing, keep each trailer on the commit that contains the reviewed page
and source state.

If a merge leaves a page without valid verification, review the page against
the merged source and record a fresh trailer in a follow-up PR.

`go run ./tools/docscheck` compares tracked paths with the newest commit on
the first-parent history that records the page's verification. Older pages keep their
pre-migration baseline until their first trailer. Run the check in a checkout
with full history.

## 索引

- [overview](overview.md)：仓库布局、应用与核心的依赖边界、模块和 CI 现状。
- [pipeline](pipeline.md)：处理流水线、提交/同步/应用、本机历史、Action。
- [identity-and-trust](identity-and-trust.md)：设备身份、握手、配对码/票据、信任与按后端关联、设备介绍。

- [Native HarmonyOS](overview.md#native-harmonyos-client) covers the ArkUI host, foreground clipboard grants and the in-process Go bridge.
- [desktop-runtime](desktop-runtime.md): CLI configuration, restore sends, managed storage, and user-owned received files.
- [observability](observability.md): bounded local logs, dynamic levels, optional OTLP logs/metrics, and nonvisual acceptance limits.

- [Headless service and desktop integration](headless.md): independent distributions, CLI command requirements and temporary service leases, temporary transfer, process ownership and adapter sessions.
- [Desktop resource benchmark](desktop-benchmark.md): Win/Mac dual-track (`production` vs `interactive`) resource measurement, OS-native memory/attribution semantics, Parallels VM orchestration and regression checks.
- [E2E responsibilities](e2e.md) and focused acceptance samples.
- [Real end-to-end testing](real-machine-testing.md): lab inventories, multi-host CLI workers, native iOS simulators, timing, and evidence.
- [Product builds and CLI releases](releases.md): product identities, immutable npm packages, alpha/stable channels and exact-build promotion.
