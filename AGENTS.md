# Agent Instructions

`unic` synchronizes clipboard content across devices. The platform-independent Go core lives at the repo root (`engine/` public SDK, `internal/` implementation, using tailcat + SQLite). Platform apps live under `app/<platform>/`. Desktop uses mygo and BoardUI, Android uses Kotlin and Compose with a Go service, iOS uses SwiftUI with the in-process Go Engine, and HarmonyOS uses ArkUI and the Go Engine. Apps depend on the core.

## Development workflow

One agent owns the request through delivery. Start from the conversation, issue or
existing PR. Reuse prior authorization. Routine work needs no separate issue,
plan document, handoff or approval between steps.

When resuming an issue, check its owner and linked PRs before starting work.
Continue on the existing branch where possible. Honor outstanding holds and
keep any pending release or verification steps visible in the issue or PR.

1. Read [LESSONS.md](LESSONS.md) and the relevant rules below. Check the starting
   commit and local edits. Identify the observable outcome and how to verify it.
   Before designing any new feature, read and apply [Feature usage](#feature-usage).
2. Implement, test the affected paths and review the diff. Apply the relevant
   checks below, including independent verification where required. Fix failures
   and recheck. Keep the evidence with the work.
3. Follow the request's scope, including limits such as analysis only.
   Report the result, evidence and any remaining blocker.

| Request | What the agent does |
|---|---|
| Implement or fix | Verify the local change. Leave it uncommitted unless authorized. |
| Open or update a PR | [Submit the change](CONTRIBUTING.md#submit-a-change), watch CI and fix failures and valid review findings on the same PR. Verify the latest revision before reporting it ready. |
| Merge | Complete the PR steps, honor required approvals and checks, merge the verified revision and confirm the result. |

Before merging a Desktop or Mobile UI change, check that the PR description
contains [visual evidence](.agents/rules/pre-pr-ui-evidence.md) and a human
has explicitly approved the UI shown. If the UI changes, refresh the evidence
and obtain visual approval again.

Decide routine details yourself. Only ask when a material choice remains
unresolved, a required approval is missing (including public contract changes)
or a necessary action exceeds your permissions. Group questions, recommend a
course of action and continue independent work while waiting.

## Feature usage

For every new user-facing capability, including shortcuts, settings and APIs,
define how a maintainer will measure its use in PostHog or the relevant metrics
backend before implementation. Cover each independent feature separately.

- **Frequency.** Count each completed use once at the point that confirms it.
  For example, count successful opens via Cue. Exclude closes,
  failed attempts, retries and opens from other entry points.
- **Adoption.** For each optional feature, such as the external API or copy
  feedback, count distinct reporting analytics IDs whose latest known state
  in the query window is enabled. Include unchanged defaults. Report missing
  states as unknown. Toggle counts cannot establish adoption. Analytics IDs
  represent profiles and cannot establish unique people.

Reuse existing signals when they answer the question. Otherwise add bounded
coverage in the same change, subject to the [observability contract](docs/contracts/observability-contract.md)
and its [billing safeguards](docs/contracts/observability-contract.md#11-telemetry-billing-safeguards).
Respect opt-outs, allowlists and privacy limits. Obtain required contract
approvals first. Keep billable changes disabled until the release gate passes.

In the handoff and any PR, give a reproducible query or dashboard link for
each metric, its time window and coverage limits. Verify expected counts and
exclusions with controlled actions. Verify that disabling telemetry stops
upload. Distinguish local evidence from confirmed backend results. If coverage
or verification is blocked, report the unanswered question, reason and
remaining check. Never claim unverified coverage.

## 文档统一入口（按需读取）

不要凭记忆猜测规格，动手前按任务读取对应入口（**禁止在代码、README 或活文档中引用 `docs/decisions/archive/`**）：

| 类别 | 统一入口 | 用途 |
|---|---|---|
| **短期教训（必读）** | [LESSONS.md](LESSONS.md) | 近期高频 Agent 错题本（`Seen ≥ 3×` 晋升至长期规范，动手前必读） |
| **架构（活文档）** | [docs/architecture/README.md](docs/architecture/README.md) | 系统现状、不变量与代码地图（唯一叙述性事实源） |
| **接口与协议契约** | [docs/contracts/README.md](docs/contracts/README.md) | Engine、流水线、历史、插件 RPC、同步/中转、本地服务、UI 与可观测性精确规格 |
| **设计决策台账** | [docs/decisions/README.md](docs/decisions/README.md) | `proposed/` 进行中决策索引与文档落地/归档生命周期 |
| **开发规范与排坑** | [Go 规范](docs/guidelines/go-development.md) · [Expo RN 规范](app/android/README.md) | 各端最佳实践、常见踩坑、测试说明与第 2 层知识沉淀落点 |
| **各端应用指令** | `app/<平台>/AGENTS.md` | 桌面、服务、移动端各自专属约定（改对应端时必读） |
| **Development and documentation** | [unic-maintain-docs](.agents/skills/unic-maintain-docs/SKILL.md) · [unic-doc-recall-eval](.agents/skills/unic-doc-recall-eval/SKILL.md) · [unic-knowledge-loop](.agents/skills/unic-knowledge-loop/SKILL.md) · [unic-ui-gate](.agents/skills/unic-ui-gate/SKILL.md) | Verification, decision archival, recall evaluation, nightly review and UI evidence |

## Formal verification

Before planning or changing ordering, cancellation, retries, concurrent state,
multi-path delivery, durable recovery, pairing or revocation, use
[unic-formal](.agents/skills/unic-formal/SKILL.md). Also use it for model edits
and failures that suggest a missing transition. Classify the affected guarantee
with [F0–F3](docs/guidelines/formal-verification.md#risk-levels). Pure wording
and layout changes with unchanged behavior need no model.

Record the risk and property IDs in the current plan and E2E handoff.
Skip TLC for F0 and unmodeled F1. For F2 and F3 run
`go run ./tools/formalcheck dev --risk LEVEL --base BASE` against the starting
commit and retain bounded checks and mutation evidence. Use `--risk F1 --modeled`
for modeled F1. Resolve missing coverage during development. Verify the
evidence against the candidate before delivery. Git hooks and PR checks do not run TLC.
Preserve required approvals, device permissions and independent E2E checks.

## Reusable end-to-end acceptance

Before changing runtime behavior or planning, writing, modifying or removing
any E2E case or supporting tool, read and follow
[unic-e2e](.agents/skills/unic-e2e/SKILL.md). This includes test-only changes
in any directory. Before the first E2E edit, read the
[mandatory design rules](docs/guidelines/e2e-development.md#before-editing-e2e-tests)
and the [four responsibilities](docs/architecture/e2e.md). Identify the owning
suite in the [catalog](e2e/CASES.md) and inspect its closest runnable sample.
Multi-device integration requires a replayable scenario by default. Explain
exceptions and residual risk. Record blocked execution as NOT_RUN. Preserve
the first failure and deliver replay instructions and revision-bound evidence.

## PR test ownership

For reused CI receipts, compiled test binaries and release upload retries, follow
[CI artifact provenance](.agents/rules/ci-artifact-provenance.md).

Use the existing suite and its catalogue. Ordinary Go sources, tests and
embeds are discovered automatically. Declare runtime file reads outside
the package, cross-language fixtures and subprocess build targets in
[pr_owners.json](tools/ci/pr_owners.json). A file in a nested Go package
belongs to that package. Declare the parent test if it opens the file.
Include the consuming test package and any separately dispatched suite.
Keep dynamic inputs broad.
For PRs, verify both the original and merge-preview paths, including both
sides of renames. Run all affected checks locally if a set is missing or the sets disagree.
Refresh the preview if the path sets or file counts disagree.
Register extracted workflow helpers with every consuming job.
Run `python3 -B tools/ci/pr_selection_e2e.py` after changing ownership.
[PR checks](docs/architecture/releases.md#pr-check-trigger-boundaries) run
on Linux only. Matching release PR paths also trigger Linux metadata validation.
Run affected tests locally. Use the [batch report](docs/architecture/releases.md#ten-merged-prs)
to check missing packages, skipped cases and failures after full execution.
Document the assertion that covers the changed behavior or identify the gap.

For Engine tests, inspect file reads and child commands in test helpers
and skipped workers. Changed test sources or declarations restore Engine
coverage. Review the inputs, compare the old and proposed test lists and
verify the independent audit's observed reads before copying the plan's
`engine_review.digest` into `reviewed_readers`. Never refresh it automatically.

## GitHub Actions timing

For a completed run URL, use [actions_trace.py](tools/ci/actions_trace.py)
with `uv run tools/ci/actions_trace.py "$run_url" --history 50`.
For an authorized push, capture `push_at=$(date -u +%FT%TZ)` immediately
before `git push`. Pass `--push-at "$push_at"` only for the matching
PR checks run. Verify the head SHA and trigger. See the
[timing guide](tools/ci/actions-trace.md) for scope and replay.

## Performance checks for features and debugging

Assess performance before editing and again before delivery, even when the user did not mention benchmarks. For unexplained slowness, resource growth, hot paths, I/O, caches, concurrency, background work, startup, rendering or sync changes, load the [unic-bench skill](.agents/skills/unic-bench/SKILL.md) immediately. Record the starting commit and existing edits. Reconcile the task with `./bench affected --base <starting-commit> --json` after code changes. Inspect unmatched paths. Skip prose-only edits and changes with no plausible runtime impact.

Run the smallest relevant authorized measurement autonomously. Extend or add a reproducible workload for a lasting coverage gap using the [benchmark guide](docs/guidelines/benchmark-development.md). Preserve existing scope, device permissions and explicit no-test instructions. Report evidence, missing coverage and any unexecuted checks.

## 常用命令

| 任务 | 命令 |
|---|---|
| 测试（核心 + 桌面） | `TMPDIR=/private/tmp go test -race ./...`（macOS 避免长路径与 `/tmp` 符号链接） |
| 构建桌面端 / 无头版 | `go run ./app/desktop/build -out dist` / `make build-headless` |
| 文档校验 | `go run ./tools/docscheck`（`make docs-check`） |
| CLI 端到端 / 服务生命周期 | `UNIC_E2E=1 go test ./e2e/cli -v` / `make service-lifecycle-e2e` |
| 用户文档站（`docs-site/`） | `cd docs-site && bun install && bun run check:docs && bun run build` |
| 第二个本地节点 | `UNIC_HOME=/tmp/unicA ./unicd` |

## 全局硬约束

### 1. 架构与边界
- **依赖单向**：核心不得依赖 `app/*`（由 `engine/boundary_test.go` 守卫）；`unic` / `unicd` 不得引入任何 UI 传递依赖；Desktop 运行时不得调用 `unic` 子进程（通过共享 Go 包或 `unicd` 本地服务通信）。
- **宿主与插件职责分离**：宿主拥有 OS 剪贴板、本机历史、授权、同步策略、资源上限与插件生命周期；插件拥有自身 provider 协议、凭据与格式转换；通过声明能力路由，未启用/缺失的可选插件不得给普通路径增加额外 I/O、内存或网络开销，验证需覆盖启用、禁用与缺失三种状态。
- **公开契约变更先审批**：跨层追查缺陷根因；违反契约则直接修实现，若需变更任何公开契约（Engine API、同步行为、插件协议等），必须先向用户提供复现证据、受影响条款与新方案并等待确认。

#### Engine request types and delegation

- Preserve public SDK signatures and named type identity. Keep dependencies one-way. Never alias a public type to an internal type or import `engine` from `engine/internal`.
- Delete redundant code first. Reuse existing types where dependencies permit. For a simple request with one internal consumer, pass typed parameters directly. For example, keep `api.PairCandidateRequest` at the SDK boundary and pass the request ID, device ID and plugin ID to the service.
- Do not add an internal copy of an SDK request just to forward its fields. An independent representation must serve a current invariant, ownership or lifetime requirement, or a distinct protocol. Explain that requirement at the declaration. Inline trivial single-use mappings. Keep admission, validation, normalization, error translation and required snapshot copies intact.
- Trace the complete call path. Review repeated collection allocations and preserve `nil` versus empty selections. Do not move a copy to another package, add dummy consumers or weaken a check to obtain a pass.
- Before changing Engine code, record the base commit. Run `make arch-check BASE=<base-sha>` against that same commit before delivery. Use the target merge base for a full branch review. The default base predates the 0066 rewrite. Fix new A03 errors. Review A04–A06 and explain any retained mappings, delegates or copies. Report existing findings separately. When changing the checker, also run `go -C tools/enginecheck test -count=1 -v ./...`.

### 2. 安全、信任与计费底线
- **秘密零泄露**：设备地址、配对票据、凭据与剪贴板正文不得写入日志、事件、错误信息或审计记录。
- **配对审批不可绕过**：通过配对码进入的设备永远需要用户显式批准。
- **计费遥测硬上限**：修改遥测前必须阅读 [telemetry billing safeguards](docs/contracts/observability-contract.md#11-telemetry-billing-safeguards)，未验证总量上限前禁止发布或开启计费变更。

### 3. 开发、文档与提交门禁
- **未发版变更禁止做迁移**：未正式发版或仅属于当前分支/PR 的数据/协议/配置变更，严禁写迁移脚本、双读双写或兼容兜底，必须直接完整推倒重做。细则见 [no-migration-for-unreleased-changes](.agents/rules/no-migration-for-unreleased-changes.md)。
- **强制 Go pre-commit 门禁**：仓库通过 [lefthook.yml](lefthook.yml) + [.golangci-strict.yml](.golangci-strict.yml) 在每次 `git commit` 自动拦截不合规代码；**严禁** `--no-verify`、`LEFTHOOK=0` 或无正当理由的 `//nolint`。细则见 [go-lint-strict-precommit](.agents/rules/go-lint-strict-precommit.md)。
- **活文档同步与 PR 前检**：改动行为须同次更新对应架构页/契约，按[架构页校验流程](docs/architecture/README.md#verification)记录 `Docs-Verified` 尾注，并运行 `go run ./tools/docscheck`；Push/PR 前完成 [documentation preflight](CONTRIBUTING.md#submit-a-change)；每次创建 PR（含 Draft）前必须触发 [docs_site_updater](.codex/agents/docs_site_updater.toml)（Codex CLI）或 [docs-site-updater](.agents/agents/docs-site-updater.md)（只读回退 [docs-site-reviewer](.agents/agents/docs-site-reviewer.md)）按 [pre-pr-docs-site-check](.agents/rules/pre-pr-docs-site-check.md) 完成面向用户的 `docs-site/` 更新与校验；涉及任意 Desktop 或 Mobile UI 变动须按 [pre-pr-ui-evidence](.agents/rules/pre-pr-ui-evidence.md) 采集截图或录像，通过 `gh pr create --attach` / `gh pr edit --attach` 附带在 **PR 描述**中供人工视觉验收。
- **本地产物存 `.artifacts/` 且不擅删**：截图、录屏、对比报告等需供用户审阅或后续上传 PR 的本地产物（artifact）统一写入仓库根目录 `.artifacts/<主题>/`（已加入 `.gitignore`，严禁提交），收尾时关闭临时进程/模拟器但**不得擅自删除产物**，并在回复中给出路径与内联预览。细则见 [local-artifacts](.agents/rules/local-artifacts.md)。
- **E2E 失败与验证纪律**：E2E 失败须保留首次现场并限制重试次数；重试通过也须记录原始失败与未解根因，未确认无关前不得放行。
- **Stable UI controls across content changes**: In Desktop and Mobile UI, keep primary controls reachable in the smallest supported viewport and at a stable position when status text, forms, or translated labels change. Reserve space for text that can wrap; let variable labels shrink or ellipsize before fixed actions. Verify the affected states and verbose locales with rendered UI evidence.
- **Asynchronous UI lifecycle**: Follow [async-ui-lifecycle](.agents/rules/async-ui-lifecycle.md) when applying late results or replacing native sheets.
- **Localization and images**: Use standard platform terminology for Desktop translations (`app/desktop/internal/i18n/locales.json`). Show images inline when supported. Otherwise provide accessible links.
- **评审修复提交纪律**：响应 CodeRabbit、人工 Review、Verifier 或 CI 的修复提交必须单主题、写明具体根因（禁止空泛 `address review comments`），并附 `Review-Source: <coderabbit|human|verifier|ci>` 与 `Review-Issue: <根因>` 尾注（由 `commit-msg` 钩子校验），以便每夜复盘归档。
- **Release changelog attribution**: Follow [release-changelog-attribution](.agents/rules/release-changelog-attribution.md) when generating or reviewing product release notes.
- **决策落地与归档**：已实现决策按 [unic-maintain-docs](.agents/skills/unic-maintain-docs/SKILL.md) 流程同步到活文档，再归档。新决策在 [决策台账](docs/decisions/README.md) 登记。
