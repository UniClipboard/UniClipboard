# 架构（活文档）

这里描述系统**现在**的样子：每页回答“它是什么、必须成立的不变量、代码在哪、规格在哪”。它是后来者的入口，也是代码与 agent 引用的唯一叙述性来源；“为什么这么定”只在 `docs/decisions/` 里，且不被引用。生命周期见 [docs/decisions/README.md](../decisions/README.md)。

## 索引

| Task | Architecture and specifications |
|---|---|
| `engine/api`, dependencies, `bindings/mobile` | [Overview](overview.md) · [HarmonyOS](overview.md#native-harmonyos-client) · [Mobile processes](overview.md#mobile-clients-and-in-process-engine) · [iOS extensions](../contracts/ios-extensions-contract.md) |
| `CommitContent`, history and Actions | [Pipeline](pipeline.md) · [History cleanup and storage budgets](../contracts/history-contract.md#unified-cleanup-and-storage-budgets) |
| Duplicate copies, missed receives and disconnects | [macOS and Windows clipboard monitoring and polling](headless.md#native-clipboard-observation) · [Mobile subscription overflow, snapshot retries and clipboard ownership](overview.md#host-subscription-and-clipboard-ownership) · [Receive failure diagnostics](pipeline.md#receive-boundaries-and-diagnostics) |
| Pairing and discovery | [Code lifetime, single use, trust, `introduce`, candidate limits and peer addresses](identity-and-trust.md#现状) |
| Paired device offline | [Refresh connection status](identity-and-trust.md#device-connection-refresh) · [Automatic reconnect](identity-and-trust.md#automatic-peer-reconnection) · [LAN Direct](pipeline.md#lan-direct) |
| `unicd`, `unic-helper`, Quick Panel | [Headless service and CLI](headless.md) · [Desktop processes and workspace](desktop-runtime.md) · [Split view, sidebar and single-page breakpoints in DIP](overview.md#desktop-layout-demo) · [Quick Panel](../contracts/desktop-quick-panel-contract.md) |
| External Go sync instances, `Setup required`, immediate start and stop | [Configuration and activation](../contracts/desktop-devices-plugins-contract.md#external-sync-instances) · [Local service API](../contracts/local-service-plugins-contract.md#marketplace-and-installation-lifecycle) |
| `logs/engine`, OTLP, PostHog | [Observability](observability.md) · [Logs and switches](../contracts/observability-contract.md) · [Events and traces](../contracts/observability-signals-contract.md) · [Span attributes, root sampling and OTLP export](../contracts/observability-signals-contract.md#133-attributes-sampling-bounds-and-lifecycle) · [Trace workers, span batches and queues](observability.md#distributed-pipeline-and-mobile-traces) |
| Export or share diagnostics | [Offline CLI `unic dev logs export`](headless.md#offline-cli-operations) · [Local ZIP, service hang detection and snapshot rate limits](observability.md#offline-log-archive) · [Share report](observability.md#desktop-support-reports) |
| Clipboard and network failures | [Desktop capture](observability.md#desktop-clipboard-capture) · [Desktop writes](observability.md#desktop-clipboard-writes) · [Mobile diagnostics](observability.md#mobile-diagnostics) · [Transport logs](observability.md#engine-and-transport-logs) |
| Missing or slow PR checks | [Triggers and timing targets](releases.md#pr-check-trigger-boundaries) · [Ledger for every ten merges](releases.md#ten-merged-prs) · [Full and formal check failures and recovery](releases.md#full-check-concurrency-and-recovery) |
| PR checks, GitHub Release, TestFlight | [Builds and checks](releases.md) · [Versioning and release workflows](../contracts/release-contract.md) · [CLI candidates, macOS signatures and source run IDs](releases.md#accepted-cli-acquisition) · [Desktop attachments and checksums](../contracts/release-desktop-contract.md#attachments-and-publication) · [Mobile candidates](../contracts/release-mobile-contract.md) |
| Testing and performance | [E2E responsibilities](e2e.md) · [Real machines](real-machine-testing.md) · [Desktop resource benchmarks](desktop-benchmark.md) · [Mobile startup, memory and interactions](mobile-benchmark.md) |
| Resident memory and startup cost | [macOS daemon idle and transfer memory limits](desktop-benchmark.md#macos-unicd-memory-gate) · [Cold start with 10,000 items](desktop-benchmark.md#cold-start-with-10000-history-entries) · [Foreground startup metrics](observability.md#foreground-startup-performance) |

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
