# 0044 · 客户端错误追踪与崩溃上报（PostHog Error Tracking）

- 状态：已采纳，待实现
- 日期：2026-12-03
- 相关决策：[0014 客户端可观测性](0014-client-observability-otlp.md)、[0031 移动端集成 Engine](0031-mobile-engine-integration.md)、[0037 资源与移动端功耗遥测](0037-resource-and-power-telemetry.md)、[0043 Quick Panel 交互延迟与可靠性遥测](0043-quick-panel-telemetry.md)
- 落地目标：[可观测性架构](../../architecture/observability.md)、[可观测性契约](../../contracts/observability-contract.md)、[本机服务契约](../../contracts/local-service-contract.md)

## 背景

项目当前已具备 OTLP 日志、指标、1% 采样链路追踪、PostHog 产品事件以及离线诊断 zip 导出，目标 PostHog 项目为 US Cloud / UniClipboard（`722858`），且 `go.mod` 中固定的 `github.com/posthog/posthog-go v1.42.0` 已内置 Error Tracking API（`posthog.Exception`、`ExceptionItem`、`ExceptionStacktrace`、`DefaultStackTraceExtractor` 等），所有发布构建均启用 `-trimpath` 并注入了仅限写入的 `phc_` token。

但线上崩溃与未捕获异常仍是观测盲区（[可观测性架构缺口](../../architecture/observability.md#gaps)）：

1. 现有远程日志仅包含有限分类错误码（如 `pipeline.failed`），不含调用栈，无法定位到具体代码文件与行号。
2. 客户端发生 Go panic、致命崩溃或移动端 JS 未捕获异常时，除非用户主动导出诊断包反馈，否则开发者无法感知，也无法统计跨版本/跨平台的崩溃率与回归情况。
3. 现有 `internal/observability/analytics.go` 的 `RoundTrip` 传输过滤仅接受 `posthog.CaptureInApi`、硬编码 11 个属性白名单且限制单条事件 `<= 2048` 字节，会直接剥离或拒绝 PostHog Error Tracking 所需的 `$exception` 事件与 `$exception_list` 调用栈。

## 决策

### 1. 复用现有 PostHog 通道与开关，不新增独立开关

- **CLI 与桌面端**：错误追踪复用现有 `telemetry.enabled && telemetry.analytics.enabled` 开关，不新增 TOML 配置项，也不新增第 5 个遥测信号状态；共用既有 PostHog `/batch/` 客户端、匿名随机 `analytics-id`、关闭刷盘预算与停用屏障（disable barrier）。
- **移动端**：继续受 profile 目录（iOS 为 App Group 共享目录）中的 `mobile-telemetry.json` 显式授权控制。
- **取舍**：相比单独引入 `telemetry.errors.enabled` 开关，复用现有 PostHog 通道可避免配置面膨胀、重复维护连接池与身份文件，并保持“关闭遥测/PostHog 即彻底停用一切 PostHog 上报”的清晰心智；代价是无法在 TOML 中单独关闭产品事件而只保留崩溃上报（可后续按需再拆分）。

### 2. 扩展 `internal/observability` 传输白名单以支持 `$exception`

- 不引入第二套错误监控平台（如 Sentry）或新的 Go SDK，直接复用已固定的 `github.com/posthog/posthog-go` `posthog.Exception` 经既有 `/batch/` 端点上报。
- 在 `internal/observability/analytics.go` 的最终传输边界 `RoundTrip` 中按 `event == "$exception"` 分流校验：
  - 保留既有目标 origin + `/batch/` 校验、禁止重定向、3 秒超时、0 重试。
  - 放行经严格 schema 校验的 `$exception_list`（单条异常最多 `32` 帧）与可选 `$exception_fingerprint`，并将 `$exception` 单事件序列化上限放宽至 `16 KiB`（普通产品事件维持 `2 KiB`）。
  - 强制覆写 `$process_person_profile = false` 与 `$geoip_disable = true`，确保不会在 PostHog 中创建 Person Profile 或解析 IP 地理位置。
- 保持 `engine/` 零遥测依赖不变量：Engine 仅在回调边界做 panic 隔离，所有异常构造、脱敏、限流与导出均位于 `internal/observability/` 与各宿主装配层。

### 3. 崩溃落盘 + 下次启动补报（不依赖崩溃瞬间网络或 socket 可用）

致命崩溃发生时，本机 socket 或网络可能同时不可用，因此所有端统一采用“**已捕获异常实时入队 + 致命崩溃瞬间落盘、下次启动扫盘补报**”的双路径：

1. **Go 进程（`unicd`、`unic`、`unic-mobile` Go 层）**：
   - **已捕获 panic（`recover`）**：在 HTTP 路由、Engine 回调隔离、插件 RPC 边界和后台 worker 统一通过 recover helper 调用 `Controller.RecordException(...)`（`mechanism.handled = true`），利用 `posthog-go` 的进程内运行时符号解析直接产出模块相对路径、函数名与行号（`-ldflags="-s -w"` 下 Go 仍保留 `pclntab`，无需上传调试符号）。
   - **未捕获致命崩溃**：进程启动时调用 Go 标准库 `runtime/debug.SetCrashOutput` 绑定至 profile 私有目录下的有界崩溃文件（如 `$UNIC_HOME/logs/crash-<role>-<pid>.txt`，使用 `os.Root` 防止符号链接逃逸）。下次 `unicd`（或移动端主 App 的 `unic-mobile`）启动并激活遥测后，异步扫描待处理崩溃文件，解析并脱敏堆栈，以 `mechanism.handled = false` 上报后删除文件。
   - **看门狗卡死联动（可选）**：`unicd` 既有的 hang watchdog 触发时，可额外发送一条带固定指纹（如 `unicd.hang`）的合成 `$exception`，携带阻塞 goroutine 的脱敏顶部栈帧。
2. **桌面端（`unic-desktop`：`gui` / `tray` / `quick_panel`）**：
   - 严格保持 **`unicd` 为桌面端唯一遥测导出器** 的不变量：`unic-desktop` 不持有 PostHog Token 或 `analytics-id`。
   - 在 `unicd` 本机私有 socket 新增 `POST /v1/diagnostics/exception`（参考 `/v1/diagnostics/resource-sample` 模式，请求体 `<= 16 KiB`，严格平铺/结构化 JSON 校验，携带 `process_role`、`type`、`code`、`handled` 与脱敏栈帧数组）。
   - `unic-desktop` 已捕获 panic 优先通过 `POST /v1/diagnostics/exception` 提交；若当时 `unicd` 不可达则降级写入 `$UNIC_HOME/logs/` 下的 pending 崩溃文件。
   - `unic-desktop` 同样配置 `debug.SetCrashOutput` 写入共享 `$UNIC_HOME/logs/crash-desktop-<role>-<pid>.txt`；无论崩溃瞬间 `unicd` 是否存活，均由 `unicd` 在后续启动/扫描时统一脱敏补报并清理。

### 4. 移动端经 Go 桥接统一上报（不引入 `posthog-react-native`）

- **Go Engine 层**：`bindings/mobile` 已在进程内实例化 `observability.Controller`（`service.name=unic-mobile`），直接继承 Go 层 panic 捕获与 `debug.SetCrashOutput` 落盘补报能力；iOS 主 App 与键盘扩展共享 App Group 目录，键盘扩展的崩溃文件可由主 App 下次启动时补报。
- **JS / React Native 层（`app/expo/`）**：
  - 采用 **经 Go 桥接上报**，不引入 `posthog-react-native` SDK。
  - 在 JS 侧接入顶层 `ErrorBoundary`、`ErrorUtils.setGlobalHandler` 与未处理 Promise rejection 钩子，将结构化异常（错误类型名、脱敏错误码/分类、解析后的帧列表与构建版本）通过现有 `UnicEngineModule` 原生模块传给 `bindings/mobile`，优先同步落盘或入队再由 `observability.Controller` 统一导出。
  - **取舍**：不在 JS 侧暴露 PostHog token、不维护第二套网络客户端与授权同步逻辑、避免 RN SDK 自动采集或创建 Person Profile 的隐私风险；代价是现阶段 PostHog UI 展示的是原始/最小化 JS 栈帧，不在本次引入 Metro debug ID 注入与 CI Hermes source map 上传（后续若 JS 排查需求明确再单独评估）。
- **iOS 原生崩溃（Swift/ObjC/系统终止）**：复用现有 [MetricKitSubscriber.swift](../../../app/expo/modules/unic-engine/ios/MetricKitSubscriber.swift)，扩展实现 `didReceive(_ payloads: [MXDiagnosticPayload])`，提取脱敏后的 `MXCrashDiagnostic` / `MXHangDiagnostic` 摘要并经同一 Go 准入通道上报。

### 5. 隐私脱敏与防泄漏红线

严格遵守 [可观测性契约 §1](../../contracts/observability-contract.md#1-范围与不变量)：**剪贴板正文、本机文件路径、设备身份、对端地址、凭据与第三方插件任意文本不得进入 `$exception`**。

- **禁止上报原始 `err.Error()` 或任意 `panic(string)` 自由文本**：
  - `ExceptionItem.Type` 仅使用固定错误分类/类型名（如 `runtime.Panic`、`engine.InvariantViolation`、`js.TypeError`、`ios.MetricKitCrash`）。
  - `ExceptionItem.Value` 仅允许白名单前缀的 Go 运行时错误（如 `runtime error: invalid memory address or nil pointer dereference`、`index out of range`、`slice bounds out of range`、`send on closed channel`、`concurrent map writes` 等）或有限 `engine.Code`；其余未知字符串一律替换为 `"redacted"`，保留调用栈用于定位。
- **栈帧路径二次清洗**：尽管发布构建启用 `-trimpath`，`observability` 在导出前仍对每个 `StackFrame.Filename` 做路径清洗，剥离任何本地文件系统绝对路径前缀（`/Users/...`、`/home/...`、`C:\Users\...` 等），仅保留模块相对路径或文件名。
- **崩溃文件清理**：所有待补报崩溃文件均设单文件体积上限与最大保留数量；在停用遥测时同步清理未上报的 pending 崩溃文件，确保停用后不补发停用前的记录。

### 6. 计费保护与端侧限流（对齐契约 §1.1）

PostHog Error Tracking 按 `$exception` 事件数独立计费（含月度免费额度，超出后按量计费）。为满足 [计费保护条款](../../contracts/observability-contract.md#11-telemetry-billing-safeguards)：

- **仅上报非预期故障**：普通可预期业务错误（网络离线、对端不可达、剪贴板为空、用户取消、限额拒绝等）继续归属既有 `logs` / `metrics`，禁止转化为 `$exception`。
- **端侧双层限流**：
  - 同指纹（`$exception_fingerprint` 或栈顶签名）冷却去重（如同一指纹 10 分钟内最多上报 1 次），防止崩溃循环或热点错误刷屏。
  - 单进程硬配额（如每小时最多 20 条 `$exception`），超限直接丢弃并计入既有 `dropped_records` 计数，永不阻塞业务。
- **云端硬上限**：远程放量前必须在 PostHog Cloud（项目 `722858`）为 Error Tracking 单独设置月度 Billing Limit。

## 非目标与已知边界

- 启动后尚未完成遥测初始化即必崩的死循环场景、崩溃后用户直接卸载不再启动的场景、以及操作系统直接 `SIGKILL` 强杀（iOS 除外，可由 MetricKit 兜底）无法保证上报。
- 不启用 PostHog Session Replay、不创建 Person Profile、不关联用户或设备身份。
- 暂不引入 `posthog-react-native` 与 CI Hermes source map 自动上传；暂不引入原生 C/C++ dSYM / ProGuard 符号表上传流水线。

## 验收边界

1. **本地多进程 E2E（`e2e/cli/posthog_e2e_test.go`）**：
   - 验证已捕获 panic 上报、模拟 `SetCrashOutput` 崩溃文件在重启后自动补报并删除、桌面端 `POST /v1/diagnostics/exception` 转发及 `unicd` 离线降级落盘。
   - 验证隐私脱敏（含敏感文本的 panic 值被替换为 `redacted`、本地绝对路径被剥离、`$process_person_profile=false` 与 `$geoip_disable=true` 强制生效）。
   - 验证停用屏障（关闭 `telemetry.enabled` 或 `telemetry.analytics.enabled` 后拒绝入队并清理 pending 文件）与同指纹去重/小时限流。
2. **PostHog Cloud 回读（`e2e/posthogcloud`）**：
   - 使用隔离生产构建向 US Cloud 项目 `722858` 发送受控合成 `$exception`，回读确认其进入 Error Tracking 面板、堆栈帧可读且未产生 Person Profile。
3. **移动端验证**：
   - 验证 JS 异常经 `UnicEngineModule` 桥接至 `bindings/mobile` 上报，且严格受 `mobile-telemetry.json` 授权门禁控制；iOS `MetricKitSubscriber` 诊断载荷脱敏由单测与真机验证分别记录。
