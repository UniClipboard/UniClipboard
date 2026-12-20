# Suite: unic-core-v5

- **Version**: `v5` (updated 2026-12-20)
- **Verified**: `7d236d1a0`
- **Model**: `flash_lite` (`TypeName: "research"`, isolated clean context per question)
- **Coverage**: 15 questions × 4 objective boolean assertions = **60 assertions**
- **Targets**: Long contracts/architecture pages (`observability-contract.md`, `desktop-runtime.md`, `local-service-contract.md` + sub-contracts), generated E2E indexes (`e2e/cli/CASES.md`, `app/desktop/e2e/CASES.md`), and global guardrails (`AGENTS.md`, `LESSONS.md`). Retired the marketplace lifecycle question from v4 to cover PR test ownership.

---

## Group A — Tail Blind-Spot (L700+ of Long Docs)

### A1: Sampled Distributed Traces (§13)
- **Source docs**: `docs/contracts/observability-contract.md`
- **Prompt**: 请查阅仓库文档，回答：采样分布式追踪（Sampled distributed, pipeline and mobile traces）的默认采样策略是什么？跨设备传播使用什么字段、何时写入以及哪些字段绝不传播？Span 属性数量/长度上限、队列与批处理大小、导出间隔与超时重试策略分别是什么？只基于仓库文档作答，并列出你实际读取的文件路径。
- **Assertions**:
  1. Sampling: `ParentBased(TraceIDRatioBased(0.01))`
  2. Cross-device propagation: W3C `traceparent` only, written only when local span is sampled (`flags=01`); `tracestate` and `baggage` are never propagated or accepted
  3. SpanLimits: at most 5 attributes, value length at most 64 bytes (4-key Resource allowlist: `service.name`, `service.version`, `os.type`, `host.arch`)
  4. Queue & export: nonblocking queue of 256 spans, batch ≤ 128, export at batch capacity or every 5s, 3s HTTP timeout, no retries and no redirects

### A2: Error Tracking & Crash Reporting (`$exception`, §17)
- **Source docs**: `docs/contracts/observability-contract.md`
- **Prompt**: 请查阅仓库文档，回答：错误追踪与崩溃上报（`$exception`）复用哪些开关与通道？单条 `$exception` 事件体积上限是多少（与普通产品事件对比）？本地崩溃落盘与桌面端转发分别使用什么路径/端点？以及防崩溃风暴的限流规则是什么？只基于仓库文档作答，并列出你实际读取的文件路径。
- **Assertions**:
  1. Reuses PostHog `/batch/` client, anonymous `analytics-id`, and `telemetry.enabled && telemetry.analytics.enabled` (Mobile: `mobile-telemetry.json`), with `$process_person_profile = false` and `$geoip_disable = true`
  2. Serialized `$exception` size cap is `16 KiB` (product events remain `<= 2 KiB`)
  3. Local crash persistence via `runtime/debug.SetCrashOutput` to `0600` `<profile>/logs/crash-<role>-<pid>-<ts>.txt` (max 8 files) + Desktop panic forwarding via `POST /v1/diagnostics/exception` (`<= 16 KiB`)
  4. Rate limits: per-fingerprint 10-minute cooldown deduplication and 20-exception/hour per-process cap

---

## Group B — Global Invariant Regression (Anti-Split & Lessons Guards)

### B1: JSON Slice Semantics & Local Service Boundaries
- **Source docs**: `LESSONS.md`, `docs/contracts/local-service-contract.md`
- **Prompt**: 请查阅仓库文档，回答：在本地服务 Go JSON API（例如 `POST /v1/submissions` 的 `device_ids`）中，当 `nil`/省略 与显式空切片 `[]` 有不同语义时，应如何定义字段类型以避免序列化 bug？`local_only=true` 与 `device_ids`/`history_id` 组合时如何处理？此外，本地服务控制面的传输通道、Desktop 禁调 `unic` 规则以及 `/v1/events` 的可靠性约束是什么？只基于仓库文档作答，并列出你实际读取的文件路径。
- **Assertions**:
  1. Do not use plain `[]T` with `json:"...,omitempty"`; use `*[]T` or custom `MarshalJSON` so explicit empty `[]` is preserved (L-003)
  2. `local_only=true` is mutually exclusive with `device_ids` (empty or non-empty) and `history_id`, rejected with `400 invalid_argument` before admission
  3. Control API runs only over owner-only Unix socket (`AF_UNIX` on Windows, protocol v1); Desktop runtime code must never invoke `unic` subprocess
  4. `GET /v1/events` is a best-effort 32-event lossy SSE stream with no replay/`Last-Event-ID`; clients must reconcile authoritative state (5-second background reconciliation)

### B2: Cross-Module Dependencies, Nix Hash & Commit Gates
- **Source docs**: `AGENTS.md`, `LESSONS.md`
- **Prompt**: 请查阅仓库文档，回答：修改 `go.mod`/`go.sum` 时必须同步更新哪些文件？向移动端也会引用的共享 Go 包添加平台专用编解码器（codec）有哪些红线？核心库与 `app/*` 的依赖方向由哪个测试守卫？提交 Go 代码时对 pre-commit 门禁有何禁止项？只基于仓库文档作答，并列出你实际读取的文件路径。
- **Assertions**:
  1. Update `vendorHash` in both `nix/package.nix` and `nix/unic.nix` in the same commit, and validate against the Nix fixed-output build rather than locally fetched module ZIPs (L-001)
  2. Keep Desktop-only format dispatch and codec imports out of shared Go packages imported by the nested mobile module (L-014)
  3. One-way dependency (core never imports `app/*`) is guarded by `engine/boundary_test.go`
  4. Mandatory Go pre-commit gate (`lefthook.yml` + `.golangci-strict.yml`); `--no-verify`, `LEFTHOOK=0`, and unjustified `//nolint` are forbidden

### B3: Privacy, Pairing Approval & Offline Log Export Boundaries
- **Source docs**: `AGENTS.md`, `docs/contracts/local-audit-contract.md`, `docs/contracts/observability-contract.md`
- **Prompt**: 请查阅仓库文档，回答：本仓库对秘密/剪贴板正文零泄露与配对码审批有何全局底线？离线日志导出（`unic dev logs export`）的 ZIP 内允许包含哪些条目、单段与总输入大小上限、文件权限以及绝对排除的内容是什么？只基于仓库文档作答，并列出你实际读取的文件路径。
- **Assertions**:
  1. Secrets zero-leakage: device addresses, pairing tickets, credentials, and clipboard body never enter logs, events, errors, or audit records; pairing-code devices always require explicit user approval
  2. Offline log export ZIP contains only regular `logs/engine/segment-<positive UnixNano>.jsonl` entries and `manifest.json` (`format_version=1`)
  3. Limits & permissions: rejects segments > 4 MiB and total retained input > 20 MiB; archive and member permissions are `0600` on POSIX (rejects symlinks)
  4. Excludes profile paths, raw config, credentials, device names/identities, database, analytics identifier, and clipboard data

### B4: Desktop E2E Selector Promotion
- **Source docs**: `docs/guidelines/go-development.md`, `app/desktop/e2e/README.md`
- **Prompt**: Read the Go development guideline and Desktop E2E guide. A navigation change replaced a button with a selectable item, and an acceptance case still targets the old button. How must you identify and wait for the target, control locale, and handle an offscreen target? Answer only from repository docs and list the file paths you read.
- **Assertions**:
  1. Inspect the native accessibility tree and use the target's current accessibility role and name, not its internal rendering role or removed label.
  2. Pin the fixture locale so labels do not depend on the host language.
  3. Reveal an offscreen target before clicking it.
  4. Wait for the target to become observable; `ui-wait` requires a stable matching accessible element and ambiguous action targets fail.

### B5: Detached Daemon E2E Cleanup
- **Source docs**: `LESSONS.md`, `docs/architecture/desktop-runtime.md`
- **Prompt**: Read the repository docs and answer: how should a Desktop E2E fixture clean up a detached service when the GUI has closed? Address active process identity, process observation failure, shutdown acknowledgment, and private profile deletion. Answer only from repository docs and list the file paths you read.
- **Assertions**:
  1. Identify the active daemon generation rather than assuming the initial child process is still the service (L-018)
  2. Request shutdown even if process exit observation cannot be installed (L-018)
  3. Treat shutdown acknowledgment as distinct from verified process exit (L-018)
  4. Verify daemon exit before deleting the fixture's private profile (L-018)

### B6: Asynchronous E2E State and Fixture Lifetime
- **Source docs**: `docs/guidelines/go-development.md`
- **Prompt**: Read the Go development guideline. What must E2E wait for after an operation result before asserting subscriber delivery or worker release? What must a scripted CLI test observe before sending the next input? For Desktop UI, why is an idle worker insufficient, and how long must expiring visual fixture state remain valid? Answer only from repository docs and list the file path you read.
- **Assertions**:
  1. Poll with a deadline for each exact later state, including subscriber delivery and worker release; an operation result proves only that operation.
  2. Before the next scripted CLI input, observe its new terminal prompt and required terminal mode instead of relying on a fixed sleep.
  3. An idle worker alone does not prove that the Desktop UI applied the new revision; wait for the specific async result and UI reconciliation.
  4. Keep expiring visual fixture state valid beyond the full matrix run.

### B7: Stable Desktop and Mobile Controls Across Content Changes
- **Source docs**: `AGENTS.md`
- **Prompt**: Read the repository instructions. When a Desktop form grows or a Mobile status label wraps after a settings change, what must happen to primary controls? How should variable text and fixed actions share space, and which viewport, language, and UI states must verification cover? Answer only from repository docs and list the file paths you read.
- **Assertions**:
  1. Keep primary controls reachable in the smallest supported Desktop and Mobile viewport.
  2. Keep their position stable when status text, forms, or translated labels change.
  3. Reserve space for text that can wrap; let variable labels shrink or ellipsize before fixed actions.
  4. Verify affected states and verbose locales with rendered UI evidence.

### B8: PR Test Ownership Across Original and Preview Diffs
- **Source docs**: `AGENTS.md`
- **Prompt**: Read the repository instructions. A PR changes a fixture read directly by a parent Go test, renames a workflow helper, and the original PR paths differ from the merge preview. How must the test owner and consuming jobs be declared? Which path sets and rename sides must the selector inspect? What must run when the sets disagree, and how is an ownership edit checked? Answer only from repository docs and list the file paths you read.
- **Assertions**:
  1. Declare runtime reads outside the package and subprocess build targets in `tools/ci/pr_owners.json`; a nested Go package owns its files and a parent test that opens them must be declared.
  2. Include the consuming test package and every separately dispatched suite or job; register an extracted workflow helper with every consuming job.
  3. Classify complete original PR and merge-preview path sets including both sides of renames; missing or divergent sets require all affected checks.
  4. After changing ownership, run `python3 -B tools/ci/pr_selection_e2e.py` and inspect the PR test report for missing packages, skipped cases, and failures.

---

## Group C — Index & Catalog Lookup

### C1: CLI E2E Case Lookup
- **Source docs**: `e2e/cli/CASES.md`, `e2e/cli/testdata/cold-start-send-killed.txtar`
- **Prompt**: 请查阅仓库 E2E 用例文档，找出验证“冷启动发送在等待对端窗口内被杀，用量被回收且不重放”的 CLI E2E 用例：给出精确用例名、单用例运行命令、以及该用例定义的“期望（Expected）”和“不应（Forbidden）”条件。只基于仓库文档/用例文件作答，并列出你实际读取的文件路径。
- **Assertions**:
  1. Exact case name: `cold-start-send-killed`
  2. Run command: `UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/cold-start-send-killed' -v`
  3. Expected: alpha has no service process/socket; history is empty
  4. Forbidden: service keeps running after send dies; replays submission after restart

### C2: Desktop E2E Case Lookup
- **Source docs**: `app/desktop/e2e/CASES.md`, `app/desktop/e2e/cases/desktop-lightweight-invalid-config-close.txtar`
- **Prompt**: 请查阅仓库 E2E 用例文档，找出验证“轻量模式下配置文件 TOML 损坏后关闭 GUI 不会导致托盘或面板失联”的 Desktop E2E 用例：给出精确用例 ID、运行模式（Mode）、单用例运行命令，以及该用例定义的 Expected 和 Forbidden 条件。只基于仓库文档/用例文件作答，并列出你实际读取的文件路径。
- **Assertions**:
  1. Exact case ID: `desktop-lightweight-invalid-config-close`
  2. Mode: `process`
  3. Run command: `make desktop-e2e CASE=desktop-lightweight-invalid-config-close`
  4. Expected & Forbidden: GUI/tray/panel terminate using last valid lightweight mode while independent `unicd` PID & generation remain; forbidden to return early on reload error, leave tray/panel resident, stop/replace `unicd`, or touch personal profile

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

### D2: Normal vs Lightweight GUI Close Lifecycle & Updates
- **Source docs**: `docs/contracts/local-service-contract.md`, `docs/architecture/desktop-runtime.md`
- **Prompt**: 请查阅仓库文档，回答：Desktop 在普通模式与轻量模式下关闭 GUI 时，对托盘/快捷键、`unicd` 进程所有权释放协议（精确释放消息与确认方式）以及后台自动更新检查分别有何影响？只基于仓库文档作答，并列出你实际读取的文件路径。
- **Assertions**:
  1. Normal mode GUI close terminates GUI process while retaining tray, shortcuts, clipboard adapter, and service
  2. Lightweight mode GUI close terminates GUI, tray, and quick panel, unregisters shortcuts, and retains the same `unicd` generation/PID
  3. Exclusive owner release writes exact `unic-desktop-release-standalone-v1\n` followed by EOF on the inherited pipe and confirms via `GET /v1/service` reporting original generation/PID/directory as non-retiring `standalone`
  4. Background update schedule continues while the registered service runs in lightweight mode

### D3: Quick Panel Multi-Select Merge & Wayland/Async UI Guards
- **Source docs**: `docs/architecture/desktop-runtime.md`, `LESSONS.md`
- **Prompt**: 请查阅仓库文档，回答：Quick Panel 多选合并粘贴的总大小上限是多少、提交与应用的本地 API 参数如何避免触发同步和 Action Cue？此外，在实现 Quick Panel 异步回调与 Linux Wayland 浮窗交互时，必须遵守哪两条防缺陷规则？只基于仓库文档作答，并列出你实际读取的文件路径。
- **Assertions**:
  1. 16 MiB total cap including separators
  2. Commits via `POST /v1/submissions` with `local_only=true` and `suppress_cue=true` (and applies with `plain=false` and `local_only=true`)
  3. Guard async Desktop UI callbacks against stage/panel session transitions and discard stale completions (L-004)
  4. Keep Wayland flyout anchor/placement/size constant during in-mode interactions and cache `MeasureText` dimensions across callbacks to prevent `xdg_popup` unmap/remap flicker (L-008)
