# Observability signal and transport contract

> Apply the [billing safeguards](observability-contract.md#11-telemetry-billing-safeguards) before enabling any billable change.
> Follow [privacy](observability-contract.md#8-隐私与远程-resource) and [disable barriers](observability-contract.md#7-生命周期资源与停用屏障) for every signal.
> Never block clipboard or sync work on telemetry. Drop over-budget uploads and keep credentials, content and peer identity out of telemetry.

| Signal | Specification |
|---|---|
| Engine hooks and metrics | [Diagnostics](#2-engine-诊断接口) · [Instruments](#3-metrics-规格) · [Cloud Relay](observability-contract.md#12-cloud-relay-quality) |
| PostHog `/batch/`, analytics identity, crash limits | [Product events](#10-posthog-product-events) · [Error tracking](#17-error-tracking-and-crash-reporting-exception) |
| Tailcat and W3C `traceparent` | [Sync diagnostics](#11-tailcat-sync-diagnostics-0020) · [Propagation](#132-cross-device-propagation) · [Span attributes, sampling and OTLP export limits](#133-attributes-sampling-bounds-and-lifecycle) |
| Resource, power and latency | [Host metrics](#14-host-process-resource-and-mobile-power-telemetry) · [Startup](#15-foreground-startup-metrics) · [Quick Panel](#16-quick-panel-latency-and-reliability-telemetry) |

## 2. Engine 诊断接口

### 2.1 公开签名

[`engine.Options`](../../engine/options.go) 分别提供 `Logger *slog.Logger` 和可选的
`Diagnostics func(context.Context, api.DiagnosticRecord)`。
记录类型和枚举由公开包 [`engine/api`](../../engine/api/observability.go) 定义。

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

## 10. PostHog product events

The service owns the sole SDK instance and analytics identity for a profile. Desktop registration may include a 16-character alphanumeric `launch_id`, generated once per adapter process and omitted after the first ready acknowledgement. The service retains only the last ready launch key in memory; no launch key enters an event, log, metric or ordinary diagnostics output.
`engine.Options.ProductEvents` is an optional nonblocking `func(context.Context, api.ProductEvent)` callback.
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

## 13. Sampled distributed, pipeline and mobile traces

The service (`unicd`) and the in-process mobile binding (`unic-mobile`) each own their TracerProvider, exporter and processor through `internal/observability`. The public `engine.Options.Tracer` hook uses standard-library and public Engine types only; `engine` gains no OTel dependencies. Traces use the [endpoint and release credentials](observability-contract.md#5-持久配置与凭据).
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
- Omit intermediate points in both temporalities. Normal shutdown exports pending partial windows once within the existing shutdown budget. Disablement discards pending observations and status history. Re-enabling starts a fresh generation. Mobile and other metric families retain their existing cadence and admission rules. Remote enablement and release remain subject to the [billing safeguards](observability-contract.md#11-telemetry-billing-safeguards).
- Mobile (`unic-mobile`) reuses `<DataDir>/mobile-telemetry.json`.
- Metrics disable/re-enable resets sampling epoch baselines so disabled-period CPU, context switches, wakeups, network bytes, or battery intervals are never replayed.
- Invalid enum values or out-of-range numbers increment `unic.observability.dropped` (`signal=metrics`, `reason=invalid_record`) and create no new label series.
- **Event timestamping and C1 backpressure discard**: Visibility, lifecycle, and Android background-mode callbacks record monotonic/elapsed timestamps synchronously in memory without executing OS probes, blocking locks, or IPC. OS cumulative counters (`cpu.time`, `window.time`, `cpu.utilization`, `wakeups`, `context_switches`, `network.bytes`) cannot be split across multiple states in `[t_base, t_probe]`: zero relevant state transitions attribute cleanly to the baseline state; a single relevant transition (`S_base -> S_next` at `t_ev`) attributes to `S_base` only when `prevDur = t_ev - t_base > 0` and probe dequeue spill `t_probe - t_ev <= max(25ms, min(250ms, 0.10 * prevDur))`. Multi-transition windows, transition-queue overflows, or spills above threshold are discarded silently on the host side while re-anchoring baseline to `S(t_probe)`, adding no new enum values and emitting no synthetic failures to `unic.resource.probe_status`.
- **Android background residency and `background_screen_off` sleep rules**: Pure wall-clock `unic.power.bg_mode.time` is segmented piecewise across consecutive timestamped transitions using `elapsedRealtime`; queue overflow or non-monotonic gaps (`> 180s`) discard the damaged residency slice and re-anchor. Cumulative CPU and UID network counters evaluate purity orthogonally across `(app_state, power_source)` (unaffected by `bg_mode` switches). Under `foreground` and `background`, `(elapsedDelta - uptimeDelta) > 10s` triggers `sleep_jumped=true`; under `background_screen_off`, normal standby CPU deep sleep (`elapsedDelta > uptimeDelta`, `elapsedDelta <= 180s`, `uptimeDelta >= 0`) does not trigger `sleep_jumped`, and standby residency/window uses `elapsedDelta`.
- **iOS MetricKit consent generation and B1 durable boundary**: `MetricKitSubscriber.didReceive` binds `(telemetryEnabled, entryGeneration)` synchronously on entry before parsing or async dispatch. Disabling increments `telemetryGeneration`, unregisters `MXMetricManager`, and deletes `pending-metrickit.json` so earlier-generation payloads are dropped even across rapid disable/re-enable. Accepted reports are atomically persisted to `pending-metrickit.json` prior to `engineQueue` dispatch; Go `RecordMetricKit`/`SubmitMetricKitPayload` explicitly returns ingestion errors when closed/full/disabled/invalid; successful Go admission atomically records a privacy-safe SHA-256 content digest (`beginMs|endMs|latestApplicationVersion|includesMultipleApplicationVersions|canonicalSortedMetrics`) into `seen-metrickit-ids.json` before removing that item from `pending-metrickit.json` (at-least-once across crashes prior to `seen` persistence; downstream OTLP HTTP upload stays best-effort under [delivery rule 9](observability-contract.md#1-范围与不变量)). `seen-metrickit-ids.json` stays bounded (64 hashes) across disable to prevent historical OS re-delivery double counting.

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
- **Mobile Go bridge**: [Engine.RecordException](../../bindings/mobile/diagnostics.go) validates an exception payload before passing it to the observability controller. This API alone does not establish that a native app reports an exception.
- **Rate limits**: Per-fingerprint 10-minute cooldown deduplication and a 20-exception/hour per-process cap protect against crash-loop flooding. Excess records drop non-blockingly and increment `analytics.dropped_records`.
