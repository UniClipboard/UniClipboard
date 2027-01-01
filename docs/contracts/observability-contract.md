# Client observability contract: logs, metrics, traces and product events

- Status: Logs, metrics and PostHog product events are implemented in the workspace. Local process acceptance and hosted limitations are recorded in the [0019 receipt](../exec/0019-posthog-integration.md). Sampled submission traces are implemented; see the [trace receipt](../exec/observability-traces.md).
- Date: 2026-11-10.
- Scope: Local structured logs, independent log levels, configurable OTLP logs/metrics/traces, PostHog product events, lifecycle and resource bounds.
- 依据：[Engine 契约](engine-contract.md)、[流水线契约](pipeline-contract.md)、[历史契约](history-contract.md)、[同步后端契约](sync-backend-contract.md)。
- 执行与证据：[0014 执行计划](../exec/0014-client-observability-otlp.md)。

## 1. 范围与不变量

This implementation provides logs, metrics, sampled traces (covering explicit submissions, automatic clipboard capture, Actions, sync send/receive with cross-device propagation, clipboard application, and mobile bindings) and product events. Remote control, crash reports, durable upload and production Collector deployment remain outside scope.
`telemetry.traces.enabled` is accepted and defaults to true.

1. All four signals default enabled. The TOML master and each signal switch can disable upload. Log level changes never change these switches.
2. 遥测失败不改变业务结果，不阻止 Engine 启动。
3. 配置非法仍按现有配置规则处理：启动时报错；热加载时保留上一有效配置。
4. 诊断公开签名只依赖标准库和公开 Engine 类型。公开 Options 不出现 OTel 类型。
5. 宿主持有 Provider、exporter、输出队列和控制器。不得修改全局 Provider 或全局默认 Logger。
6. 业务线程不执行遥测网络或磁盘 I/O，不等待遥测队列空间。
7. 诊断在业务执行点生成，不从 GUI/SSE 事件反推业务结果。
8. Logs and metrics contain no identity, content, path or user-extensible text. Product events may contain only the independent random analytics identifier specified in section 10.
9. Metrics 是允许丢失的诊断统计，不是计费账本或可靠业务审计。

The UI-free service in `app/service/` owns configuration, private state, socket routes and diagnostics assembly. The platform-independent adapter remains in `internal/observability/`.

### 1.1 Telemetry billing safeguards

This release gate applies to new or changed remote product events, logs, metrics, and traces. It also applies to changes in sampling, batch size, export frequency, retries, and deployment settings that can affect billable usage.

1. Get approval from the telemetry budget owner for a hard limit on fleet-wide billable usage and spend. Set limits for a short burst window and the billing period. Use the destination's billing units and aggregate across all clients, versions, signals, and credentials that share the billed scope. Include fan-out, retries, and concurrent uploads in the upper bound.
2. Aggregate automatic sync outcomes into bounded metrics. Keep automatic product events coalesced per analytics identity and UTC day. Bound signal frequency, record size, and metric cardinality at the source. Never emit a billable product event for each automatic sync attempt, target, part, or retry.
3. Enforce the aggregate limits before usage is charged. Use a provider-enforced hard stop or a shared admission limit on every billable path. Count in-flight uploads against the limit. Verify that credentials available to clients cannot bypass enforcement. If a limit is reached, or the system cannot verify the remaining allowance, discard the affected uploads and continue clipboard and sync operations. Resume with new records only after the approved allowance is available.
4. Block release or remote enablement until burst and sustained-load acceptance proves the limits. Cover concurrent clients, failures, reconnects, retries, and an unavailable budget check. Record the approved limits, billed units, and measured stop behavior. Keep billable uploads for the change disabled if the destination cannot enforce the limits.

Queue bounds, batching, sampling, and alerts support these safeguards. Verify the shared cutoff under load before relying on a cost limit.

### 1.2 Cloud Relay quality

The built-in Engine uses the host metrics generation independently of trace sampling. Admission requires both telemetry switches (master and metrics), a live generation and an explicit HTTPS loopback IP collector with a root path. The release sink and PostHog ingestion paths are excluded. Disablement retires the generation. Late observations, including automatic application of an earlier receipt, cannot enter a new generation. The existing 1,024-entry diagnostic queue drops on saturation. No additional exporter, timer, network probe, product event or persistent identifier is introduced. Section 1.1 still blocks billable enablement.

The local exporter uses these instruments. The worker validates finite labels before aggregation. Each process contributes one platform value from Go's runtime OS. The actual normalized control origin maps to global or cn for the two known official nodes. Other discovered origins and unbound directory work use unknown. Other explicitly configured origins use self_hosted. Storage URLs, client geography and directory recommendations never select the node.

| Instrument | Dimensions and semantics | Upper bound per process |
| --- | --- | --- |
| `unic.relay.operations` | Counter by node, platform, phase and result. Only store and receive add size_class. | 992 series |
| `unic.relay.duration` | Successful timed stages in seconds by node, platform and phase. Add size_class when size is available. | 380 series |
| `unic.relay.bytes_per_second` | Successful nonempty upload and download samples with positive elapsed time, by node, platform, phase and size_class. | 32 series |

Use the existing empty, le_64k, le_1m, le_16m and gt_16m classes. Store uses selected payload bytes. Receive uses declared ciphertext bytes. Chunk stages use actual ciphertext bytes. Results are succeeded, failed, timeout, cancelled, auth, limited, discarded and deferred. Auth includes credential unavailability. Limited includes HTTP 413 and 429. Count each completed stage separately. Timings use local monotonic clocks. Nested, concurrent and retried stages can overlap. Omit skipped stages.

- Directory measures a refresh-enabled discovery call including cache hits. Credential measures obtaining usable access for an origin. Refresh measures the unauthorized callback. Queue measures scheduling to sender entry.
- Create, inline and direct cover each creation mode through response validation. A rejected fast path that switches modes counts as fallback. Grant measures a requested upload URL. Upload covers storage validation and PUT. Commit covers the chunk confirmation. Publish covers shared publication, including internal polls.
- Store measures a pure Relay target attempt from sender entry to storage outcome, including preparation and pre-create failures. Shared publication counts each handled target once from batch arrival. Count internal retries separately. A new attempt on another origin belongs to that origin. Mixed includes hedges, handoffs and continuation work. No P2P receipt proves storage. The storage success denominator includes succeeded, failed, timeout, auth and limited. Report cancellations separately.
- Receive measures an announced assembly from worker start through its local outcome. A scheduling yield contributes no outcome. Temporary and durable commits both confirm receipt. Download includes grant acquisition when required. Decrypt covers verification, decryption and staging. Apply measures one automatic write ticket through host completion or invalidation. History restores and pure P2P writes are excluded.
- Connect measures WebSocket establishment. Disconnect reports a stream ending outside shutdown. Heartbeat counts existing pongs. Reconnect, retry and fallback count transitions. These four transition and heartbeat counters have no duration histogram.

The [dashboard and alert runbook](../../tools/monitoring/relay/README.md) specifies queries, thresholds and local verification. No cross-device write acknowledgement, cross-clock latency or per-transfer correlation is available.

## 2. Engine 诊断接口

### 2.1 公开签名

`engine.Options` 提供以下可选字段。既有 `Logger *slog.Logger` 保留。
下列类型均定义在公开 `engine` 包中，且只使用标准库类型。

```go
type DiagnosticStage string
type DiagnosticResult string
type DiagnosticBackend string
type DiagnosticContentKind string

type DiagnosticRecord struct {
    Stage       DiagnosticStage
    Result      DiagnosticResult
    Backend     DiagnosticBackend
    ContentKind DiagnosticContentKind
    Code        Code
    Duration    time.Duration
}

// Options 的新增字段；不是完整 Options 定义。
Diagnostics func(context.Context, DiagnosticRecord)
```

`Diagnostics == nil` 表示不采集业务 metrics。Logger 与 Diagnostics 分别注入。
记录不含 `error`、自由文本、map、业务 ID、字节内容或文件引用。
Leave `Code` empty on success. On failure, use only public `api.Code` constants from `engine/api`. Never stringify the underlying error.
适配层将未知 Code 映射为 `internal`；不得把未知值导出。

回调必须快速返回。回调只校验固定字段并尝试放入有界队列。
Engine releases its state mutex before invoking the callback. Lifecycle/commit guards may remain held. The callback must not call Engine methods or wait for business/lifecycle completion.
宿主不得保存回调 context。回调 panic 必须在诊断调用边界隔离，不改变已经确定的业务结果。
The metrics callback does not create traces or derive attributes from context. Service-owned submission tracing uses a separate private context; see section 13.

### 2.2 有限取值

| 字段 | 允许值 |
|---|---|
| Stage | `observe`、`process`、`commit`、`send_queue`、`send`、`receive`、`apply` |
| Backend | `none`、`tailcat`、`external` |
| ContentKind | `text`、`image`、`files`、`mixed`、`unknown` |
| Result | 只允许下节中对应阶段的结果 |

`none` 表示没有后端维度。内置 tailcat 映射为 `tailcat`，其他同步插件全部映射为 `external`。
禁止把插件 ID、实例 ID 或第三方插件名称放入 Backend。
多个表示属于同一内容大类时只记该大类。文本与 HTML 属于 `text`。跨大类组合记 `mixed`。
无法在准入前确认大类时记 `unknown`，不得为了分类读取正文。
未知枚举或非法阶段组合使该条诊断失效，增加本机 `invalid_record` 计数，不生成新标签值。

### 2.3 统计边界

| 阶段 | 一条记录的单位与时点 | 允许结果 | Duration |
|---|---|---|---|
| observe | 一次已进入 Engine 的观察判定结束；不统计宿主空轮询 | `accepted`、`baseline`、`loop_prevented`、`policy_filtered`、`failed` | 不使用 |
| process | 一次处理器调用结束；每个实际调用分别记 | `succeeded`、`failed`、`cancelled` | 调用开始至结束，包含该调用内等待，不含调用前排队 |
| commit | 一次唯一提交工作结束；所有幂等调用共享这一条 | `succeeded`、`failed`、`cancelled` | Engine 接纳工作至历史提交结果确定 |
| send_queue | 一个后端、一个目标的发送工作离开队列 | `started`、`cancelled`、`superseded` | 进入发送队列至开始执行或未执行终止 |
| send | 一个后端、一个目标的实际发送调用结束 | `succeeded`、`failed`、`cancelled`、`superseded` | 开始发送至该调用结束，不含排队 |
| receive | 一次进入 Engine 接收入口的入站工作结束 | `succeeded`、`duplicate`、`policy_filtered`、`rejected`、`failed`、`cancelled` | 准入开始至校验、处理、存储和发布完成，或在中途终止 |
| apply | 一张成功创建的应用票据终结 | `succeeded`、`failed`、`cancelled`、`deferred` | BeginApply/BeginApplyHistory 成功创建票据至结果报告或票据失效，包含宿主调度等待 |

每个计数单位最多生成一条终态记录。重试的新发送调用单独计数。
幂等查询、重复等待、历史浏览和 GUI 事件重放不增加提交计数。
相同内容经不同真实入站调用到达时，可分别生成 receive 记录；去重命中的结果必须为 `duplicate`。
提交工作包含其处理阶段，因此 commit 与 process 耗时可以重叠，禁止相加作为端到端耗时。
入站内容生成 receive 记录及实际 process 记录，不再生成本机 commit 记录。
同步关闭、无目标或策略过滤不能把已提交历史的 commit 结果改成失败。
未开始发送的工作只记 send_queue，不伪造 send。
首次报告后不再接受同一票据的终态统计。未报告的票据在失效或 Engine 停止时以 `cancelled` 终结。
等待用户选择内容、配对审批、SSE 和没有成功创建票据的应用都不创建阶段计时。
apply 是票据生命周期耗时，不声称只测量系统 API 写入耗时。

`failed` 和 `rejected` 必须携带非空 Code。`cancelled` 使用 `cancelled`。
`deferred` 允许携带已有稳定错误码。其余结果不携带 Code。
耗时使用进程单调时钟。除 observe 外 Duration 必须大于等于零。
Engine 取消只能沿既有生命周期传播；诊断不得额外取消已接纳的工作。

发送 succeeded 只表示现有发送契约证明的成功。它不证明远端接收、远端应用或用户粘贴。
接收 succeeded 只表示本机接收发布完成。应用 succeeded 只表示宿主报告系统写入成功。
Connection and session observations follow section 11. Host process resource and mobile power telemetry follow section 14.

## 3. Metrics 规格

### 3.1 指标目录

所有指标使用固定 instrumentation scope `unic.observability`，scope 版本固定为 `1`。
OTLP 单位采用下表的值。计数为非负单调 Counter，耗时为显式边界 Histogram。

| 名称 | 类型 | 单位 | 标签 | 记录规则 |
|---|---|---|---|---|
| `unic.pipeline.operations` | Counter | `{operation}` | `stage`、`result`、`backend`、`content_kind` | 每条有效诊断加 1 |
| `unic.pipeline.duration` | Histogram | `s` | `stage`、`result`、`backend` | 除 observe 外，每条有效诊断记录 Duration 秒值 |
| `unic.pipeline.errors` | Counter | `{error}` | `stage`、`backend`、`code` | 仅 failed/rejected；每条加 1 |
| `unic.observability.dropped` | Counter | `{record}` | `signal`、`reason` | 本节定义的本机丢弃数变化量；允许远程导出自身丢失 |
| `unic.observability.export_failures` | Counter | `{export}` | `signal`、`code` | 一次完整导出调用最终失败时加 1，不按内部重试次数加 |

Resource and mobile power instruments (`unic.resource.*`, `unic.power.*`) share this scope and are defined in section 14.

Histogram 边界固定为 `0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60` 秒。
大于 60 秒的值进入最后的正无穷桶。耗时不加原始大小、目标数或业务 ID 标签。
`errors` 是 `operations` 失败结果的子集，不能将两者相加作为操作总数。
一个业务工作可经过多个阶段，不能跨 stage 求和解释为用户操作数。

`code` 仅允许现有公开 Engine Code。Exporter 错误单独映射为 `dns`、`tls`、`timeout`、`rate_limited`、`unauthorized`、`unavailable`、`internal`。
遥测禁用引起的主动取消不计 export_failures。
`signal` accepts `local_logs`, `remote_logs`, `metrics`, `analytics`, and `traces`.
`reason` 仅为 `queue_full`、`oversize`、`invalid_record`、`sink_failed`、`disabled_discard`。
等级过滤、正常关闭时未采集的业务、停用期间的新记录都不计丢弃。

### 3.2 聚合、丢失与重启

每个 instrument 最多 1024 个属性集合，包含 SDK overflow 集合。
业务属性只使用本契约的有限枚举。不得通过 OTel 环境变量扩大标签或属性上限。
如 SDK 使用 overflow，只允许额外属性 `otel.metric.overflow=true`。必须在接入固定 SDK 版本时验证该行为。
不接入自动 Resource 探测或其他自动 instrumentation。

The metrics worker ticks every 60 seconds. Section 14.1 specifies the longer reporting windows for selected desktop and service series. PostHog `/i` endpoints use delta counters and histograms. A failed delta export loses that interval. The exporter does not retry. Pathless Collector endpoints retain cumulative temporality and must compute per-stream differences instead of summing repeated totals.
进程重启或 metrics 重新开启时使用新的聚合起始时间，不继承旧累计值。
本机状态中的丢弃数和导出失败数始终按进程累计，停用或重开不能清零。

仅在 metrics 有效开启时接纳新业务诊断。关闭期间不缓存，不回放，不重建 GUI 事件。
关闭时丢弃队列和聚合器。重新开启时只采集新记录。
同一 exporter 的重试沿用同一批数据及起始时间，不生成新的业务计数。
业务 hooks 队列满会使远程统计少计。适配层必须提供本机累计丢弃计数。
Collector 故障、进程强杀和最后一次未导出的累计增量仍可能丢失。
当多个进程具有相同 Resource 时，禁止在接收端直接合并成单一累计流。生产多客户端的流区分方案须在生产接收端交付中补充；本次只验收每个隔离接收端对应一个被测进程的累计语义，不增加设备或安装 ID。

## 4. Logs 规格

### 4.1 结构与筛选

业务日志入口为 `slog.Logger`。每条日志由时间、等级、固定事件名和审核属性构成。
本机采用 JSON Lines。远程 Body 只使用固定事件名，不导出格式化自由文本。
本机固定键为 `time`、`level`、`msg`，其他键只来自属性白名单。
time 使用 UTC RFC3339Nano；level 使用 `DEBUG`、`INFO`、`WARN`、`ERROR`；msg 使用下列固定事件名。
不输出源码文件位置、调用栈或进程参数。

首批事件名为 `engine.created`、`engine.started`、`engine.stopped`、`engine.closed`、`pipeline.completed`、`pipeline.failed`、`host.failed`、`config.reloaded`、`config.rejected`、`diagnostics.changed`、`telemetry.degraded`。
四个生命周期事件和成功配置加载使用 info；配置拒绝、可恢复业务失败和遥测降级使用 warn；无法继续的宿主故障使用 error。
`pipeline.completed` 使用 debug，只在实际 commit/apply 终态生成；`host.failed` 使用 error。
`diagnostics.changed` 使用 info。新增事件必须先更新本节，不得将任意 msg 自动转为远程 Body。
正常业务结果由 metrics 统计，不要求每条成功操作都写日志。

远程属性只允许 `stage`、`result`、`backend`、`content_kind`、`code`、`target`、`source`。
前五项沿用本文枚举。`target` 只为 `local`/`remote`，`source` 只为 `config`/`override`。
本机允许相同字段及日志等级状态，不记录正文、地址、票据、身份、路径或原始错误。
The local relay address field defined below is the only exception to the address rule.
Exporter 降级日志只进入本机，按错误分类每分钟最多一条；禁止回送同一远程 exporter。

Engine emits at most one local `history.decision` after a successful capture,
submission or receive history commit. `INFO` reports `exact_reuse`, `rich_echo`
or an image join (`group=joined`). Other `new` records require local `DEBUG`.
The `origin` is local, apple_handoff, device or external. A rich echo reports the observing source even if history retains the paired origin. The `content_kind` is text, image or files.
A join includes `elapsed_ms` from the first arrival (0–2999), `members`
(stored originals at commit) and a process-scoped numeric `group_tag` based
on the random group key. These three values are decimal strings. The tag
can collide and cannot identify an original.
An image miss at DEBUG can include `group=skipped` with `missing_dimensions`
or `no_match`. A generic single file can also report `missing_dimensions`
when no usable image header is available. Reasons prefixed by `previous_`
compare only the last image with usable dimensions observed at DEBUG by
this history instance. They indicate the same source (`previous_source`),
different dimensions (`previous_dimensions`), a different byte count
(`previous_size`) or at least three seconds since that sample's group
started (`previous_window`). They do not describe every candidate.
Never emit actual dimensions, byte counts, identifiers, fingerprints,
MIME values, file names, error text or content. The bounded local queue
can drop these records. Keep them outside the remote log bridge.

A marked clipboard submission also emits a local INFO `clipboard.handoff`
decision after processing, including when history persistence is disabled.
Its only payload fields are `origin=apple_handoff` and `sync`. A trusted
receipt match yields `duplicate_suppressed`. An explicit host restriction
yields `local_only`. Otherwise report the commit sync disposition or
`failed`. Queued means dispatch was scheduled, without implying remote
receipt. The same privacy and local queue constraints apply.

LAN listener, mDNS and native DNS-SD failures emit one local
`sync.lan_discovery` warning per failed attempt. Cancellation stays silent.
The record requires `stage` (link, listener, socket, configure, advertise,
browse or native_browse), `family` (ipv4, ipv6 or unknown) and `reason`
(unavailable, in_use, denied, unsupported, timeout or io_failure).
Include the [socket operation](../../internal/syncdiag/record.go) and
`errno` when available. The native bridge preserves the first nonzero
platform status as `native_code`. Numeric codes use canonical decimal
strings. Debug records at stage `reconnect` distinguish `no_candidate`,
`dial_failed` and `proof_failed`. Debug records also mark a source retry (`retry`)
and the first successful portable multicast write per attempt (`write_ok`).
The Apple adapter reports successful registration of both native records
(`registered`) and the start of a native browse (`browsing`).
Successful writes alone cannot establish discovery or delivery. Local level and queue capacity determine
retention. Never export these records or log interface names, endpoints,
peer identities, clipboard data or raw errors.

Desktop startup emits `desktop.startup` to the bounded local log queue before the
service becomes available. Each record contains a fixed role, phase, result,
error category and non-negative integer `duration_ms`. Start records have zero
duration. Finish records measure elapsed time with the local monotonic clock.
An optional `waiting` record measures elapsed time while a phase remains active.
These records stay on the local device and in user-exported diagnostic archives.
They contain no profile paths, process identifiers, command arguments, raw errors
or user data.

On Windows, tray records use `win_v_register`, `win_v_refresh_startup` and
`win_v_refresh_retry` for hook installation and refresh attempts. A failed
`runtime_start` ends before the startup refresh can run. `win_v_received`
marks an accepted Win+V press received by the hook worker.
`win_v_dispatched` marks delivery to the tray's main thread. These milestones
run outside the keyboard hook callback and include no key data.
`panel_request` records tray activation requests and their results.
`panel_open` records whether the panel reached its visible state after opening.
These phases describe local state and do not report foreground ownership.

Quick Panel emits `desktop.quick_panel` at local `DEBUG` level to the bounded local log queue (excluded from remote OTLP logs). Each record contains fixed categorical fields (`event`, optional `trigger`/`warmth`/`action`/`milestone`/`stage`/`kind`/`result`/`code`/`reason`/`outcome`/`mode`/`content_kind`/`placement_mode`/`placement_fallback` and non-negative integer `duration_ms`). No target application identity, window title, PID, shortcut text, search query, filter text, clipboard content, path, portal restore token, or raw error enters the record.

The built-in peer-session backend emits `sync.connection` to the bounded local log queue even when telemetry is disabled. Failed `network_start` and `listener_start` attempts use local `WARN` level so default `INFO` diagnostic archives retain startup failures; all other `sync.connection` records use local `DEBUG` level. The remote log bridge excludes this event and its fields.
Each entry includes `phase`, `direction`, `result`, `reason`, and a non-negative integer `duration_ms`.
The phase is `network_start`, `listener_start`, `listener_end`, `dial`, `identity_handshake`, `session_publish`, `session_end`, `manual_check`, `network_changed`, or one of the probe phases below.
The direction is `none`, `incoming`, or `outgoing`. The result is `started`, `succeeded`, `failed`, `cancelled`, `pending`, `rejected`, `superseded`, or `closed`.
The reason uses the finite connection error and session end categories in [`internal/syncdiag`](../../internal/syncdiag/record.go).
Trigger entries have zero duration. Session end duration measures elapsed time since publication.
A successful manual check can report the transport category in the optional `path` field. Its values are `direct`, `derp`, `peer_relay`, and `unknown`.
Liveness probes use `probe_ping_send`, `probe_ping_receive`, `probe_pong_send`, and `probe_pong_receive`. Their direction describes the frame. Send duration includes the wait for the write slot. Receive duration is zero. A successful send confirms the local write. A successful pong receive confirms that the response matched a waiting probe. A rejected pong had no matching waiter.
The incoming `probe_pong_wait` phase reports a wait that ended without a matching pong. Its duration starts at the start of the ping write. A failed wait with reason `timeout` precedes session closure. A superseded ping send or pong wait with reason `timeout` indicates that recent traffic kept the session open despite the expired probe budget. A superseded pong send indicates that another reply was already queued.
The event includes no identifiers, endpoints, keys, tickets, or raw errors.

The built-in peer-session backend emits at most one `sync.reconnect_catchup`
summary at local `DEBUG` level per eligible session. The bounded local log
queue retains the event independently of telemetry. The remote log bridge
excludes it. The event carries only `result` and `duration_ms` in addition
to the log envelope. The duration is a non-negative decimal string, as in
the other structured pipeline logs. `result` is a fixed outcome
such as `requested`, `unsupported`, `no_candidate`, `already_received`,
`superseded`, `sync_disabled`, `policy_blocked`, `permission_denied`,
`timeout`, `session_ended`, `write_failed`, or `failed`. A requested result
means the session sent the control request. The
[local audit trace](local-audit-contract.md#reconnect-catch-up-evidence)
reports subsequent receive and application evidence. The summary excludes
candidate IDs, device IDs, addresses, source sequences, hashes, clipboard
contents, and raw errors.

The built-in peer-session backend also emits `sync.transfer` at local `DEBUG` level for each completed or failed P2P clip transfer. It uses the bounded local log queue even when telemetry is disabled and is excluded from the remote OTLP log bridge. Each entry includes `direction` (`outgoing` or `incoming`), `content_kind` (`text`, `image`, `files`, `mixed`, or `unknown`), `result` (`succeeded`, `failed`, or `cancelled`), `path` (`direct`, `derp`, `peer_relay`, or `unknown`), non-negative integer `declared_bytes`, `transferred_bytes`, `total_ms`, and `body_ms`. Outgoing entries also include `write_slot_ms` (session write-lock wait), `ack_ms` (wait for remote `clip_ack`), and optional `receipt_stage` (`remote_received`, `remote_discarded`, or `local_written`). Failed or cancelled entries include the finite `reason` category from [`internal/syncdiag`](../../internal/syncdiag/record.go). The event includes no identifiers, filenames, endpoints, content, or raw errors.

Engine emits `sync.peer_send` at local `INFO` level. It uses the bounded local log queue and stays outside the remote OTLP log bridge. Each entry carries the backend category, content kind, and `duration_ms` as a non-negative decimal string.

- `stage=queue` measures time from enqueue and reports `started`, `cancelled`, or `superseded`.
- `stage=route` measures time from the start of the queue worker. It reports the selected `lan_direct`, `p2p`, `relay`, or `hybrid` route and a finite decision reason, such as `local`, `no_direct_session`, `progress_stall`, or `slow_progress` for sustained low throughput.
  - For ordinary targets evaluated by local route selection, `lan_result` and `lan_ms` describe connection setup before the selected route. Time is a non-negative decimal string in milliseconds. For a readiness race, measure the wait for the LAN decision, excluding the remaining P2P wait and payload transfer. A skipped or sub-millisecond check can report zero. No extra connection attempt is made for diagnostics.
  - `no_candidate` means the target had no eligible LAN candidate in this selection. `peer_faster` means the competing P2P check completed successfully while the LAN reply was still pending. It does not establish LAN failure. `probe_timeout` means the readiness budget expired. `connection_lost` means the chosen LAN primary was no longer available or its stream check failed. An aborted check can report `cancelled`. A successful check reports `connected`. Preserve this result when another route takes over.
  - LAN eligibility results are `disabled`, `unsupported`, `no_listener`, `no_candidate`, `candidate_expired` and `not_authorized`. Endpoint and dial results are `endpoint_invalid`, `dial_busy`, `endpoint_closed`, `no_subnet`, `tcp_refused`, `tcp_timeout`, `tcp_failed`, `tls_identity`, `tls_failed`, `confirmation_failed`, `mixed_failure`, `attach_failed` and `connected`. The category `tls_identity` includes protocol, certificate count, validity and pin verification failures. A successful candidate wins. Different failures across all attempted addresses yield `mixed_failure`. A connection does not establish delivery.
  - When initial selection checks the P2P session, `initial_p2p_path` reports `direct`, `derp`, `peer_relay` or `unknown`. For an unknown path, optional `initial_p2p_detail` reports a changed session or network generation (`session_changed`), a missing last write (`no_write`), a last write older than 30 seconds (`stale`) or an inactive peer with a recent write (`inactive`). A stale observation does not establish a disconnection. Route records retain this initial snapshot even when a bounded send check recovers a direct path or preflight selects another session. Consult the target audit for the path reported on dispatch. Absent fields do not imply failure.
- `stage=first_progress` reports once per target when the sender first observes increasing receiver bytes or a verified commit receipt. It measures time from the start of the queue worker. `reason` is `receiver_bytes` or `remote_receipt`. Chunk continuation can observe increasing ciphertext bytes before a complete chunk is verified. The route can be absent when a queried receipt leaves the delivering route unknown.

- `stage=submission` records a mobile extension history resend that failed or did not queue a transfer. It reports the submission outcome, optional stable error code and elapsed time. Without a selected worker the backend is `none` and the content kind is `unknown`.
- `stage=failure` records a failed, cancelled or discarded peer target at worker completion. It includes elapsed time since worker start, the result and, when known, the stable error code, route and initial route observations. The code `lan_unreachable` remains visible even when route selection never succeeded.

Peer send logs carry categories and timings without device identifiers, addresses, filenames, paths, credentials, payloads or raw error messages.

The shared HTTP relay client emits `sync.relay_send` only to local logs. It records failures at `WARN` and successes or cancellations at `DEBUG`. Successful chunk-level steps are recorded for the first chunk only. The bounded local queue controls retention independently of telemetry.

- `relay_step` is `transfer_create`, `transfer_create_http`, `upload_grant`, `storage_url`, `object_put`, `chunk_commit`, or `transfer_cleanup`. The `upload_grant` step covers inline grants and grants requested from Relay. The `storage_url` step checks the grant method and URL before `object_put` performs the request. The `chunk_commit` step reports the separate Relay call made after an accepted PUT.
- For a reserved transfer, a successful `transfer_cleanup` records recognized sender cancellation. The Worker may have recorded a pre-cancel or finalized an existing reservation. The event does not prove a refund or report a balance delta.
- `result` is `succeeded`, `failed`, or `cancelled`. A failure or cancellation can carry a `relay_code`. The allowed codes are `invalid_argument`, `permission_denied`, `not_found`, `conflict`, `limit_exceeded`, `resource_exhausted`, `unavailable`, `invalid_storage_url`, `dns`, `timeout`, `tls`, `address_blocked`, `redirect_blocked`, `cancelled`, `auth_unavailable`, and `invalid_response`.
- `http_status` is an optional decimal string from `100` to `599` for a failed HTTP response or an observed create HTTP attempt.
- A successful inline-frame request can include `inline_result` in the local debug `transfer_create` record. Only `inline`, `direct` and `presigned` are allowed. This describes storage acceptance, not receiver acknowledgement.
- With debug logging enabled, `transfer_create` includes decimal microsecond durations. `queue_us` runs from scheduling the Relay job to entering its sender. `prepare_checks_us`, `prepare_open_us`, and `prepare_encrypt_us` cover sender checks, opening content, and preparing the encrypted envelope. `request_build_us`, `request_http_us`, and `response_decode_us` cover request construction, HTTP through response headers, and bounded response decoding. `duration_us` measures the create call. `auth_refresh_us` reports any access-key refresh inside `request_http_us`.
- A `transfer_create_http` record at `DEBUG` reports each HTTP attempt. `http_attempt` is `1` or `2`. `duration_us` runs through receipt of response headers or an HTTP failure. When one connection acquisition is observed, `before_get_conn_us` and `get_conn_us` measure the time before and during acquisition, and `connection_reused` says whether the connection was reused. The observed `dns_us`, `tcp_us`, and `tls_us` intervals can overlap acquisition and are omitted when the connection was reused. `request_write_us`, `response_wait_us`, and `response_headers_us` end at request write completion, the first response byte, and complete headers. Stages with missing or unordered endpoints are omitted. `connection_count` reports repeated connection acquisitions without combining their timings.
- A create response from official Relay can include `relay_ray`, the validated lowercase hexadecimal portion of its Cloudflare Ray ID, in local timing records. An `address_blocked` failure carries `blocked_ip` when the storage address check rejected an IP literal or a DNS result. This field contains one canonical IPv4 or IPv6 address with no port or IPv6 zone. These fields stay in local logs and user-exported diagnostic archives. Relay events omit device and transfer identifiers, hostnames, URLs, keys, tickets, content, response bodies, and raw errors.

The shared HTTP relay client and Engine emit `sync.relay_receive` only to local logs. Failures use `WARN`. Other outcomes use `DEBUG`.

- `relay_step` is `sse_connect`, `sse_heartbeat`, `sse_disconnect`, `sse_decode`, `transfer_announced`, `transfer_single_ready`, `chunk_ready`, `mailbox_poll`, `assembly_admit`, `download_chunk`, or `download_inline`. The client records receipt of `: keepalive` comments and reports the elapsed time since the last heartbeat on stream end, when available. For a download, the first attempt has start and outcome records. Later attempts record failures and cancellations. `download_inline` records the outcome of using the live grant.
- `result` is `started`, `succeeded`, `failed`, `cancelled`, `closed`, `accepted`, `rejected`, `duplicate`, `ignored`, or `catch_up`. The `chunk_ready` step records notifications for the first chunk, notifications that require a mailbox poll, and notifications with missing fields. `relay_code` accepts the send codes and the receive-specific codes `eof`, `stream_read`, and `policy`.
- `relay_trigger` is `startup`, `reconnect`, `chunk_ready`, or `manual`. The `manual` value identifies an explicit Relay refresh. When a refresh joins a pending mailbox query, the record can retain that query's trigger. A successful mailbox poll can include `transfer_count` as a decimal string in the range `0` to `65535`. A disconnect can include `heartbeat_age_ms` as a non-negative decimal string. The HTTP status and privacy rules are the same as for `sync.relay_send`.

`WithAttrs`、`WithGroup` 和每条 Record 的属性必须经过同一筛选。
分组属性不得绕过白名单。只按规定的平面字段导出，未知分组或字段直接丢弃。
在调用任意 `LogValuer`、字符串转换或编码前拒绝未允许的类型。
Only the validated fields and values specified in this section are accepted.
不得把任意对象、第三方 `error`、插件 stdout/stderr、Lua 文本或用户通知传给远程桥接。
本机也不得借错误日志输出原始配置文本或非法配置值。现有宿主 Logf 调用映射为固定事件和等级，不根据自由文本推断严重程度。

编码后的单条日志最多 8 KiB。超限整条丢弃，不截断 JSON，不截断秘密后继续输出。
最终导出 Body、属性及 Resource 必须再次校验。固定字段字符串最多 256 字节。
远程 logs 关闭时不得创建有后台网络活动的日志 exporter。

### 4.2 等级与输出分支

等级只接受小写 `debug`、`info`、`warn`、`error`。
两个输出使用独立的动态门槛。组合 Handler 的 Enabled 是两个有效输出的逻辑或。
Handle 对两个输出分别判断。派生 Logger 共享控制器，不复制过期等级。
本机 error、远程 debug 的配置不得提前丢弃远程可接纳的 debug 记录。

等级只影响后续接纳。调整等级不清理已接纳队列，也不补回过去记录。
上传开关停用则执行第 7 节的取消与丢弃语义。

## 5. 持久配置与凭据

```toml
[logging]
level = "info"

[telemetry]
enabled = true
# endpoint = "https://collector.example.com"

[telemetry.logs]
enabled = true
level = "warn"

[telemetry.metrics]
enabled = true

[telemetry.analytics]
enabled = true

[telemetry.traces]
enabled = true
```

以上是本次默认值。`telemetry.enabled && telemetry.logs.enabled` 决定远程 logs 的请求开启状态。
`telemetry.enabled && telemetry.metrics.enabled` 决定 metrics 的请求开启状态。
`telemetry.enabled && telemetry.traces.enabled` controls trace admission.
`telemetry.enabled && telemetry.analytics.enabled` controls product events. Actual export also requires successful initialization; requested enabled does not prove delivery.

等级、总开关和信号开关热更新。endpoint 修改需重启。
endpoint 是不含用户信息、查询串和 fragment 的 HTTPS 基地址，不接受信号路径。
The base path accepts empty, `/`, `/i`, or `/i/`; exporters append `/v1/logs`, `/v1/metrics` and `/v1/traces`. An absent deployment endpoint is allowed so developer builds remain usable; signals report `not_configured`. An explicitly malformed endpoint is invalid even when upload is disabled.
本机测试使用显式开发装配允许 HTTP loopback，发行 TOML 没有不安全传输选项。
HTTPS loopback 可用于与发行配置完全相同的验收路径。

当前运行 endpoint 固定为进程启动时的值。更改后通过既有 restart_required 展示。
停用再启用继续使用启动时的值。启动时无 endpoint 的进程，新增 endpoint 后必须重启才能上传。
在此之前信号状态保持 degraded，安全错误码为 `restart_required`。
配置查询展示已接纳的持久配置，不表示待重启 endpoint 已经运行。

Host-controlled injection supplies exporter credentials. OTLP uses `Authorization: Bearer`; the pinned PostHog Go SDK uses its standard `/batch/` API with the ingestion token in the JSON `api_key` field. Tokens never enter query strings or diagnostics.
Release assembly may embed the approved ingestion-only `phc_` project token. Developer builds without deployment metadata do not guess a region or destination. Unauthenticated pathless Collectors remain supported; PostHog paths and product events require an ingestion token.
本次不新增凭据 CLI、普通环境变量、TOML token 键或系统凭据存储界面。
Only the ingestion-only project token may be distributed. Personal, secret and query/admin API credentials remain prohibited. The release token is bound to the exact release endpoint; an endpoint override never forwards it to another destination.
令牌按每次信号初始化读取，运行时轮换通过停用再启用生效。读取失败使该信号降级，不回显令牌或底层错误。
查询只返回 `credential_configured` 布尔值。不得输出请求头。

Exporter 必须显式设置 endpoint、协议、TLS、头部、超时和资源。
`OTEL_*` 环境变量不得改变上传开关、目的端点、凭据、采集范围或 Resource。
禁止自动 Resource detectors，禁止 HTTP 重定向。不得把 Authorization 转发到其他端点。
SDK 版本固定后必须验证其环境变量优先级和 HTTP 客户端行为，不能凭默认值推定满足本契约。

## 6. 临时等级覆盖与本机 API

### 6.1 控制语义

每个 target 最多一个覆盖，最新接纳的设置替换旧覆盖。
target 只接受 `local`、`remote`；等级取值见第 4 节。
duration_seconds 必须是 1..3600 的 JSON 整数。零、负数、小数、字符串及 null 均非法。
CLI `--for` 默认为 `15m`；解析结果必须是同一范围内的整秒。

覆盖不落盘，重启清除。覆盖期间配置更新 configured_level，覆盖仍决定 effective_level。
到期或 reset 恢复最新合法配置。旧覆盖的定时器不得清除新覆盖。
配置更新、覆盖设置、清除、过期和查询按控制器接纳顺序串行化。
到期使用单调时钟，每次日志等级判断与状态查询前重新检查；定时器只用于及时通知。
挂起恢复后须在接纳下一条日志前检查。expires_at_ms 仅为墙上时间的显示值。

### 6.2 HTTP

所有 API 只使用现有私有本机 socket，不新增 TCP 监听。

| 方法与路径 | 输入 | 成功响应 |
|---|---|---|
| `GET /v1/diagnostics/log-level` | 无 | 200，LogLevelState |
| `PUT /v1/diagnostics/log-level` | `{ "target": "local", "level": "debug", "duration_seconds": 900 }` | 200，更新后的 LogLevelState |
| `DELETE /v1/diagnostics/log-level?target=local` | target 必填 | 200，更新后的 LogLevelState；无覆盖也成功 |
| `GET /v1/diagnostics/telemetry` | 无 | 200，TelemetryState |

PUT 的三个字段全部必填。拒绝未知字段、重复字段、多个 JSON 值、非对象正文和超过 4 KiB 的正文。
DELETE 拒绝缺失、重复或非法 target。非法输入返回 400，复用现有 `{ "error": "固定安全说明", "reason": "invalid_argument" }` 错误结构，不改变状态。
这里的 reason 使用稳定诊断错误码，不沿用配对专属分类。无需改变其他 API 的错误结构。
关闭过程中的控制请求返回 503，reason 为 `unavailable`，不得阻塞到遥测 flush 完成。

LogLevelState 示例：

```json
{
  "local": {
    "configured_level": "info",
    "effective_level": "debug",
    "source": "override",
    "expires_at_ms": 1794226500000,
    "dropped_records": 0
  },
  "remote": {
    "configured_level": "warn",
    "effective_level": "warn",
    "source": "config",
    "expires_at_ms": null,
    "dropped_records": 0
  },
  "telemetry_enabled": false,
  "remote_logs_enabled": false
}
```

`telemetry_enabled` 是已生效的总开关；`remote_logs_enabled` 表示远程 logs 的接纳入口已开启。
初始化失败、停用及初始化中均不能返回 remote_logs_enabled=true。已就绪组件因导出失败而降级时，仍可保持接纳。
dropped_records 是该日志输出已确认丢弃的记录总数，按进程累计。

TelemetryState 的固定结构：

```json
{
  "configured_enabled": false,
  "effective_enabled": false,
  "restart_required": [],
  "credential_configured": false,
  "logs": {
    "requested_enabled": false,
    "state": "disabled",
    "last_error_code": null,
    "dropped_records": 0,
    "export_failures": 0
  },
  "metrics": {
    "requested_enabled": false,
    "state": "disabled",
    "last_error_code": null,
    "dropped_records": 0,
    "export_failures": 0
  },
  "analytics": {
    "requested_enabled": false,
    "state": "disabled",
    "last_error_code": null,
    "dropped_records": 0,
    "export_failures": 0,
    "pending_records": 0
  },
  "traces": {
    "requested_enabled": false,
    "state": "disabled",
    "last_error_code": null,
    "dropped_records": 0,
    "export_failures": 0
  }
}
```

state 只接受 `disabled`、`starting`、`active`、`degraded`、`stopping`。
active 表示本机组件就绪，不表示 Collector 已收到记录。
网络导出失败使 state=degraded，但已就绪的接纳入口可保持开启并接受有界记录；下次导出成功恢复 active。
初始化失败的 degraded 没有接纳入口。日志 API 的 remote_logs_enabled 以入口实际状态为准。
effective_enabled 表示总开关已应用，不表示所有信号健康。
restart_required 是待重启键名数组，当前只允许 `telemetry.endpoint`。
`last_error_code` accepts the exporter categories in section 3 plus `initialization_failed`, `restart_required`, `not_configured`, and `identity_unavailable`. Healthy state uses null. The `analytics` object includes the same signal state fields plus `pending_records`, bounded to 0..1024. It exposes no installation identifier.
查询不返回 endpoint、凭据、请求头、原始错误或日志正文。
本机计数独立于 metrics 是否上传，不能从可能丢失的远程 metrics 反推。

状态变化发布既有宿主事件形状的 `diagnostics` 失效通知。Peer 和 Info 均为空。
事件不携带 DTO 或正文；消费者重新查询。逐条日志、逐次计数和每次导出不发送事件，避免事件洪泛。
事件仅在配置/覆盖变化、过期及信号 state 转换时发送。

### 6.3 CLI

```sh
unic dev logs level
unic dev logs level debug --for 15m
unic dev logs level debug --target remote --for 15m
unic dev logs level reset
unic dev logs level reset --target remote
unic dev diagnostics telemetry
```

`--target` 默认为 local。level 无位置参数时查询两个目标。
没有服务运行时，CLI 按[本地服务契约](local-service-contract.md#service-lifecycle)启动临时服务并在命令结束后停止；独立服务和桌面服务只被借用，不会被停止。
临时服务下，带 `--for` 的设置命令持有该服务直到自己创建的覆盖到期、被 reset 或被更新的覆盖替换（比较 `expires_at_ms`），并在 stderr 提示持有时长；覆盖不会比临时服务活得更久。持久服务下命令在接受后立即返回。
较早命令的退出不得撤销较新命令创建的覆盖。
设置和 reset 返回与查询相同的状态信息。CLI 不直接写 TOML，不读取日志目录来推断状态。
本次不增加日志正文读取或远程开关修改命令。持久配置仍通过既有配置入口修改。

## 7. 生命周期、资源与停用屏障

### 7.1 资源上限

| 项目 | 上限或初始参数 |
|---|---|
| 本机日志待处理队列 | 1024 条，每条编码不超过 8 KiB |
| 远程日志待处理队列 | 1024 条，每条编码不超过 8 KiB；所有串联队列合计计算 |
| 业务 metrics 待处理队列 | 1024 条固定字段诊断，不持有 context 或业务对象 |
| 远程日志单批/批处理等待 | 128 条 / 5 秒 |
| Metrics 导出周期 | 60 秒 |
| 单次导出超时 | 3 秒，首版关闭 exporter 内部重试 |
| 正常退出总关闭预算 | 2 seconds shared by logs, metrics and analytics，不分别叠加 |
| 本机文件 | `$UNIC_HOME/logs/`，目录 0700、文件 0600；受系统权限能力约束 |
| 本机日志保留 | 轮转文件及当前文件合计不超过 20 MiB；最长 7 天 |
| 单个轮转分段 | 最多 4 MiB；写入前回收旧段；旧文件按创建时间回收 |

异步队列容量以组件实际总保留量核算。不得给自建队列和 SDK 队列各分配 1024 条后宣称符合上限。
单批、编码缓冲和正在处理的记录须另计入内存测量，不把队列条数当作完整字节上限。
磁盘回收由输出 worker 执行，写入前及至少每小时执行一次；进程未运行时不承诺主动清理。
旧文件回收失败时停止写新记录并降级，不继续突破上限。不删除日志目录外的文件，不跟随符号链接逃逸私有目录。
本机输出失败时仍保留状态查询及累计丢弃计数；错误报告不得递归写入失败的输出。

### 7.2 停用

1. 控制器关闭相应信号的接纳入口，并使旧 generation 失效。
2. 关闭导出入口，取消在途请求及重试。
3. 丢弃旧 generation 队列；metrics 同时丢弃旧聚合器。
4. 确认旧 worker 不会再次发起请求，再将配置应用标记为完成。

配置“停用已生效”的状态是上述屏障完成后的状态。重新开启必须在旧 generation 屏障后执行。
不得使用会 flush 旧队列的默认 Shutdown 路径代替停用。
已经发出的请求和接收端收到的数据无法撤回。
停用成功后不得再发起对应信号的请求，包括重试与后台初始化请求。
仅修改日志门槛不执行停用屏障，也不丢弃旧队列。
Disabling the master switch stops all three remote signals. Local logging continues at its independent threshold.

正常退出允许在独立的 2 秒总预算内尝试 flush，再取消并释放资源。
遥测不能延长业务资源的关闭预算。强杀不承诺 flush。
反复启停不得泄漏 Provider、worker、timer、HTTP 连接或文件句柄。

### 7.3 丢弃计数

每条记录对每个输出最多计一次丢弃。两个日志输出分别计数。
已过滤的记录从未被接纳，不计丢弃。
停用丢弃队列时计 `disabled_discard`；不可导出的编码记录计 `oversize`；队列拒绝计 `queue_full`。
日志最终导出失败时按该批记录数计 `sink_failed`，不按每次 HTTP 重试重复计数。
Metrics 导出失败增加 export_failures，不把同一累计点反复计成丢弃记录。
Metrics 的 dropped_records 只统计入口记录丢失及停用时未处理队列记录，不声称计量未上传聚合增量。
SDK 内部队列必须提供可验证的拒绝计数，或由适配层接管唯一的有界批处理入口；不得静默漏计却声称计数完整。
具体实现以固定 SDK 的公开扩展点为准，不依赖其私有字段或日志文本。

## 8. 隐私与远程 Resource

Resource 只允许 `service.name`（固定枚举：`unicd` 或移动端 `unic-mobile`）、`service.version`、`os.type`、`host.arch`。
构建版本只能来自发布元数据，开发版本使用固定 `dev`，不能填本机路径或脏工作区摘要。
OS 与架构使用构建平台的有限值。禁止默认探测主机名、用户名、进程参数、环境变量和安装路径。
OTLP 使用标准协议版本；本次不修改 wire、插件 RPC 或数据库业务协议。

以下数据禁止进入日志、业务诊断和远程 Resource/属性：正文、摘要、预览、HTML、内容 hash、文件名、文件路径、设备名、设备 ID、指纹、公钥、配对码、地址、票据和传输凭据。
The `blocked_ip` exception in section 4.1 applies only to local relay logs and their user-exported archives.
此外，远程禁止原始 URL、查询串、SQL、请求/响应正文、第三方错误和任何任意自由文本。
稳定 Code 和有限枚举在产生处确定，适配层再次校验。Collector 脱敏不能代替客户端过滤。
诊断 API 只提供安全状态。既有配置 API 的路径字段沿用既有契约，不复制到诊断 API。

## 9. 验收要求

以真实 `unic`/`unicd` 多进程和可控 OTLP 接收端验证本契约。
测试先定义场景，再实施功能。不在实现后补写单元测试。
不使用内存 exporter 的通过结果代替 OTLP/HTTP 或真实进程证据。
隔离测试如确实必要，必须先记录全部相关失败方式，并说明 E2E 不能覆盖的原因。

验收必须保存来源身份、二进制摘要、构建参数、配置摘要、准确命令、退出码、脱敏请求时间线、解码后的 OTLP 数据、断言报告和重放入口。
场景、通过标准和验收工件结构以[执行计划](../exec/0014-client-observability-otlp.md)为准。
未实现、未运行、未通过和原生验收未授权必须分别登记。文档检查通过不代表本契约已实现。


## 10. PostHog product events

The service owns the sole SDK instance and analytics identity for a profile. Desktop registration may include a 16-character alphanumeric `launch_id`, generated once per adapter process and omitted after the first ready acknowledgement. The service retains only the last ready launch key in memory; no launch key enters an event, log, metric or ordinary diagnostics output.
`engine.Options.ProductEvents func(context.Context, ProductEvent)` is an optional nonblocking callback.
It uses public Engine/std-library types only. Panic is isolated; no caller context or business object is retained. Callbacks run outside `e.mu`, but lifecycle/commit guards may remain held; callbacks must not call Engine methods or wait for lifecycle work.
The adapter validates finite names and properties before SDK enqueue and filters serialized properties again after SDK enrichment. The SDK system-context cache is warmed on the lifecycle/control path, so the first business enqueue performs no OS detection I/O.
It does not install SDK request-context middleware, identify users, alias identities, poll feature flags or capture exceptions.

| Event | Authoritative emission boundary |
|---|---|
| `app_started` | Successful service startup (`product=cli`), first ready for a pending Desktop process launch (`product=desktop`), or successful mobile Engine startup (`product=mobile`). A local launch key suppresses repeated ready calls and same-process reconnects; the client clears its pending key after acknowledgement. Mobile app extensions (`extension_mode=true`) sharing the app group profile activate analytics without emitting `app_started`. |
| `pairing_completed` | Successful atomic approval changes an untrusted device to trusted. Approval failure, pending requests and reconnects do not emit it. |
| `history_applied` | A successful, non-dead application ticket with `ApplyHistoryRequest.UserRestore=true`. Duplicate apply reports do not emit again. Action application sets UserRestore false. |
| `manual_send_completed` | One explicit send operation reaches a terminal outcome across all targets. A submission with no operation emits `skipped`, its commit failure, or `failed` with the sync error code when commit succeeded but sync admission failed. Automatic observations, Action dispatch and restore-triggered synchronization are excluded. |
| `action_completed` | The unique idempotent Action submission finishes execution/commit. An apply failure after that commit does not change its execution result. |
| `daily_active` | Coalesced to at most one event per analytics identity and UTC day on genuine usage: a committed real clipboard observation (`ObserveClipboard` change, excluding `baseline`, `unchanged`, `empty`, and `echo`), or any valid `pairing_completed`, `history_applied`, `manual_send_completed`, `action_completed`, or `remote_content_applied` event. Idle process startups (`app_started`) never emit `daily_active`. Uses a private `analytics-active-day` high-water marker with the same persist-before-enqueue, rollback, and disable-cleanup semantics as `remote_content_applied`. |

The public ProductEvent has `Name`, `Product`, `Result`, `Code`, `ContentKind`, `ActionCategory` and `SourceKind`.
Allowed names are the six entries above plus `remote_content_applied` from section 11. Product is `cli`, `desktop`, or `mobile` (empty maps to the host's active default product: `cli` on `unicd`, `mobile` on `unic-mobile`).
Result accepts empty, `succeeded`, `failed`, `cancelled`, `superseded`, `partial`, or `skipped`.
Code uses the existing safe Engine code vocabulary; content category uses the existing diagnostic content vocabulary.
Action category is empty, `builtin`, or `external`. No plugin/action key is exported.
Common properties are schema version 1, published component version (or dev), OS and architecture. `product` identifies the emitting component: service completions use `cli`; only adapter startup uses `desktop`; in-process mobile Engine startup and completions use `mobile` (distinguished by `os=ios|android`). It does not assert which UI originated a service action.
The SDK processing flags are always `$process_person_profile=false` and `$geoip_disable=true`.
No device identity, content, search term, path, target list or business request/operation identifier enters an event.
An event UUID is SDK-generated delivery metadata, not the business request identity.

### 10.1 Identity and disable lifecycle

After Engine acquires the profile lock, effectively enabled analytics may create `$UNIC_HOME/analytics-id`.
The identifier is a random 128-bit value written atomically with mode 0600.
No identifier is created when deployment credentials are absent or analytics is disabled.
The identifier persists across enabled restarts. Desktop does not receive it through IPC.

Master disable or analytics disable closes admission, cancels delivery, discards SDK work and waits for SDK cleanup.
The service invalidates and removes the identifier. Startup with a false setting performs the same cleanup before any analytics initialization.
A failed unlink leaves an invalidation marker where possible; re-enable never treats that marker as an identifier.
Identity errors degrade analytics with `identity_unavailable`; they do not select device identity or a shared fallback.
Read operations reject nonregular identity files and use `os.Root` to prevent profile escape.
Deletion removes a symlink itself and does not change its target.
Re-enable generates a new identifier and never replays disabled-period activity.
Previously transmitted data cannot be retracted by changing local settings.

### 10.2 SDK resource and transport bounds

The pinned SDK is `github.com/posthog/posthog-go v1.42.0`.
A single admission counter caps all retained events across SDK queues, partial batches and in-flight batches at 1024.
SDK settings use a message queue of 896, a prepared-batch queue of 1, batches of at most 64 and a five-second interval.
An encoded transmitted event is at most 2 KiB. Requests time out after three seconds and do not retry.
Response reads are capped at 4 KiB. The transport only accepts the configured origin and `/batch/` without a query, so redirects and ancillary SDK destinations cannot receive credentials.
SDK debug/error output is suppressed because it may contain arbitrary HTTP details.
Delivery failures and queue refusal update safe loss counters; pending records are exposed in diagnostics.
A cancelled transport precedes the SDK's flushing Close path during disable. All four signals share one two-second normal exit budget.

### 10.3 Release metadata

`tools/package` reads `UNIC_POSTHOG_HOST`, `UNIC_POSTHOG_PROJECT_TOKEN`, and optional `UNIC_PRODUCT_VERSION` at build time.
Host and token must be supplied together. Host selects the exact US or EU Cloud ingestion origin.
The tool rejects non-ingestion tokens and records only the host, version and credential-presence boolean in its manifest.
These are build inputs, not runtime environment overrides. Tokens are extractable from distributed binaries and provide no client authentication guarantee.
The daemon binds the compiled token to the compiled OTLP base, ending in `/i`.
A custom endpoint needs separately controlled host credential injection; no TOML token key or token CLI is added.

Disable all uploads with:

```toml
[telemetry]
enabled = false
```

Disable only events with:

```toml
[telemetry.analytics]
enabled = false
```

Both changes hot reload. Invalid edits retain the previous valid settings.
Local process acceptance does not prove Cloud ingestion, project Metrics availability or native UI acceptance.

## 11. Tailcat sync diagnostics (0020)

The built-in assembly uses `internal/syncdiag.Observer`. Records contain an internal
collection epoch, finite categories, durations and nonnegative byte counts only.
The epoch is local admission metadata and never a metric attribute. External plugin
RPC and Engine transport options do not change. Observer panic is isolated.

Connection phases are `network_start` / direction `none`, `dial` / `outgoing`, and
`identity_handshake` / `incoming|outgoing`. Results are `succeeded|failed|cancelled|pending|rejected`.
A completed pending/rejected handshake is not an admitted session. Error reasons are
`timeout|cancellation|unavailable|invalid_address|unusable_credentials|identity_mismatch|protocol_mismatch|permission_rejection|remote_close|io_failure|local_stop|suspension|revocation|state_replacement|unknown`.
Only typed errors and local lifecycle decisions select a reason. No string matching.

| Instrument | Unit | Labels | Maximum reachable series |
|---|---|---|---|
| `unic.sync.connection.attempts` | `{attempt}` | phase,direction,result | 20 |
| `unic.sync.connection.duration` | `s` | phase,direction,result | 20 |
| `unic.sync.connection.errors` | `{error}` | phase,reason | 45 |
| `unic.sync.session.ends` | `{session}` | reason,expected | 15 |
| `unic.sync.session.duration` | `s` | expected | 2 |
| `unic.sync.session.observed_time` | `s` | none | 1 |
| `unic.sync.recovery.ends` | `{episode}` | result | 3 |
| `unic.sync.recovery.duration` | `s` | none | 1 |
| `unic.sync.recovery.pending` | `s` | none | 1 |
| `unic.sync.path.samples` | `{sample}` | direction,path | 8 |
| `unic.sync.path.transitions` | `{transition}` | from,to | 6 |
| `unic.sync.path.upgrade_duration` | `s` | none | 1 |
| `unic.sync.transfer.bytes` | `By` | direction,result | 6 |
| `unic.sync.transfer.size` | `By` | direction,content_kind | 10 |
| `unic.sync.transfer.duration` | `s` | direction,result,start_path,size_class | 144 |
| `unic.sync.remote_applications` | `{application}` | none | 1 |

Time histograms use `.001,.005,.01,.025,.05,.1,.25,.5,1,2.5,5,10,30,60,120,300,900,3600` seconds.
Size histograms use `0,1024,65536,1048576,16777216,67108864,1073741824,4294967296` bytes.
Size classes use binary boundaries: `empty|le_64k|le_1m|le_16m|gt_16m|unknown`.
Transfer results are `succeeded|failed|cancelled`. Direction is `incoming|outgoing`.
All new instruments retain the existing 1024-series cap. Invalid records increment
`invalid_record` and create no label. Unknown errors become `unknown` before export.

An admitted session has one terminal claim. Local stop, suspension, revocation and
duplicate replacement are expected. EOF alone means remote_close. Connected exposure
is monotonic session time inside the current metrics epoch. Re-enable resets baselines.
An unexpected terminal starts one recovery episode only for a still eligible peer.
Repeated dial failures share that episode. Admission in either direction recovers it.
Loss of eligibility abandons it; stop or collection epoch replacement interrupts it.
No disabled-period time or cross-process duration is replayed. A crash can lose a final
observation. Pending ages are interval samples, not successful recovery durations.

A service-owned collector samples every 10 seconds while sessions or recoveries exist.
Its worker is the existing metrics generation worker; it performs no active probes.
Transfer-start paths use only its cached sample, at most 10 seconds old. Unsupported
outgoing status is unknown. Incoming tcnet status maps the connection's virtual
remote IP using v0.7.0's ULA /48 plus the first 80 node-key bits. Status lacks
TailscaleIPs in this revision. Ambiguous key-prefix matches remain unknown. Active status requires LastWrite within 30
seconds and a nonfuture timestamp. Measure age on the same monotonic clock conversion as LastWrite for both directions. A valid CurAddr wins over Relay, then PeerRelay,
then a configured relay with fresh active status. Missing or ambiguous mapping is unknown.
Unknown breaks transition continuity. Upgrade timing starts at the first DERP sample
in a continuous known sequence, has up to 10 seconds sampling uncertainty, and excludes
sessions first seen direct. Start-path labels do not describe every payload packet.

Declared authorized/admitted size is recorded once before body I/O. Bytes count actual
successful payload writes/reads, including partial failure and admitted-body draining.
Control headers, rejected-body draining and network overhead are excluded. Body duration
runs from the first payload I/O start to the last payload I/O completion; storage after
that completion is excluded. An empty body records zero bytes and zero duration. Receive
success requires the Engine's accepted completion, not just a complete body read.
A multi-target submission produces one transfer per target. No receiver ACK is added.

### 11.1 Product value and daily admission

`ProductEvent.SourceKind` adds `local|remote|external|action|migration|unknown`.
`history_applied` classifies the selected stored origin when creating its application
ticket: local_system/explicit map to local; remote_device maps to remote. A retained
ticket preserves classification even if the history row is deleted later.
Successful explicit history application retains its existing per-operation frequency.

`remote_content_applied` is emitted only after successful accepted BeginApply receipt
completion for a remote device. BeginApplyHistory never emits it. Duplicate reports,
failed/dead tickets and external-channel receipts do not emit it. Each valid automatic
completion also increments `unic.sync.remote_applications` independent of analytics.
These signals describe clipboard availability and deliberate history retrieval; neither
proves paste, people, time saved or monetary ROI.

The analytics worker loads a private identity/day high-water marker before admission. Clock rollback does not admit a date at or before the marker. It coalesces
automatic-completion notifications in bounded memory. It writes and syncs a 0600 temporary
marker, then atomically renames it before SDK enqueue. The marker contains only analytics
identity epoch and UTC day. A failed marker read/write suppresses daily delivery and
increments sink_failed. It never blocks the business callback. Persist-before-enqueue
can lose the event if enqueue/delivery/crash fails. It is not replayed. A restart normally
suppresses same-day delivery. Disable waits for the worker and clears the marker before
identity rotation; stale markers cannot suppress a new identity. No history or peer
identifier, hash or content is persisted. Exactly-once hosted delivery is not promised.

Operational queries and value-cohort coverage limits are specified in the
[0020 decision](../decisions/proposed/0020-tailcat-sync-observability.md).

### 11.2 Query definitions, version 1

These are aggregation specifications. Hosted execution/publication remains a
separate acceptance layer. All numerator and denominator streams use the same
release, enabled-collection window and backend population. Export loss is visible
beside every result. Never join metrics with installation identifiers.

| Query ID | Definition | Required accompanying data |
|---|---|---|
| `sync-v1-dial-failure` | failed dial attempts / all completed dial attempts | cancelled dials shown separately; phase=dial only |
| `sync-v1-handshake-failure` | failed handshakes / all completed handshakes | pending/rejected/cancelled shown separately; never divide by dials |
| `sync-v1-disconnect-frequency` | unexpected session ends / (observed_time / 3600) | session exposure, not installation uptime; expected replacements excluded |
| `sync-v1-recovery` | p50/p95/p99 of recovered duration | pending-age distribution and abandoned/interrupted counts; no success-only outage claim |
| `sync-v1-passive-direct` | direct samples / (direct + derp + peer_relay samples) | unknown / all samples, direction coverage and 10-second cadence; not bandwidth share |
| `sync-v1-payload` | body duration percentiles by direction, result, start_path and size_class | declared size histogram and partial bytes; empty bodies excluded from throughput |
| `sync-v1-availability-dau` | distinct analytics identifiers with remote_content_applied per UTC day | telemetry coverage and daily persistence/export losses |
| `sync-v1-history-dau` | distinct analytics identifiers with history_applied and source_kind=remote per UTC day | explicit retrieval only; missing source_kind is unknown, not remote |
| `sync-v1-availability-D1-D7` | fixed day-D availability cohort active on D+1 or D+7 through the same availability event / day-D cohort | require complete UTC days through D+1 or D+7; exclude incomplete windows |
| `sync-v1-history-D1-D7` | same fixed cohort definition using successful remote history retrieval | do not mix event families or rotating identities |
| `sync-v1-history-reach` | distinct identifiers with remote history retrieval / distinct identifiers with remote availability in the same window | history-only recipients and telemetry loss make this coverage-limited, not a complete conversion funnel |

Availability/retrieval repeat use is installation retention, not people retention.
No query estimates pasted items, time saved or monetary ROI. Engineering ROI remains
an ordered cost/benefit assessment: failure stages first, passive-path coverage next,
payload attribution next, and independent availability/retrieval reach next. Reassess
resource and series cost before rollout. No per-retry product event is added.

The passive collector reads one transport snapshot per collection, then classifies
all incoming sockets against its private reduced map. It does not perform one full
status read per session. Session terminals carry their close-time collection epoch;
delayed cleanup after re-enable cannot create recovery from a disabled-period close.
The daily marker uses one reserved temporary filename. Startup and disable remove
that temporary, bounding crash residue and clearing old identity state.

## Desktop support reports

Desktop offers a separate **Share report** action in Diagnostics & Privacy
and on startup failure. A local preview, ZIP export, automatic telemetry,
startup and opening existing receipts never authorize a report upload.
This action requires no login. The user confirms each new snapshot.
iOS and Android offer the actions described below. The CLI and local
service expose no report upload action.

The [v1 schema](../../internal/supportreports/report.schema.json)
and [owner API](https://github.com/UniClipboard/uc-cloud/blob/adc45995b1c8afe194564df48545db51a5b10e1f/docs/DIAGNOSTIC_REPORTS.md)
define the wire format. This manual action may project the listed local
events, including recorded debug events, outside the automatic OTLP log
bridge. Keep all automatic telemetry switches and restrictions unchanged.
Select complete Engine records from the last 24 hours using the file
identity and snapshot bounds in section 12. Build a fresh object with the
Desktop platform, release version and build, disk source, coverage flag
and at most 10,000 events and 4 MiB. Filter names and fields by message.
Validate combinations and integer ranges. Order by UTC milliseconds with
stable source order for ties. Omit unknown events. Drop malformed lines
and mark incomplete coverage. Exclude archives, manifests, stacks, audit
records, clipboard data, raw errors, addresses including `blocked_ip`,
`relay_ray`, identifiers, paths, credentials and tickets. The connection
`path` enum describes only the transport. Empty reports cannot be sent.

- Show the recipient, 24-hour scope, record count, size, omissions, privacy
  exclusions and retention period in a single confirmation. Do not display
  individual events or raw JSON. Reject previews older than five minutes.
  Freeze the exact bytes for this foreground session only.
- Read the saved [network proxy](local-service-config-contract.md#network-proxy)
  before every POST (including retry), GET and DELETE from either entry point.
  The local service need not be running. If the profile cannot be read or
  validated, send no request. Never fall back to a direct connection when a
  manual proxy fails. Keep the report key inside the HTTPS request.
- Target only `https://reports.uniclipboard.app/v1/reports`. Reject redirects.
  Use no cookies, support credentials or user-selected destinations.
  After confirmation generate a fresh 32-byte random nonce. Persist the key
  privately before dispatch. Use `Authorization: Report <unix-seconds>.<hex>`
  for POST, GET and DELETE. No key or report enters application logs, exports
  or telemetry.
- POST has a 60-second deadline. A 201 or 200 needs a valid canonical ID and
  UTC receipt with a seven-day lifetime. Copy only the ID on explicit
  request. A support Agent with a valid reader key and gateway access can
  read any live report whose full ID it knows. The ID alone grants no access.
- A lost or invalid reply leaves an unconfirmed operation. GET can recover
  its receipt after restart. Only a definitive 404 permits one manual
  byte-identical retry with the original key in the creation window.
  A local proxy configuration error before dispatch preserves that retry.
  Once the request might have been sent, the retry is spent.
  Never retry on startup. Respect method-specific Retry-After delays.
- Persist deletion intent before DELETE. Suppress copy, upload and recovery
  for that operation immediately. Retain only the deletion action on
  uncertain completion. A 204 removes the local operation. GET and DELETE
  each have a 10-second deadline. Prune expired state on the next visit.
  Deletion cannot retract responses already released to support.

## iOS support reports

**Settings → Diagnostic logs → Share report** uses the same v1 limits, projection,
consent, owner API, recovery and deletion rules as Desktop. The shared client
uses the app's iOS release version and build. A preview briefly flushes local
logging before selecting disk records. If no eligible disk snapshot is
available, it may use complete records from the existing in-memory ring with
`source=memory` and `partial=true`. A flush timeout marks disk coverage
incomplete. The same field allowlist applies to both sources.

The host keeps the upload off its Engine queue. Closing the sheet or leaving
the active app cancels outstanding work and discards the sheet's preview and
retry state. A later visit reloads the private owner journal without making a
request. It offers explicit status checks and deletion for uncertain outcomes.
Owner records stay in the main app container outside the App Group and are
excluded from backup. iOS uses the Go host's default HTTPS transport. The
Desktop profile proxy contract applies only to Desktop. Extensions cannot
start report operations. Native ZIP export and telemetry consent remain
independent of report sharing.

## Android support reports

**Settings → Diagnostic logs → Share report** follows the [iOS report
rules](#ios-support-reports) for projection, preview, explicit upload,
retention, recovery and deletion. Use `platform=android`, the installed
version name and version code. The foreground app alone initiates actions.
The private `:sync` service serializes journal operations outside the Engine
queue. Keep owner records under `noBackupFilesDir` and send only summaries
and receipt fields to the UI. Dismissing the sheet, backgrounding the Activity
or losing the UI client cancels work and drops the session. A new session
must not reuse the previous preview or apply late results. Copy only a live
report ID on request. ZIP sharing, saving and telemetry stay independent.

## 12. Offline local log export

`unic dev logs export [--output FILE]` and Desktop diagnostic export call the
same internal Go implementation. The CLI command works before initialization
and while `unicd` is stopped. Desktop passes the active profile and the selected
file from the native save dialog. The shared exporter can produce an offline
archive and never starts a temporary service or accesses the system clipboard.
The CLI defaults to a unique UTC-timestamped
`unic-diagnostics-*.zip` file in the current directory and prints its absolute
path on success. `--output` selects a file, not a directory. An existing file or
symlink is never replaced. The destination parent must exist and must not be the
managed logs directory.

The ZIP archive contains only regular `logs/engine/segment-<positive UnixNano>.jsonl`
entries and `manifest.json`. The manifest has `format_version=1`, UTC creation time,
exporter build/platform identity (`service`: name, version, build number, OS and arch),
`service_snapshot` (`live` or `offline`), `engine_logs` counts and each log entry's
relative name, byte count and SHA-256. The exporter name is `unic` for CLI
archives and `unic-desktop` for Desktop archives. When an existing `unicd` socket
is reachable, the exporter makes a bounded, best-effort read-only query to include safe
`runtime` counts/capabilities and `diagnostics` (`telemetry`, `log_levels`) summaries;
if the service is stopped or unreachable, those fields are omitted and export still
succeeds offline. The archive never contains profile paths, raw config, credentials,
device names/identities, database, analytics identifier or clipboard data. It copies
existing sanitized log bytes without adding a second logging policy or exporting
remote metrics.

The exporter rejects symlinked logs directories, matching symlinks/nonregular entries,
segments larger than 4 MiB and retained input larger than 20 MiB. Source and output
operations use rooted handles; opened source identity must match its selected regular
file. Missing/empty logs fail without creating an archive. Unrelated files are ignored.
Archive and member permissions are private (0600 on POSIX).

Export streams one segment at a time with bounded copy buffers. Each selected file
has a fixed length: appends after selection are excluded. Rotation may remove an
unopened segment, which is skipped; an opened unlinked file remains readable. A
replaced/truncated/unreadable segment fails the export. On error/cancellation, remove
only the archive created by this command. Propagate archive/output close failures.

This is a best-effort snapshot of already-written bytes. It does not flush service
queues or claim an atomic cross-file view; the last JSONL record can be incomplete
if export overlaps its write. No new service endpoint or configuration key is added.

## 13. Sampled distributed, pipeline and mobile traces

The service (`unicd`) and the in-process mobile binding (`unic-mobile`) each own their TracerProvider, exporter and processor through `internal/observability`. The public `engine.Options.Tracer` hook uses standard-library and public Engine types only; `engine` gains no OTel dependencies. The exact endpoint and release credential binding in section 5 also applies to traces.
A trace-capable hosted destination must be independently verified before hosted acceptance; working logs and metrics do not establish trace capability.

### 13.1 Span topology

| Span | Kind | Start/end boundary | Parent |
|---|---|---|---|
| `unic.submission` | `internal` | Unique admitted explicit host submission (`host.commitExplicit`, mobile `CommitContent` / `CommitSharedItem` / `ResendHistoryItem`) through its terminal local result | New local root |
| `unic.observe` | `internal` | Admitted `ObserveClipboard` change that triggers a new submission through commit completion (`baseline`, `unchanged`, `empty`, `echo` and duplicate sequence retries create no span) | New local root |
| `unic.action` | `internal` | Unique admitted `RunAction` execution through completion (idempotent retries create no span) | New local root |
| `unic.commit` | `internal` | Unique Engine `runSubmission` commit execution (process, persist and dispatch) through local commit result | Same-generation `unic.submission`, `unic.observe`, `unic.action`, or new local root when invoked directly |
| `unic.sync.send` | `client` | Per-target sync send execution after dequeue through backend send completion | Same-generation `unic.commit` |
| `unic.sync.receive` | `server` | Inbound receive admission (`admitReceive`) through body read, verification, processing, persistence and publication (or early rejection/discard) | Valid remote W3C `traceparent` from `rpc.Clip` / `wire.Clip`, or new local root when absent or invalid |
| `unic.apply` | `internal` | Apply ticket creation (`BeginApply` / `BeginApplyHistory`) through `ReportApplyResult` or ticket invalidation (`cancelled`) | Same-generation `unic.sync.receive` for received `BeginApply`, or new local root for `BeginApplyHistory` and unsampled receives |

Import rejection before `CommitContent` can end `unic.submission` without a `unic.commit` child. Idempotent retries create neither duplicate roots nor duplicate `unic.commit` / `unic.action` spans. `unic.commit` ends before publication of `entry.done` so child timing remains contained within `unic.submission`, `unic.observe` and `unic.action`. Local host HTTP/socket headers (`traceparent`, `tracestate`, `baggage`) and socket metadata are always discarded.

### 13.2 Cross-device propagation

Cross-device propagation uses W3C Trace Context v00 `traceparent` only (`00-<32 lowercase hex trace-id>-<16 lowercase hex span-id>-<2 lowercase hex flags>`, with non-zero trace and span IDs). `tracestate` and `baggage` are never propagated or accepted.

- Outbound: `unic.sync.send` writes `traceparent` into optional `rpc.Clip.TraceParent` and built-in `wire.Clip.TraceParent` (wire version remains 1) **only when the local span is sampled** (`flags=01`). Unsampled traffic carries no propagation field (zero extra wire bytes).
- Inbound: the built-in session layer validates and sanitizes `wire.Clip.TraceParent` before RPC admission. Malformed or non-conforming peer `traceparent` values are silently dropped (treated as empty) and never reject a valid clip or break synchronization.
- External `peer_sessions` plugins may omit or forward the optional `traceparent` field on `rpc.Clip` without breaking protocol compatibility.

### 13.3 Attributes, sampling, bounds and lifecycle

Spans admit only finite allowlisted attributes (SpanLimits: at most 5 attributes, value length at most 64 bytes):

- `result`: `succeeded|failed|cancelled|superseded|duplicate|policy_filtered|rejected|deferred`
- `code`: optional finite public `api.Code` (unknown failures reduce to `internal`; omitted on `succeeded`, `duplicate`, `policy_filtered`, `superseded`)
- `backend`: optional `none|tailcat|external`
- `content_kind`: optional `text|image|files|mixed|unknown`
- `action_category`: optional `builtin|external` (for `unic.action`)

Failure (`failed`, `rejected`, `cancelled`) sets Error status with an empty description. There are no events, links, tracestate, arbitrary attributes or raw errors. Resource is strictly `service.name` (`unicd` or `unic-mobile`), `service.version`, `os.type` and `host.arch`. The final OTLP transport replaces Resource and strips Scope attributes before network I/O. Body, paths, addresses, identities, request IDs, tickets, credentials, plugin names and clipboard/source metadata are prohibited.

Sampling is `ParentBased(TraceIDRatioBased(0.01))`. Local children and remote receivers follow the parent decision when traces are enabled; a sampled remote parent produces a sampled `unic.sync.receive` and `unic.apply` on the receiving device under the same trace ID.
There is one nonblocking queue of 256 completed spans and a batch of at most 128.
The worker exports at batch capacity or every five seconds. The official HTTP exporter has a three-second timeout, no retries and no redirects. Synthetic E2E builds may link an internal sampling override; TOML and runtime environment cannot alter it. Queue pressure can independently drop spans and leave partial trees.
Local `TelemetryState.traces` uses the same SignalState schema as logs/metrics. It reports process-total dropped records, finite failures and current admission. Health metrics include the `traces` signal without changing existing signal values.

Disable closes admission, cancels in-flight export, discards queued/batched spans and waits for cleanup. Re-enable creates a new Provider/queue; old contexts (including retained receipt trace contexts) cannot enter it. Shutdown flushes concurrently with logs, metrics and analytics within the existing shared two-second budget. No disk backlog is created.

## 14. Host process resource and mobile power telemetry

Host process resource and mobile power metrics share instrumentation scope `unic.observability` (version `1`), the 1024-series cardinality cap per instrument, no exemplars, the 4-key Resource allowlist (`service.name`, `service.version`, `os.type`, `host.arch`), PostHog `/i` Delta temporality, pathless Collector Cumulative temporality, and the existing 60-second metrics collection and export cadence. No new OTel dependencies or OS probes enter public `engine/`.

### 14.1 Control, aggregation and disable semantics

- Desktop and service processes (`unicd`, `tray`, `gui`, `quick_panel`) reuse `telemetry.enabled && telemetry.metrics.enabled`. `unicd` remains the sole OTLP exporter (`service.name=unicd`). Desktop roles submit bounded (<= 1 KiB) samples over the owner-only local socket route `POST /v1/diagnostics/resource-sample` and stop all timers when metrics are disabled. `unicd --cli-temporary` skips resource sampling.
- Keep one-minute sampling for `service`, `tray`, `gui` and `quick_panel`. Every five minutes, report `unic.resource.cpu.time`, `unic.resource.window.time`, `unic.resource.cpu.utilization`, `unic.resource.memory.footprint`, `unic.resource.memory.go_heap`, `unic.power.wakeups` and `unic.power.context_switches` by their existing label sets. Sum counter increments and preserve every eligible histogram observation, including zero CPU utilization and brief spikes, with the boundaries in §14.3. Apply sleep and state exclusions before aggregation.
- For those roles, report the first `unsupported` observation and every `error` on the next regular tick. Count repeated `unsupported` observations separately per role and probe and report them hourly. A change ends the previous run. Recovery resumes valid measurements and a subsequent `unsupported` starts a new run. Never synthesize a measurement or an `ok` status point.
- Omit intermediate points in both temporalities. Normal shutdown exports pending partial windows once within the existing shutdown budget. Disablement discards pending observations and status history. Re-enabling starts a fresh generation. Mobile and other metric families retain their existing cadence and admission rules. Remote enablement and release remain subject to §1.1.
- Mobile (`unic-mobile`) reuses `<DataDir>/mobile-telemetry.json`.
- Metrics disable/re-enable resets sampling epoch baselines so disabled-period CPU, context switches, wakeups, network bytes, or battery intervals are never replayed.
- Invalid enum values or out-of-range numbers increment `unic.observability.dropped` (`signal=metrics`, `reason=invalid_record`) and create no new label series.
- **Event timestamping and C1 backpressure discard**: Visibility, lifecycle, and Android background-mode callbacks record monotonic/elapsed timestamps synchronously in memory without executing OS probes, blocking locks, or IPC. OS cumulative counters (`cpu.time`, `window.time`, `cpu.utilization`, `wakeups`, `context_switches`, `network.bytes`) cannot be split across multiple states in `[t_base, t_probe]`: zero relevant state transitions attribute cleanly to the baseline state; a single relevant transition (`S_base -> S_next` at `t_ev`) attributes to `S_base` only when `prevDur = t_ev - t_base > 0` and probe dequeue spill `t_probe - t_ev <= max(25ms, min(250ms, 0.10 * prevDur))`. Multi-transition windows, transition-queue overflows, or spills above threshold are discarded silently on the host side while re-anchoring baseline to `S(t_probe)`, adding no new enum values and emitting no synthetic failures to `unic.resource.probe_status`.
- **Android background residency and `background_screen_off` sleep rules**: Pure wall-clock `unic.power.bg_mode.time` is segmented piecewise across consecutive timestamped transitions using `elapsedRealtime`; queue overflow or non-monotonic gaps (`> 180s`) discard the damaged residency slice and re-anchor. Cumulative CPU and UID network counters evaluate purity orthogonally across `(app_state, power_source)` (unaffected by `bg_mode` switches). Under `foreground` and `background`, `(elapsedDelta - uptimeDelta) > 10s` triggers `sleep_jumped=true`; under `background_screen_off`, normal standby CPU deep sleep (`elapsedDelta > uptimeDelta`, `elapsedDelta <= 180s`, `uptimeDelta >= 0`) does not trigger `sleep_jumped`, and standby residency/window uses `elapsedDelta`.
- **iOS MetricKit consent generation and B1 durable boundary**: `MetricKitSubscriber.didReceive` binds `(telemetryEnabled, entryGeneration)` synchronously on entry before parsing or async dispatch. Disabling increments `telemetryGeneration`, unregisters `MXMetricManager`, and deletes `pending-metrickit.json` so earlier-generation payloads are dropped even across rapid disable/re-enable. Accepted reports are atomically persisted to `pending-metrickit.json` prior to `engineQueue` dispatch; Go `RecordMetricKit`/`SubmitMetricKitPayload` explicitly returns ingestion errors when closed/full/disabled/invalid; successful Go admission atomically records a privacy-safe SHA-256 content digest (`beginMs|endMs|latestApplicationVersion|includesMultipleApplicationVersions|canonicalSortedMetrics`) into `seen-metrickit-ids.json` before removing that item from `pending-metrickit.json` (at-least-once across crashes prior to `seen` persistence; downstream OTLP HTTP upload stays best-effort per Section 1 #9). `seen-metrickit-ids.json` stays bounded (64 hashes) across disable to prevent historical OS re-delivery double counting.

### 14.2 Enumerations

- `process_role`: `service` | `tray` | `gui` | `quick_panel` | `mobile_app` | `ios_keyboard`
- `app_state`: `foreground` | `background` | `background_screen_off` | `suspended`
- `power_source`: `battery` | `plugged` | `unknown`

### 14.3 Instrument catalog

| Instrument | Type | Unit | Allowed labels (max series) | Measurement and boundaries |
|---|---|---|---|---|
| `unic.resource.cpu.time` | Counter | `s` | `process_role`, `app_state`, `power_source` (<= 72) | Process user+system CPU seconds (`getrusage(RUSAGE_SELF)` on macOS/Linux/iOS; `GetProcessTimes` on Windows; `Process.getElapsedCpuTime()` on Android) |
| `unic.resource.window.time` | Counter | `s` | `process_role`, `app_state`, `power_source` (<= 72) | Active monotonic observation window seconds (sleep-jump windows handled separately) |
| `unic.resource.cpu.utilization` | Histogram | `1` | `process_role`, `app_state`, `power_source` (<= 72) | Window `cpu_delta / active_wall_delta` recorded only when `active_wall_delta >= 10s` (`>= 5s` for `ios_keyboard`) and no sleep jump occurred. Boundaries: `0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2, 4` |
| `unic.resource.memory.footprint` | Histogram | `By` | `process_role`, `app_state` (<= 24) | OS-native memory ledger (`ri_phys_footprint` on macOS; `task_info(TASK_VM_INFO).phys_footprint` on iOS; `K32GetProcessMemoryInfo.PrivateUsage` on Windows; `Debug.MemoryInfo.totalPss` with `VmRSS` fallback on Android; `/proc/self/smaps_rollup` `Pss` with `VmRSS` fallback on Linux). Boundaries (MiB): `4, 8, 16, 24, 32, 48, 64, 96, 128, 192, 256, 384, 512, 1024` MiB |
| `unic.resource.memory.go_heap` | Histogram | `By` | `process_role`, `app_state` (<= 24) | Go `runtime/metrics` `/memory/classes/heap/objects:bytes` + `/memory/classes/heap/unused:bytes` (no STW). Boundaries (MiB): `1, 2, 4, 8, 16, 32, 64, 128, 256, 512` MiB |
| `unic.power.network.bytes` | Counter | `By` | `direction`, `app_state` (<= 8) | Android aggregate UID bytes (`TrafficStats.getUidTxBytes`/`getUidRxBytes`; `direction` in `{tx, rx}`). Transport breakdown is not guessed or duplicated. Omitted when `TrafficStats.UNSUPPORTED` |
| `unic.power.ios_metrickit.cpu.time` | Counter | `s` | none (1) | iOS main app `MXMetricPayload.cpuMetrics.cumulativeCPUTime` |
| `unic.power.ios_metrickit.network.bytes` | Counter | `By` | `direction`, `transport` (<= 4) | iOS main app `MXMetricPayload.networkTransferMetrics` (`direction` in `{tx, rx}`, `transport` in `{wifi, cellular}`) |
| `unic.power.ios_metrickit.memory.peak` | Histogram | `By` | none (1) | iOS main app `MXMetricPayload.memoryMetrics.peakMemoryUsage` (same byte boundaries as `memory.footprint`) |
| `unic.power.ios_metrickit.app_time` | Counter | `s` | `state` (<= 2) | iOS main app `MXMetricPayload.applicationTimeMetrics` (`state` in `{foreground, background}`) |
| `unic.power.wakeups` | Counter | `{wakeup}` | `process_role`, `app_state` (<= 24) | macOS-only kernel interrupt wakeups (`proc_pid_rusage(RUSAGE_INFO_V0).ri_interrupt_wkups`) |
| `unic.power.context_switches` | Counter | `{switch}` | `process_role`, `app_state` (<= 24) | Linux and Android process voluntary context switches (`/proc/self/status` `voluntary_ctxt_switches`). Never named or aggregated as hardware wakeups |
| `unic.power.bg_mode.time` | Counter | `s` | `mode`, `screen_state`, `multicast_lock` (<= 16) | Android background mode residency (`mode` in `{fgs_idle, overlay_polling, overlay_event, shizuku}`, `screen_state` in `{on, off}`, `multicast_lock` in `{true, false}`) |
| `unic.power.thermal.time` | Counter | `s` | `app_state`, `level`, `power_source` (<= 48) | System thermal state (`level` in `{nominal, fair, serious, critical}`) on iOS `ProcessInfo.thermalState` and Android API 29+ `PowerManager.currentThermalStatus`. System-level reading (not app-exclusive) |
| `unic.power.system_battery.drain_rate` | Histogram | `{percent}/h` | `app_state`, `low_power_mode` (<= 6) | **Android-only** system-wide discharge rate recorded **only** while an active BroadcastReceiver (`ACTION_BATTERY_CHANGED`, `ACTION_POWER_SAVE_MODE_CHANGED`) observes continuous `unplugged` (`power_source=battery`) windows `>= 10 min` (`>= 600s`) without unknown power source, observation gaps (`> 180s`), battery percentage increases, sleep jumps, or `app_state`/`low_power_mode` changes (retried cleanly on 60s ticks without claiming prior unmonitored intervals). **iOS does not emit `system_battery.drain_rate`** (`battery_probe_status="unsupported"`, retaining `power_source` tag, CPU, memory, thermal, and MetricKit 24h summaries). Boundaries: `0, 0.5, 1, 2, 3, 5, 8, 12, 20, 35, 60` |
| `unic.resource.probe_status` | Counter | `{sample}` | `process_role`, `probe`, `status` (<= 42) | Incremented when `probe` (`cpu`, `memory`, `wakeups`, `context_switches`, `network`, `thermal`, `battery`) is `unsupported` or `error`; missing probes are never zero-filled |

### 14.4 Platform safety and thread rules

- No runtime additions to `AndroidManifest.xml` permissions or private iOS/macOS frameworks.
- iOS Keyboard Extension uses only extension-safe APIs (`getrusage`, `task_info(TASK_VM_INFO)`, `ProcessInfo`) and never accesses `UIApplication.shared` or `MXMetricManager`.
- Native collector callbacks never block synchronously on the UI main thread (`DispatchQueue.main.sync` / `onMainSync`); UIKit/Broadcast state is asynchronously cached behind locks.
- Go heap inspection uses non-STW `runtime/metrics` rather than `runtime.ReadMemStats`.

## 15. Foreground startup metrics

Desktop and Android/iOS main-app launches contribute one terminal startup sample when known. Desktop starts timing at the foreground launcher entry and completes when the main window composes the first history frame with the loaded page or confirmed empty state. Mobile measures from its native launch anchor through the first committed home render with loaded history or confirmed empty history. Setup and migration use distinct launch kinds. `resume` measures an existing main Desktop view or a mobile Home that was focused before suspension and refreshes history when the app returns. A mobile foreground launch from a surviving background-only process is `restore`. The service and keyboard/background extensions do not create foreground samples. Desktop tags service acquisition as `cold`, `reused`, or `unknown`.

| Metric | Type | Unit | Attributes in addition to the common startup dimensions |
| --- | --- | --- | --- |
| `unic.startup.attempts` | Counter | `{attempt}` | `result`, terminal `phase`, `code` |
| `unic.startup.slow` | Counter | `{attempt}` | `phase` active when the launch reaches 30 seconds |
| `unic.startup.duration` | Histogram | `s` | `result` |
| `unic.startup.stage.duration` | Histogram | `s` | `result`, `phase` |

Common dimensions are `product` (`desktop`, `mobile`), validated `product_version`, `launch_kind`, and `service_state`. Resource attributes supply OS and architecture. Platform phases are `tray`, `service`, `window`, `history` on Desktop and `native`, `engine`, `history` on mobile. Terminal results are `succeeded`, `failed`, `cancelled`, and `interrupted`. A recovered interruption contributes a count with an unknown duration. A slow count is independent of the terminal sample and does not cancel startup. Histogram bounds in seconds are `0.025, 0.05, 0.1, 0.25, 0.5, 1, 1.5, 2, 3, 5, 10, 20, 30, 60, 120, 300`. Use successful total histograms for latency percentiles. Measure the share of finished launches exceeding the threshold from histogram buckets and use the slow counter to identify phases of launches that have reached the threshold, including still-running attempts.

Telemetry follows the existing metrics settings. Desktop `unicd` and the mobile Engine own export. Foreground lifecycle callbacks update in-memory state. A private asynchronous journal holds up to 32 attempts per profile and product for up to 24 hours. On the next launch, an abandoned pending record can be reported as interrupted when its owning process has released its lease. Turning metrics off invalidates pending records and cancels the active metrics generation. Delivery uses the existing best-effort metrics export policy. The journal uses a local-only slot name and contains no account, device, installation, path, history, raw error data, or user content. No startup identifier enters OTLP. The `desktop.startup` diagnostic log remains a separate local signal.

## 16. Quick Panel latency and reliability telemetry

Quick Panel metrics share instrumentation scope `unic.observability` (version `1`), the 1024-series cardinality cap per instrument, no exemplars, the 4-key Resource allowlist (`service.name`, `service.version`, `os.type`, `host.arch`), PostHog `/i` Delta temporality, pathless Collector Cumulative temporality, and the existing 60-second metrics collection and export cadence. No OTel dependencies enter public `engine/` or `unic-desktop`.

### 16.1 Control, transport and clock semantics

- `unicd` remains the sole desktop OTLP exporter (`service.name=unicd`). `quick_panel` submits bounded (`<= 1 KiB`) flat JSON samples over the owner-only local socket route `POST /v1/diagnostics/quick-panel-sample` through a bounded nonblocking queue (64 records) only while `telemetry.enabled && telemetry.metrics.enabled` is true.
- Disabling metrics immediately cancels in-flight IPC and discards queued samples on `quick_panel`, and `unicd` enforces its existing metrics generation disable barrier. `unicd --cli-temporary` discards Quick Panel samples without recording or exporting them.
- Invalid records return HTTP `400` (`invalid_argument`) and create no new label series. Records that reach the controller but fail its validation increment `unic.observability.dropped` (`signal=metrics`, `reason=invalid_record`). The HTTP handler rejects invalid JSON and oversized payloads before the controller.
- Cross-process activation latency is stitched from per-process monotonic durations. The tray or standalone launcher times its activation work before IPC (`pre_ipc_ns`, plus `target_capture_ns` and `process_launch_ns`). The panel adds elapsed time after activation receipt. The timing excludes OS shortcut delivery, queueing before activation handling, local socket transit, and native display presentation.
- `first_frame` records the first visible view composition. `input_ready` records the first composition that observes native panel-window focus. The search field requests autofocus, and delivery of the first keystroke remains a native acceptance check. `history_ready` records when the first history result is applied to the view, independently of native window focus or display presentation.
- Paste outcomes report `dispatched` (OS acknowledgement of synthetic paste dispatch) and finite `quickpanel.FailureCode` failure reasons; telemetry never claims target-application insertion success and adds no PostHog product events or OTLP traces.

### 16.2 Instrument catalog

Interactive latency histograms (`open.duration`, `open.stage.duration`, `action.duration`, `search.duration`, `preview.duration`) use explicit boundaries in seconds: `0.005, 0.01, 0.02, 0.035, 0.05, 0.075, 0.1, 0.15, 0.2, 0.3, 0.5, 0.75, 1, 2, 5, 10`. Session duration uses `0.25, 0.5, 1, 2, 5, 10, 20, 30, 60, 120, 300`.

| Instrument | Type | Unit | Allowed labels | Measurement and boundaries |
|---|---|---|---|---|
| `unic.quick_panel.open.attempts` | Counter | `{attempt}` | `trigger`, `warmth`, `action`, `result`, `code` | Terminal count for instrumented view openings. Activations of a visible panel and failures before the panel creates its telemetry state are outside this count. |
| `unic.quick_panel.open.duration` | Histogram | `s` | `milestone`, `trigger`, `warmth` | End-to-end stitched monotonic duration to `first_frame`, `input_ready`, and `history_ready` |
| `unic.quick_panel.open.stage.duration` | Histogram | `s` | `stage`, `warmth` | Individual stage durations (`target_capture`, `process_launch`, `main_dispatch`, `placement`, `window_create`, `first_frame`, `focus_wait`, `history_load`); stages can overlap and must not be summed as end-to-end latency |
| `unic.quick_panel.open.slow` | Counter | `{attempt}` | `stage`, `warmth` | Active stage if the attempt remains pending 1 second after the panel creates its telemetry state |
| `unic.quick_panel.action.results` | Counter | `{action}` | `kind`, `result`, `reason` | Terminal outcome for `paste`, `plain_paste`, `paste_keep_open`, `copy`, and `plugin_action` |
| `unic.quick_panel.action.duration` | Histogram | `s` | `kind`, `stage`, `result` | Duration of `prepare`, `apply`, `focus_return`, and `total` action stages |
| `unic.quick_panel.sessions` | Counter | `{session}` | `outcome`, `used_search`, `used_filter` | Terminal summary per panel open-to-dismiss session |
| `unic.quick_panel.session.duration` | Histogram | `s` | `outcome` | Panel visible-to-dismiss duration |
| `unic.quick_panel.search.duration` | Histogram | `s` | `mode`, `result` | Search latency for `local_filter` and `remote_query` |
| `unic.quick_panel.preview.duration` | Histogram | `s` | `content_kind`, `result` | Preview readiness latency by diagnostic `content_kind` |

Enumerations:
- `trigger`: `hotkey` | `double_tap` | `cli` | `tray_menu` | `main_window` | `keep_open`
- `warmth`: `warm` | `cold` | `already_visible`
- `action`: `open` | `toggle` | `favorites`
- `milestone`: `first_frame` | `input_ready` | `history_ready`
- `stage` (open): `target_capture` | `process_launch` | `main_dispatch` | `placement` | `window_create` | `first_frame` | `focus_wait` | `history_load`
- `result` (open / search / preview): `succeeded` | `failed` | `cancelled`
- `code`: `none` | `service_unavailable` | `admission_rejected` | `launch_failed` | `ipc_failed` | `window_failed` | `history_failed` | `timeout` | `internal`
- `kind`: `paste` | `plain_paste` | `paste_keep_open` | `copy` | `plugin_action`
- `stage` (action): `prepare` | `apply` | `focus_return` | `total`
- `result` (action): `dispatched` | `succeeded` | `failed` | `cancelled`
- `reason`: `none` | `target` | `permission` | `protected` | `focus` | `plain` | `clipboard` | `input` | `unsupported` | `busy` | `timeout` | `internal`
- `outcome`: `pasted` | `copied` | `plugin_action` | `dismissed_escape` | `dismissed_blur` | `dismissed_toggle` | `superseded` | `failed`
- `mode`: `local_filter` | `remote_query`
- `content_kind`: `text` | `image` | `files` | `mixed` | `unknown`

## 17. Error tracking and crash reporting (`$exception`)

- **Channel and switches**: Error tracking shares the existing PostHog `/batch/` client, anonymous `analytics-id`, disable barrier, and switches (`telemetry.enabled && telemetry.analytics.enabled` on CLI/Desktop; `mobile-telemetry.json` on Mobile). No separate TOML switch is added.
- **Transport allowlist**: `analyticsGeneration.RoundTrip` validates `$exception` events separately from product events:
  - Enforces `$process_person_profile = false`, `$geoip_disable = true`, and `distinct_id` bound to the local `analytics-id`.
  - Allows only `distinct_id`, `schema_version`, `product`, `product_version`, `os`, `arch`, `process_role`, `code`, `$exception_list` (1..4 items, `<= 32` frames per item), and optional `$exception_fingerprint` (`^[A-Za-z0-9._:/-]{1,128}$`).
  - Caps serialized `$exception` event size at `16 KiB` (product events remain `<= 2 KiB`).
- **Sanitization**:
  - Raw `err.Error()` and arbitrary `panic(string)` text never enter `$exception_list[*].value`; allowlisted Go runtime prefixes map to fixed values. Repeated filtering preserves exact canonical values (including `SIGSEGV`, `SIGBUS` and `SIGABRT`) and finite `api.Code` values. Other nonempty values become `"redacted"`.
  - Stack frame filenames strip local filesystem prefixes (`/Users/...`, `/home/...`, `C:\Users\...`) before storage or export, retaining module-relative or source-relative paths.
- **Crash persistence and next-startup pickup**:
  - `unicd`, `unic-desktop` roles, and `unic-mobile` bind `runtime/debug.SetCrashOutput` to private `0600` files under `<profile>/logs/crash-<role>-<pid>-<ts>.txt` (via `os.Root`, bounded to 8 retained files, removed on clean exit if 0 bytes).
  - `unicd` exposes `POST /v1/diagnostics/exception` (`<= 16 KiB`, strict JSON decoding rejecting unknown fields) for Desktop role panic forwarding; if `unicd` is unreachable, Desktop writes a sanitized `crash-pending-*.json` file.
  - When PostHog analytics activates, the background worker asynchronously scans `<profile>/logs/crash-*.{txt,json}`, parses and sanitizes each artifact, enqueues `$exception` (`handled: false`), and removes the file. Disabling telemetry removes pending crash artifacts immediately.
- **Mobile Go bridge**: `bindings/mobile` exposes `Engine.RecordException(payloadJSON)` for Android Expo JS (`ErrorBoundary` + `ErrorUtils.setGlobalHandler`) over `UnicEngineModule`, persisting unhandled JS crashes before exit when `mobile-telemetry.json` is enabled.
- **Rate limits**: Per-fingerprint 10-minute cooldown deduplication and a 20-exception/hour per-process cap protect against crash-loop flooding. Excess records drop non-blockingly and increment `analytics.dropped_records`.
