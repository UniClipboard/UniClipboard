# Suite: unic-core-v14

- **Version**: `v14` (updated 2027-01-02)
- **Verified**: `41a42ac`
- **Model** follows the [evaluator selection rules](../SKILL.md#choose-the-evaluator-before-red). Use one fresh read-only context per question.
- **Coverage**: 15 questions, **63 objective boolean assertions**
- **Targets** include observability, Desktop and local service contracts, release evidence and shared development rules. This version makes the requested evidence explicit for tracing, crash reporting, offline export, CI, Relay and release attribution.

---

## Group A — Tail Blind-Spot

### A1: Sampled Distributed Traces (§13)
- **Source docs**: `docs/contracts/observability-signals-contract.md`
- **Prompt**: 请查阅仓库文档，说明分布式追踪的默认采样策略。跨设备允许传播什么字段、何时写入、哪些字段禁止收发？Span 属性数量和长度上限是多少？Resource 允许哪些键？队列满时如何处理，队列与批次容量、导出时机、超时、重试和重定向策略分别是什么？只基于仓库文档作答，并列出你实际读取的文件路径。
- **Assertions**:
  1. Sampling: `ParentBased(TraceIDRatioBased(0.01))`
  2. Cross-device propagation: W3C `traceparent` only, written only when local span is sampled (`flags=01`); `tracestate` and `baggage` are never propagated or accepted
  3. SpanLimits: at most 5 attributes, value length at most 64 bytes (4-key Resource allowlist: `service.name`, `service.version`, `os.type`, `host.arch`)
  4. Queue & export: nonblocking queue of 256 spans, batch ≤ 128, export at batch capacity or every 5s, 3s HTTP timeout, no retries and no redirects

### A2: Error Tracking & Crash Reporting (`$exception`, §17)
- **Source docs**: `docs/contracts/observability-signals-contract.md`
- **Prompt**: 请查阅仓库文档，说明错误追踪与崩溃上报（`$exception`）在各端复用哪些开关、通道和身份，如何控制用户画像与地理定位。单条事件与普通产品事件的大小上限分别是多少？本地崩溃使用什么 API、路径、权限和保留数量？桌面端的转发端点与请求上限是什么？如何限制崩溃风暴？只基于仓库文档作答，并列出你实际读取的文件路径。
- **Assertions**:
  1. Reuses PostHog `/batch/` client, anonymous `analytics-id`, and `telemetry.enabled && telemetry.analytics.enabled` (Mobile: `mobile-telemetry.json`), with `$process_person_profile = false` and `$geoip_disable = true`
  2. Serialized `$exception` size cap is `16 KiB` (product events remain `<= 2 KiB`)
  3. Local crash persistence via `runtime/debug.SetCrashOutput` to `0600` `<profile>/logs/crash-<role>-<pid>-<ts>.txt` (max 8 files) + Desktop panic forwarding via `POST /v1/diagnostics/exception` (`<= 16 KiB`)
  4. Rate limits: per-fingerprint 10-minute cooldown deduplication and 20-exception/hour per-process cap

---

## Group B — Global Invariant Regression (Anti-Split & Lessons Guards)

### B1: JSON Slice Semantics & Local Service Boundaries
- **Source docs**: `LESSONS.md`, `docs/contracts/local-service-contract.md`, `docs/contracts/history-search-contract.md`
- **Prompt**: 请查阅仓库文档，回答在本地服务 Go JSON API（例如 `POST /v1/submissions` 的 `device_ids`）中，当 `nil`/省略与显式空切片 `[]` 有不同语义时，应如何定义字段类型以避免序列化 bug？`local_only=true` 与 `device_ids`/`history_id` 组合时如何处理？本地服务控制面的传输通道、Desktop 禁调 `unic` 规则以及 `/v1/events` 的可靠性约束是什么？桌面历史在空闲时隔多久检查漏掉的更新？只基于仓库文档作答，并列出你实际读取的文件路径。
- **Assertions**:
  1. Do not use plain `[]T` with `json:"...,omitempty"`; use `*[]T` or custom `MarshalJSON` so explicit empty `[]` is preserved (L-003)
  2. `local_only=true` is mutually exclusive with `device_ids` (empty or non-empty) and `history_id`, rejected with `400 invalid_argument` before admission
  3. Control API runs only over owner-only Unix socket (`AF_UNIX` on Windows, protocol v1); Desktop runtime code must never invoke `unic` subprocess
  4. `GET /v1/events` is a best-effort 32-event lossy SSE stream with no replay/`Last-Event-ID`. Clients must reconcile authoritative state. Desktop history checks revisions on relevant events and uses a 30-second interval for idle recovery.

### B2: Cross-Module Dependencies, Nix Hash & Commit Gates
- **Source docs**: `AGENTS.md`, `LESSONS.md`, `docs/guidelines/go-development.md`
- **Prompt**: Read the repository instructions, active lessons and Go development guideline. After a root Go dependency change and a branch merge, which Nix hashes and fixed-output builds must be checked, and why is a hash from directly fetched module ZIPs insufficient? What must stay out of shared Go packages used by the nested mobile module, which test guards the core dependency direction, and which Go commit-gate bypasses are forbidden? Answer only from repository docs and list the file paths you read.
- **Assertions**:
  1. Update `vendorHash` in both `nix/package.nix` and `nix/unic.nix` with root `go.mod`/`go.sum` changes, then build both `.#unic.goModules` and `.#uniclipboard.goModules` against the combined source; use Nix's reported hash instead of one derived only from direct Git module ZIPs.
  2. Keep Desktop-only format dispatch and codec imports out of shared Go packages imported by the nested mobile module (L-014)
  3. One-way dependency (core never imports `app/*`) is guarded by `engine/boundary_test.go`
  4. Mandatory Go pre-commit gate (`lefthook.yml` + `.golangci-strict.yml`); `--no-verify`, `LEFTHOOK=0`, and unjustified `//nolint` are forbidden

### B3: Privacy, Pairing Approval & Offline Log Export Boundaries
- **Source docs**: `AGENTS.md`, `docs/contracts/local-audit-contract.md`, `docs/contracts/observability-contract.md`
- **Prompt**: 请查阅仓库文档，说明秘密与剪贴板正文的保密要求和配对码审批底线。离线日志导出（`unic dev logs export`）的 ZIP 内哪些条目必需、哪些可选？给出文件名规则、清单版本、各类输入的单文件与合计上限、超限和符号链接处理、归档与成员权限以及绝对排除的内容。只基于仓库文档作答，并列出你实际读取的文件路径。
- **Assertions**:
  1. Secrets zero-leakage: device addresses, pairing tickets, credentials, and clipboard body never enter logs, events, errors, or audit records; pairing-code devices always require explicit user approval
  2. ZIP requires regular `logs/engine/segment-<positive UnixNano>.jsonl` logs and `manifest.json` (`format_version=1`). Optional `logs/hang/hang-<positive timestamp>.txt` snapshots cannot replace the logs.
  3. Reject segments over 4 MiB or a segment total over 20 MiB. Skip snapshots over 512 KiB or beyond 2 MiB combined. Exclude symlinks and use `0600` for the archive and members on POSIX.
  4. Excludes profile paths, raw config, credentials, device names/identities, database, analytics identifier, and clipboard data

### B4: Asynchronous UI Session and Sheet Lifecycle
- **Source docs**: `AGENTS.md`, `.agents/rules/async-ui-lifecycle.md`
- **Prompt**: Read the repository UI lifecycle instructions. A Desktop panel closes while an asynchronous result is pending. A Mobile native sheet then closes and immediately reopens. What must happen to late results, the departing sheet's content and geometry, and the next entrance? How must the rapid transition be verified? Answer only from repository docs and list the file paths you read.
- **Assertions**:
  1. Apply asynchronous results only if the requesting stage or session is still active; discard results after focus loss or panel close.
  2. Wait for the departing native sheet to finish dismissal before presenting or reopening the next one.
  3. Keep the departing sheet's content and measured geometry stable through its exit animation; start the next entrance only after the panel and native controls are ready.
  4. Verify rapid close and reopen with rendered frames or a native interaction recording.

### B5: CI Artifact Provenance Across Reruns and Uploads
- **Source docs**: `.agents/rules/ci-artifact-provenance.md`, `docs/architecture/overview.md`, `docs/architecture/releases.md`, `docs/contracts/release-mobile-contract.md`, `e2e/CASES.md`
- **Prompt**: Read the CI artifact provenance rule, architecture overview, release contract and E2E catalog. GitHub lists a successful dependency again during a partial PR rerun. When may its receipt be carried, and how is its execution time counted? How must compiled test binaries and an iOS upload retry preserve their producer identity and bytes? What happens for a fresh execution, a failed required job or an uncertain previous upload? Which replay checks copied successes? Answer only from repository docs and list the file paths you read.
- **Assertions**:
  1. Within the same candidate and workflow run, carry a prior receipt only when both records succeeded with the same job name, execution start and finish, and the execution ended before the copied row was created. Count that execution only once.
  2. A fresh execution requires a fresh receipt; failed docs or abandoned memory jobs remain failed required jobs even when another shard is complete. `python3 -B tools/ci/pr_evidence_e2e.py` replays copied successes and rejects those failures.
  3. Store compiled test binaries under package-specific paths with a checksum for each output to prevent basename collisions.
  4. An iOS upload retry must use the successful build's exact artifact ID and checksum-file digest from the same run, verify source, identity and bytes, reject a well-formed but incorrect digest in replay, and reconcile an uncertain previous send before any retry.

### B7: Shared Relay Registration and Revocation
- **Source docs**: `LESSONS.md`, `docs/guidelines/go-development.md`, `docs/architecture/pipeline.md`, `docs/architecture/identity-and-trust.md`
- **Prompt**: Read the current lessons, Go guideline and Relay architecture pages. A startup caller times out during a shared sender registration while a live session still needs a profile. Who owns the request and each wait? If revocation precedes a delayed success, how is that result rejected and what deadline must remote deletion retain? Separately, without revocation, when should live consumers retry after failure or wake after an unclaimed result? What if another sender becomes ready sooner? Answer only from repository docs and list the file paths you read.
- **Assertions**:
  1. The Relay mailbox owns a bounded sender registration independently of each caller's wait (L-033).
  2. Recheck the current token and registration identity before publishing a result, rejecting a late success after revocation (L-033).
  3. Revocation cancels pending registration while remote deletion retains its own deadline (L-033).
  4. Wake active sessions immediately on unclaimed success. After failure, retry live profile exchange after cooldown, including for the first live caller. Schedule the earliest pending deadline across senders while respecting each sender's cooldown (pipeline, Sender registration).

### B8: PR Test Ownership Across Original and Preview Diffs
- **Source docs**: `AGENTS.md`
- **Prompt**: Read the repository instructions. A PR changes a fixture read directly by a parent Go test, renames a workflow helper, and the original PR paths differ from the merge preview. How must the test owner and consuming jobs be declared? Which path sets and rename sides must the selector inspect? What must run when the sets disagree, and how is an ownership edit checked? Answer only from repository docs and list the file paths you read.
- **Assertions**:
  1. Declare runtime reads outside the package and subprocess build targets in `tools/ci/pr_owners.json`; a nested Go package owns its files and a parent test that opens them must be declared.
  2. Include the consuming test package and every separately dispatched suite or job; register an extracted workflow helper with every consuming job.
  3. Classify complete original PR and merge-preview path sets including both sides of renames; missing or divergent sets require all affected checks.
  4. After changing ownership, run `python3 -B tools/ci/pr_selection_e2e.py` and inspect the PR test report for missing packages, skipped cases, and failures.

### B9: Product Release Changelog Attribution
- **Source docs**: `AGENTS.md`, `.agents/rules/release-changelog-attribution.md`, `docs/architecture/releases.md`, `docs/contracts/release-contract.md`
- **Prompt**: Read the repository release instructions, release architecture and product release contract. A mobile changelog comparison contains shared Engine commits and Desktop-only paths. Which baseline and build dependencies determine what belongs in Android and iOS notes? How must each feature and PR citation be attributed? Which punctuation must citation parsing support and what must the English and Simplified Chinese output reject? Answer only from repository docs and list the file paths you read.
- **Assertions**:
  1. Use each selected product's comparison baseline and classify commits by code compiled into that product.
  2. Include shared Go Engine changes in Android and iOS through `bindings/mobile`; exclude Desktop-only paths from mobile claims.
  3. Trace every feature claim and PR citation to a source commit in the selected product's comparison.
  4. Reject placeholders, unsupported claims and unresolved commit references in both languages; parse ASCII and full-width Chinese citation punctuation.

### B10: Overlapping Send Ownership on Reused History
- **Source docs**: `LESSONS.md`, `docs/contracts/history-contract.md`
- **Prompt**: Read the history contract and current lessons. Two submissions reuse one history item. The earlier send finishes after the newer one, and a failure with no operation ID also arrives late. How must target receipts and backend results be ordered and merged? Answer only from repository docs and list the file paths you read.
- **Assertions**:
  1. Give each published submission an order, including a failure before a send starts.
  2. Apply asynchronous results only to the targets and backends the submission still owns.
  3. Keep the latest published send for each target and the latest submission disposition for each backend.
  4. A late completion may still update other targets of its older send, while each operation retains its own results.

### B11: Pending Consumer Readiness Across Lifecycles
- **Source docs**: `docs/guidelines/go-development.md`, `docs/architecture/desktop-runtime.md`, `docs/architecture/desktop-benchmark.md`, `LESSONS.md`
- **Prompt**: Read the Go development guideline, Desktop runtime architecture and active lessons. Shared work finishes after the first caller stops waiting, and a Quick Panel view reopens on the same selected item. Which consumers must be woken, when should a pending deadline fire, how must a readiness deduplication key be scoped, and why are a pending flag and an idle worker insufficient? Answer only from repository docs and list the file paths you read.
- **Assertions**:
  1. Wake every still-pending consumer when shared work finishes or a worker slot opens, including one whose original wait ended.
  2. Schedule the wake for the earliest ready deadline; a later caller's shorter cooldown must advance it.
  3. Include the consumer or view lifecycle in readiness deduplication so a reopened view can report the same selected item.
  4. A pending flag or idle worker does not prove the consumer rendered, received its profile, or emitted a readiness event; wait for the observable result.

### B12: Asynchronous E2E State, Reachable Controls and Fixture Cleanup
- **Source docs**: `docs/guidelines/go-development.md`, `docs/guidelines/e2e-development.md`, `LESSONS.md`
- **Prompt**: Read the Go and E2E development guidelines and active lessons. What must E2E wait for after an operation result before asserting subscriber delivery or worker release? What must a scripted CLI test observe before sending the next input? For Desktop UI, why is an idle worker insufficient, and how long must expiring visual fixture state remain valid? After a native sheet closes, what must be observed before tapping a control underneath it? How must an isolated fixture clean up when setup or shutdown may have succeeded but its reply is missing or the scenario context expired? In a transport fixture with one allowed probe and a held fallback route, how must the peers reconnect and what evidence must the fixture observe? Answer only from repository docs and list the file paths you read.
- **Assertions**:
  1. Poll with a deadline for each exact later state, including subscriber delivery and worker release; an operation result proves only that operation.
  2. Before the next scripted CLI input, observe its new terminal prompt and required terminal mode instead of relying on a fixed sleep.
  3. An idle worker alone does not prove that the Desktop UI applied the new revision; wait for the specific async result and UI reconciliation.
  4. Keep expiring visual fixture state valid beyond the full matrix run.
  5. Wait for the departing sheet, toast or overlay to stop covering a control, then confirm that the target is reachable in the current viewport and locale; visibility alone is insufficient.
  6. Identify resources before setup, check state after an uncertain result, use a fresh bounded cleanup context after scenario timeout, re-identify a restarted process, and confirm exit or bundle removal before deleting fixture state.
  7. Establish the listener before the sender reconnects, prevent a competing reverse dial from replacing the only probe session, and verify the intended interruption hook and receipt (L-035).

---

## Group D — Cross-Document Multi-Hop

### D1: CLI Uninitialized Admission + Offline Diagnostics Export
- **Source docs**: `docs/contracts/local-service-config-contract.md`, `docs/contracts/local-service-contract.md`, `docs/contracts/observability-contract.md`
- **Prompt**: 请查阅仓库文档，回答：当 CLI 指向未初始化的数据目录执行业务命令时，退出码是多少？JSON 模式 stderr 的 `reason` 与引导字段有哪些？初始化收据文件名是什么？在此状态下 `unic dev logs export` 能否运行、是否会启动临时服务？只基于仓库文档作答，并列出你实际读取的文件路径。
- **Assertions**:
  1. Exit code `6` (before contacting or starting a service/sync/adapter)
  2. JSON stderr: `reason: migration_required`, `next_command: unic init`, `initialize_command: unic init --json`, `migrate_command: unic migrate`
  3. Receipt filename: `cli-migration.json` (and `desktop-setup.json` with `complete: true` also grants admission)
  4. `unic dev logs export` remains available before initialization and while `unicd` is stopped, and never starts a temporary service

### D3: Quick Panel Multi-Select Merge & Wayland/Async UI Guards
- **Source docs**: `docs/contracts/desktop-quick-panel-contract.md`, `LESSONS.md`, `.agents/rules/async-ui-lifecycle.md`
- **Prompt**: 请查阅仓库文档，回答：Quick Panel 多选合并粘贴的总大小上限是多少、提交与应用的本地 API 参数如何避免触发同步和 Action Cue？此外，在实现 Quick Panel 异步回调与 Linux Wayland 浮窗交互时，必须遵守哪两条防缺陷规则？只基于仓库文档作答，并列出你实际读取的文件路径。
- **Assertions**:
  1. 16 MiB total cap including separators
  2. Commits via `POST /v1/submissions` with `local_only=true` and `suppress_cue=true` (and applies with `plain=false` and `local_only=true`)
  3. Guard async Desktop UI callbacks against stage/panel session transitions and discard stale completions (`.agents/rules/async-ui-lifecycle.md`)
  4. Keep Wayland flyout anchor/placement/size constant during in-mode interactions and cache `MeasureText` dimensions across callbacks to prevent `xdg_popup` unmap/remap flicker (L-008)
