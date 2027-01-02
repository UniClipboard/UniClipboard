# Go 开发规范与常见踩坑清单

本规范汇总 `unic` 仓库在 Go 核心、本地服务、Desktop UI 与测试排障中反复出现的问题与对应硬约束，配合 [lefthook.yml](../../lefthook.yml) 与 [.golangci-strict.yml](../../.golangci-strict.yml) 在每次 `git commit` 时自动卡控。它同时作为三层知识闭环的**第 2 层（长期规范）**：[LESSONS.md](../../LESSONS.md) 中达到 `Seen ≥ 3×`（3 个不同日期）的 Go/测试类教训会晋升至此；若本清单中的规则仍反复被遗漏，则进一步下沉为第 3 层自动化 Guard Test（如 [engine/boundary_test.go](../../engine/boundary_test.go)）、`tools/docscheck` 或 linter 规则。

## 1. 重构清理与零死代码

- **同次提交清理被替换实现**：替换 UI 组件、布局卡片、存储路径或内部 helper 时，必须在同一次改动中删除不再被引用的旧函数、旧结构体、旧状态字段和无用参数（由 `unused` / `unparam` 强制检查）。
- **未发版变更不做兼容与迁移**：尚未正式发版或仅存在于当前分支/PR 内的结构、schema、API 或布局调整，禁止保留双读/双写、过渡 fallback 或升级脚本，直接推倒重写为目标实现（见 [no-migration-for-unreleased-changes](../../.agents/rules/no-migration-for-unreleased-changes.md)）。
- **禁止为“以防万一”保留占位导入或虚拟变量**：例如为满足未使用检查写的 `var _ atomic.Int64` 应直接删除。

### 跨层枚举与入口校验

- 多个包使用同一组协议值时，在它们都能依赖的领域包中集中定义常量和 `ValidXxx` 校验函数。调用方复用常量和函数，避免在各层重复字符串字面量或串联多个 `!=`。值较少时用 `switch` 列出允许值，默认拒绝未知值。仅当契约允许省略字段时才接受空值。
- 区分协议允许的值和具体操作允许的值。例如 [internal/clip](../../internal/clip/share.go) 定义发送意图，Wire 和插件 RPC 共用 `clip.ValidSendIntent`。移动端手动发送历史记录的 `validHistorySendIntent` 只允许空值、`explicit` 和 `share`，拒绝 `automatic`。入口用共享常量显式列出允许的子集，避免协议新增值时自动放宽限制。
- 增加枚举值时，同步检查协议文档、Schema 和各入口的允许范围。测试应覆盖合法值、空值、未知值，以及协议合法但当前入口禁止的值。

### Name fields by their role in shared state

- For a struct whose state survives a call or crosses a lifecycle stage, field names must identify the entity an ID belongs to, the source or ordering domain of a sequence, the state a checkpoint captures, the event a trace records, and the event or deadline a timestamp represents. Reject names such as `id`, `sequence`, and `traceID` when the declaration leaves those roles ambiguous. Use names such as `candidateID`, `sourceSequence`, `clipboardCheckpoint`, `requestTraceID`, and `expiresAt`.
- Put ownership and cardinality in the type comment or owning declaration. During review, read the declaration first. Require enough context to explain each field without tracing its call sites.

## 2. 消除冗余抽象与重复逻辑

- **用结构体嵌入代替镜像拷贝**：当内部封装只需在公开 DTO 上增加 1–2 个上下文键（如 `TraceID`、`AttemptID`）时，直接嵌入原结构体，不要镜像复制十几个字段再逐字段手写拷贝。
- **单一事实源（Single Source of Truth）**：
  - 颜色/状态映射（如阶段 dot/marker/badge 配色）、目标展示名解析、路由结果归并（`P2P` / `Relay`）、SQL 查询列清单与扫描逻辑、JSON 请求解码、字节大小格式化（复用 `humanBytes`）等，只维护一份实现。
  - 深色/浅色主题结构体先初始化公共字段，仅对真正有差异的字段按 `k.Dark` 分支覆盖。
- **不重复校验底层已保证的不变量**：
  - 已做到 nil-safe 的组件（如 `(*audit.Recorder)` 方法）或已将空值纳入白名单的归一化函数（如 `NormalizeReason("")`、`NormalizeContentType("")`），调用侧不必再层层套 `if x != ""`。
  - 结构体零值（如 `DurationMs: 0`）不必显式赋值；可寻址局部变量直接取址（`&sz`），无需额外的 `szCopy := sz`。
- **表驱动替代重复分支**：超过 4–5 个相同结构的 `if`（如 URL query 参数拼接）优先改用表驱动循环；已存在常量（如 `directory.MIME`）禁止硬编码字符串字面量；字段完全一致的类型转换直接用 `TargetType(src)` 而非逐字段赋值。

## 3. 隐私白名单与数据边界

- **不采集、不克隆最终必被白名单丢弃的数据**：如果存储层/导出层按隐私白名单会清空或省略某字段（例如审计日志中的 `SourceAppName`、`AddedTags`），不要在上游热路径继续提取、切片克隆和层层透传这些字段。

## 4. SQLite、文件 I/O 与时间比较

- **显式处理 `defer` 关闭与事务回滚返回值**：`defer conn.Close()`、`defer rows.Close()`、`defer tx.Rollback()` 均会触发 `errcheck`，统一写作 `defer func() { _ = rows.Close() }()`，并在遍历结束后始终检查 `rows.Err()`（由 `errcheck`、`sqlclosecheck`、`rowserrcheck`、`bodyclose` 强制检查）。
- **统一文件后缀与权限字面量**：SQLite 及其 sidecar（`-wal`、`-shm`、`-journal`）的统计与清理复用同一份后缀列表和 `os.Lstat` 常规文件校验；权限位统一使用 Go 现代八进制字面量 `0o700` / `0o600`（`gocritic/octalLiteral`）。
- **时间相等性用 `time.Time.Equal`**：比较两个 `time.Time` 时不要用 `==`，避免 monotonic clock 读数或时区指针不同导致误判（`staticcheck/QF1009`）。
- **错误包装与判定**：统一使用 `%w` 包装、使用 `errors.Is` / `errors.As` 判断，禁止在 `if err != nil` 分支中意外返回 `nil`（`errorlint`、`nilerr`）。

## 5. 函数复杂度、嵌套与现代 Go 惯用法

- **控制认知复杂度与嵌套深度**：
  - 单个非测试函数的认知复杂度不超过 30（`gocognit`），`if` 嵌套复杂度低于 6（`nestif`）。
  - 优先使用 early return 展平分支；UI 渲染函数超过单屏时，按语义区块（工具栏、侧边栏页脚、时间线节点、详情头等）拆分为独立 helper。
- **使用 Go 现代标准库**：优先使用内置 `min` / `max`、`slices.Contains` / `slices.Backward`、`clear()` 等，避免手写冗余循环或无意义的类型往返转换（`modernize`、`unconvert`、`perfsprint`、`revive`）。

## 6. 本地测试与 macOS 环境常见坑

Use [Engine benchmarks](../../tools/bench/engine/README.md) for paired commit, memory, contention, retention and synchronization measurements.

- **macOS `TMPDIR` 路径陷阱（必须用 `/private/tmp`）**：
  - 默认 `TMPDIR`（`/var/folders/...`）路径过长，会导致测试中的 Unix domain socket 超过 macOS 104 字节上限，报 `bind: invalid argument`（如 `plugin_marketplace_test.go`）。
  - 直接设置 `TMPDIR=/tmp` 在 macOS 上会触发 `openFileCache` 的反符号链接校验失败（`unavailable: cannot open default file cache`），因为 `/tmp` 是 `/private/tmp` 的符号链接。
  - **正确命令**：在 macOS 本地运行涉及 Unix socket 或 `engine` 文件缓存的测试时，统一使用非符号链接且短路径的 `/private/tmp`：
    ```sh
    TMPDIR=/private/tmp go test -race -count=1 ./engine ./app/desktop/internal/desktopui/...
    ```
- **高负载下的时间敏感测试**：全量 `-race` 并发跑时，个别依赖真实超时窗口的集成测试可能因 CPU 抖动偶发超时；先定向复跑单测确认是否稳定通过，再判断是否为真实回归。
- **Wait for observable Desktop E2E state**: Before asserting asynchronously populated rows, decoded images, or unchanged history revisions, or advancing a visual fixture clock, wait for the specific result and any resulting UI reconciliation. An idle worker alone does not prove that the UI has applied the new revision. Use bounded polling of observable state, and keep expiring visual fixture state valid beyond the full matrix run.
- **Wait for each asynchronous E2E transition**: Treat an operation result as evidence only for that operation. Before asserting a later subscriber event or worker release, poll for that exact state with a deadline. Before sending the next scripted CLI input, wait for its new terminal prompt and required terminal mode; a fixed sleep cannot establish readiness. Identify the expected event or attempt in timeout diagnostics without recording credentials or clipboard content.
- **Wake each pending consumer in its own lifecycle**: When shared work finishes, a worker slot opens, or a scheduled deadline arrives, wake every pending consumer at the earliest ready transition, including consumers whose original call ended. Scope readiness-event deduplication to the consumer or view lifecycle so a reopened view can report the same item again. A pending flag or process-wide item key does not itself trigger another render, profile request, or readiness observation.
- **Select Desktop E2E controls by their live accessibility role and name**: After changing navigation or a control, inspect the native accessibility tree and update affected E2E steps to match its current role and name rather than an internal rendering role or removed label. Pin the fixture locale, reveal offscreen controls before clicking, and wait for the target to become observable before asserting its behavior.

## 7. 自动化门禁与提交纪律

- **Validate downstream Go modules and test workspaces after shared changes**: When root Go imports, dependencies, or the declared toolchain change, resolve the affected nested modules and run their consuming builds or checks. In particular, check `bindings/go.mod` and `bindings/go.sum` for shared Engine imports, and keep Desktop-only codec dispatch out of packages imported by `bindings`. Generate temporary plugin test workspaces from the current module toolchain instead of hardcoding a Go patch version. A root-module pass does not establish that these consumers can load the combined module graph.
- **Validate Nix vendor hashes on the exact dependency graph**: When the root `go.mod` or `go.sum` changes, update `vendorHash` in both `nix/package.nix` and `nix/unic.nix` in the same change. Build both fixed-output derivations (`nix build --print-build-logs .#unic.goModules .#uniclipboard.goModules`) against the intended combined source, including after a merge. Use the hash reported by Nix rather than a hash derived only from direct Git module ZIPs. See [Nix vendor hash maintenance](../../nix/README.md#keeping-vendorhash-up-to-date).
- **安装并保持 Lefthook 启用**：
  ```sh
  git config --local --unset-all core.hooksPath 2>/dev/null || true
  lefthook install
  ```
- **每次 `git commit` 自动执行**：`gofmt` + `golangci-lint run -c .golangci-strict.yml --new-from-rev=HEAD`（仅扫描本次暂存的 Go 包与新增/变更行）。
- **严禁绕过**：禁止使用 `git commit --no-verify`、`LEFTHOOK=0`，禁止使用泛化或无说明的 `//nolint`（见 [go-lint-strict-precommit](../../.agents/rules/go-lint-strict-precommit.md)）。
