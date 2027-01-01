# 架构（活文档）

这里描述系统**现在**的样子：每页回答“它是什么、必须成立的不变量、代码在哪、规格在哪”。它是后来者的入口，也是代码与 agent 引用的唯一叙述性来源；“为什么这么定”只在 `docs/decisions/` 里，且不被引用。生命周期见 [docs/decisions/README.md](../decisions/README.md)。

## 索引

| 从任务出发 | 架构与对应规格 |
|---|---|
| `engine/api`、依赖边界、`bindings/mobile` | [总览](overview.md) · [HarmonyOS](overview.md#native-harmonyos-client) · [移动端进程](overview.md#mobile-clients-and-in-process-engine) · [iOS 扩展](../contracts/ios-extensions-contract.md) |
| `CommitContent`、历史、Action | [流水线](pipeline.md) · [历史清理与存储预算](../contracts/history-contract.md#unified-cleanup-and-storage-budgets) |
| 排查重复复制、漏收和断线 | [macOS 与 Windows 剪贴板监听和轮询](headless.md#native-clipboard-observation) · [移动端订阅溢出、快照重试与剪贴板归属](overview.md#host-subscription-and-clipboard-ownership) · [接收失败的诊断依据](pipeline.md#receive-boundaries-and-diagnostics) |
| 配对与设备发现 | [配对码有效期、一次性使用与信任状态，设备介绍 `introduce`、候选配额与 peer 地址](identity-and-trust.md#现状) |
| 已配对的设备不在线 | [连接状态刷新](identity-and-trust.md#device-connection-refresh) · [自动重连](identity-and-trust.md#automatic-peer-reconnection) · [局域网直连](pipeline.md#lan-direct) |
| `unicd`、`unic-helper`、Quick Panel | [无头服务与 CLI](headless.md) · [桌面进程和工作区](desktop-runtime.md) · [桌面分栏布局、侧栏与单页断点（DIP）](overview.md#desktop-layout-demo) · [快捷面板](../contracts/desktop-quick-panel-contract.md) |
| 桌面外部 Go 同步实例、`Setup required`、即时启停 | [实例设置与激活](../contracts/desktop-devices-plugins-contract.md#external-sync-instances) · [本地服务接口](../contracts/local-service-plugins-contract.md#marketplace-and-installation-lifecycle) |
| `logs/engine`、OTLP、PostHog | [可观测性](observability.md) · [日志与开关](../contracts/observability-contract.md) · [事件与追踪](../contracts/observability-signals-contract.md) · [分布式追踪 span 属性、根采样和 OTLP 导出](../contracts/observability-signals-contract.md#133-attributes-sampling-bounds-and-lifecycle) · [追踪工作器、span 批量发送与队列](observability.md#distributed-pipeline-and-mobile-traces) |
| 导出或分享诊断信息 | [离线 CLI `unic dev logs export`](headless.md#offline-cli-operations) · [本机 ZIP、服务挂起探测和快照限频](observability.md#offline-log-archive) · [Share report](observability.md#desktop-support-reports) |
| 排查剪贴板与网络故障 | [桌面采集](observability.md#desktop-clipboard-capture) · [桌面写入](observability.md#desktop-clipboard-writes) · [移动端诊断](observability.md#mobile-diagnostics) · [传输日志](observability.md#engine-and-transport-logs) |
| 查 PR 测试遗漏或超时 | [触发范围与耗时目标](releases.md#pr-check-trigger-boundaries) · [每十次合并的检查台账](releases.md#ten-merged-prs) · [全量及形式化检查的失败证据与恢复](releases.md#full-check-concurrency-and-recovery) |
| PR 检查、GitHub Release、TestFlight | [构建与检查](releases.md) · [版本与发布工作流](../contracts/release-contract.md) · [CLI 构建候选包、macOS 签名校验与来源运行 ID](releases.md#accepted-cli-acquisition) · [桌面附件与校验清单](../contracts/release-desktop-contract.md#attachments-and-publication) · [移动端候选包](../contracts/release-mobile-contract.md) |
| 测试与性能验证 | [E2E 分工](e2e.md) · [实机测试](real-machine-testing.md) · [桌面资源基准](desktop-benchmark.md) |
| 排查常驻内存和启动开销 | [macOS 守护进程空闲与传输内存门槛](desktop-benchmark.md#macos-unicd-memory-gate) · [万条历史冷启动](desktop-benchmark.md#cold-start-with-10000-history-entries) · [前台启动指标](observability.md#foreground-startup-performance) |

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
