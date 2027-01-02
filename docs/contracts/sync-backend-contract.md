# 同步后端业务 RPC 契约 v1 · P2P profile

> Current boundary: Engine verifies the version-1 device identity protocol and owns trust plus per-instance binding authorization. `Spec.ID` is implementation identity; `backend_id` is local runtime identity. The active peer-sessions DTOs and machine-readable Schema follow that split. Self-reported IDs never grant trust. Object-store device/member protocols remain unimplemented. RPC framing, peer metadata and pairing tickets use version 1 without compatibility branches.

- 状态：peer_sessions 的业务方法与 DTO 已实现，经真实子进程配对、发送、介绍的端到端测试验证；对象存储（WebDAV）DTO 未做，也不是本文强制接口。密钥/Network 方案见[迁移契约](backend-migration-contract.md)；多后端公共边界以[0007](../decisions/proposed/0007-multiple-sync-backends.md) 为准。
- 日期：2026-11-07。
- 依据：[插件契约](plugin-contract.md)、[RPC 核心协议](plugin-rpc-contract.md)、[流水线提交](pipeline-contract.md)、[历史契约](history-contract.md)、[身份与信任](../architecture/identity-and-trust.md)。
- 机器可读定义：沿用并扩展[帧/方法表](protocol/plugin-rpc-v1.frame.json)、[Schema](protocol/plugin-rpc-v1.schema.json) 与[向量](protocol/plugin-rpc-v1.vectors.json)。所有方法只授予已安装、握手且获配置授权且声明 peer_sessions 的 Go sync_backend 实例；同一 Engine 可有多个独立实例；Lua 和普通 processor/observer 调用属于越权。

Engine 统一身份密钥仅由 Engine 初始化和持有；后端只加载自己实例私有传输身份/凭据，子进程持 runtime.lock。首次初始化原子持久化，坏身份拒绝，不导入旧密钥、地址或配对记录。builtin 显式装配、外部程序发现、实例锁竞争、零装配与测试入口遵循[装配契约](backend-migration-contract.md)。

`backend.*` RPC、握手、子进程锁和 EOF 规则适用于进程外适配。内置 tailcat 使用[进程内 Go 接口](plugin-contract.md#go-backend-interfaces)，无需本机 RPC 握手，同样执行实例隔离、授权修订、资源预算与撤销屏障。关闭时须确认端点和旧任务退出。无法确认时，Engine 停止同步服务并报告失败。

## 1. 职责与生命周期

builtin `builtin.tailcat`（`internal/plugins/tailcat/`，由宿主显式装配）持有 tailcat 端点、设备连接、按设备契约修订的 wire 编解码和传输循环；Engine 持有身份、配对审批、rendezvous 票据、同步策略、队列、内容引用、操作结果与历史。后端不打开 Engine SQLite，不调用宿主剪贴板，不存第二套批准/拒绝状态。

外部后端启动顺序为 HELLO/ACK → plugin.init → backend.bind → 初始 backend.apply_state → plugin.start；builtin 对应 Init → Bind → 初始 ApplyState → Start。Bind 只配置本次实例绑定，不联网；初始快照可以在 Start 前安装。Start 后持有常驻端点与长连接，不能为每个 Send 启进程或重连。后台断网/重连不依附某次 Process 或 Send 调用 context。

`binding_id` 为 Engine 每次后端会话生成的随机 256 位 token，区别于握手 nonce；Bind 包含 backend_id、transport_kind=peer_sessions、self_id、self_name、wire_version=1。`backend_id` is the configured local runtime instance ID. Handshake `Spec.ID` remains the immutable plugin implementation ID. They can differ. 每个实例只见自身快照与 token，不能借另一个后端的成功授权传输。所有 session/send/receive token 至少 256 位随机、只在本次 binding 内有效，不进入 State、普通事件、错误或日志。它们限制 RPC 代理的可用范围，不是对恶意本机 Go 程序的权限沙箱。

| 方法 | 方向 | 结果/作用 |
|---|---|---|
| backend.bind | Engine→后端 | 空成功结果；一次有效绑定 |
| backend.apply_state | Engine→后端 | 安装完整状态，返回实际 revision，形成状态生效屏障 |
| backend.pairing_address | Engine→后端 | 仅 export/pairing_code 场景返回秘密地址 |
| backend.connect | Engine→后端 | 显式配对尝试（attempt_id、地址、可选 expected_peer_id；不含配对令牌），返回 peer_id/awaiting_remote_approval |
| backend.send | Engine→后端 | 单 dispatch、单目标，sent 或稳定错误 |
| sync_host.identity_hello | 后端→Engine | 取得本机 Hello 并登记本连接转录 |
| sync_host.identity_prove | 后端→Engine | 提交对端 Hello，取得本机 Proof（及可选 PairProof） |
| sync_host.check_peer | 后端→Engine | 提交对端 Proof，由 Engine 验证后产生 allow/pending/reject 与会话授权 |
| sync_host.peer_event | 后端→Engine | 上报已验证连接的 connected/disconnected |
| sync_host.introduce | 后端→Engine | 可信会话介绍候选，仅产生待批准记录 |
| sync_host.authorize_send | 后端→Engine | 真正传输前再次授权和校验引用文件 |
| sync_host.open_send_part | 后端→Engine | 获取当前发送授权下某个 part 的短期流 |
| sync_host.send_progress | 后端→Engine | 可选节流上报当前发送授权的写出进度与等待回执阶段 |
| sync_host.receive_open | 后端→Engine | 完整元数据准入、资源预留或丢弃 |
| sync_host.receive | 后端→Engine | 承载一个已准入接收，等待全部流与处理完成 |
| sync_host.receive_part | 后端→Engine | 为该接收声明一个 part 的数据流 |

sync_host.identity_hello/identity_prove/check_peer/peer_event/introduce/receive_open/receive 可由 Start 后后台连接任务发起，parent_request_id="0"，不要求存在 Send/Process。authorize_send/open_send_part/send_progress 必须指向有效 backend.send 根调用；receive_part 必须指向有效 sync_host.receive 根调用。它们遵守核心协议的并发/流控上限，不通过假造永不结束的父请求维持授权。

## 2. 状态快照、修订与撤销

[`SyncState`](../../plugin/rpc/state.go) 是该实例的完整快照。`sync_enabled` 控制全局同步，`policy` 保存本后端的 Text、Images、Files 和 AutoFileMaxBytes，`introduce` 控制设备介绍。`peers` 含 ID、名称、秘密地址和 `trust_revision`。`rejected` 只含 ID 和 `request_revision`。不得把缺项解释为默认允许。未知设备仍须 `check_peer`，后端不能单凭缓存授信。

Engine [builds a snapshot per instance](../../engine/internal/delivery/peer_backend.go).
Each backend receives only trusted peers with authorization and a valid endpoint.
The [trust revision](../../engine/internal/devices/authority.go) is `Device.Revision + Binding.AuthRevision`.
Changing only the type policy updates `Binding.Revision` for compare-and-swap
and [preserves the authorization revision](../../internal/store/devices_test.go).
After `ApplyState` succeeds, [`Confirm`](../../engine/internal/devices/session.go)
ends sessions whose peer disappeared or whose trust revision changed.

快照编码为 UTF-8 JSON，通过 purpose=sync_state 的流随 apply_state 参数传输，解决 1 MiB 控制帧装不下完整状态的问题。上限 64 MiB、4096 个 peers、4096 个 rejected；地址最多 8192 UTF-8 字节，名称仍受 Engine 的设备名规则约束。超过边界不能截断后生效，启动/更新返回 resource_exhausted；Engine 的新增配对/拒绝写入也须在达到边界前返回该错误，不先形成无法同步的状态。

> **Known implementation gap.** [`UnpairDevice`](../../engine/internal/devices/service.go) can commit a 4,097th revocation and report success. The device leaves `peers`, but `rejected` is incomplete. [`RevokedDevices`](../../internal/store/devices.go) returns records by creation time and ID. The [snapshot builder](../../engine/internal/delivery/peer_backend.go) stops at `MaxStateRejected`, so DTO validation cannot see omitted records. The requirement to reject overflow still applies.

后端先完整接收、校验、暂存，再原子安装；失败保留上一有效快照。Engine 为每次状态提交递增实例内 revision，ACK 前新状态不视为已在后端生效。相同 revision/相同规范化内容可幂等确认，相同 revision/不同内容或较旧修订返回 conflict。快照流和父 apply_state 请求完成后立即释放暂存引用。

Engine 串行派发状态更新，不让旧 ACK 覆盖新状态；本地信任/运行策略从自身提交点立即禁止新的授权，不等待快照传完。network_generation 增加表示重新评估网络、重置重连退避，不生成新身份、不重发旧内容。

删除信任、拒绝身份或 suspended 需要立即取消相应发送/接收授权、关闭旧会话；apply_state ACK 必须表示旧会话不可继续执行且在途根调用已终结。Engine 不持业务锁等待 ACK；后端不响应时按取消宽限终止并 wait 进程。撤销 API 只有在屏障确认或进程回收后才返回成功；调用者超时不回滚已持久化撤销，后续清理继续。此处是独立后端迁移时对原“会话代次失效、网络资源随后关闭”的补充，不宣称已经写出的字节可以撤回。

[`ApplyState` 进程代理](../../internal/pluginproc/peer.go)保存最新期望状态。失败分两类处理。

- 后端明确拒绝且新快照不撤销任何授权时，保留进程与上一快照，丢弃被拒修订。明确拒绝包含 `invalid_argument`、`conflict`、`limit_exceeded`、`resource_exhausted` 和 `invalid_state`。
- 无响应、超时、崩溃、协议错误或拒绝包含撤销的快照时，终止进程并视回收为屏障。撤销包括移除对端、改变地址或信任修订、新增拒绝、挂起、关闭同步、收紧策略或限额、改变网络代次。重启时先重放 Bind 与最新快照再 Start，期间到达的新修订在发布会话前补发。

验证路径见 [Engine 快照与解除配对](../../engine/peerproc_test.go)和[子进程拒绝与重启](../../internal/pluginproc/peer_test.go)。

普通后端类型/阈值与 limits 变化只影响之后开始的传输，不追溯已授权任务；全局 sync.enabled=false 是立即撤销，取消所有后端内容发送/接收与远端自动应用，控制连接/配对可保留，失步内容连接须关闭重建。接收最终交付仍按交付时策略过滤，过滤后为空则丢弃。全局关闭/挂起/信任撤销与普通策略变更不能混为一类取消策略。跨后端撤销须收敛所有相关实例，不能只等一个 ACK。

## 3. hello、配对与连接授权

`CreatePairingCodeVia` and `ExportPairingTicketVia` select a local instance, defaulting to tailcat. External backends supply `acc` through `backend.pairing_address`. The [ticket](identity-protocol.md) stores the plugin implementation ID in `be`. The receiver [checks the local implementation](../../engine/internal/devices/pairing.go) and returns `unsupported` on mismatch without trying another backend. The issuer's pairing proof applies only to the issuing instance.

The [handshake and explicit connection limits](../../engine/internal/devices/handshake.go) allow eight handshakes with a 60-second timeout and 16 single-use, single-connection attempts with a five-minute lifetime. Engine remembers up to 4,096 nonces for ten minutes.

后端的传输握手与身份证明合并为以下顺序（identity-protocol §4，Schema 为 `sync_identity_*`、`sync_check_peer`）。二进制字段一律 base64url 无填充；Engine 持有设备私钥、Hello 的 nonce 与转录，后端只搬运字节：

1. 后端为本条连接生成唯一 `connection_id`，并算出双方一致、对本连接唯一的 `context_binding`（≤256 字节）。调用 `sync_host.identity_hello{connection_id, direction, attempt_id, context_binding}`；outgoing 为发起方 I，incoming 为响应方 R。Engine 返回自己的 Hello（含新鲜 nonce），并保存转录状态；同一 `connection_id` 再次调用返回 `conflict`，每实例并发未完成握手 ≤ 8（`resource_exhausted`），超过 60 秒未完成 `resource_expired`。
2. 后端与对端交换 Hello，调用 `sync_host.identity_prove{connection_id, peer_hello}`。Engine 选定版本（无公共版本 `protocol_mismatch`），按角色计算转录 T，返回 `proof`（Ed25519，64 字节）；仅当 outgoing 且当前 attempt 带配对票据时附 `pair_proof`（HMAC，32 字节），否则为 null。Engine 只对本连接转录签名，没有任意载荷签名方法，配对令牌也不会交给后端。
3. 后端收到对端 Proof（和可选 PairProof）后调用 `sync_host.check_peer{connection_id, direction, attempt_id, hello{wire_version,name,address}, peer_proof, peer_pair_proof}`。Engine 用对端 Hello 里的公钥验证；`peer_id` 由证明过的公钥导出，线路上不再有自报的 peer_id，也不再有 `pair_ticket`。验证失败返回稳定错误：`bad_proof`、`bad_pair_proof`、`replay`、`binding_mismatch`、`resource_expired`、`protocol_mismatch`、`identity_mismatch`（ID 与已登记公钥冲突，或不等于 attempt 的 expected_peer_id/票据 dev）；失败时丢弃握手状态，不留下可复用的东西。成功才进入下面的授权决策，结果 `{peer_id, decision, session_token, trust_revision}`。

后端宣称的"已验证"一律不被接受；Engine 同时校验版本、目标统一身份的持钥证明、连接上下文、关联授权及活跃显式尝试，按设备契约决策。不承诺远端应用确认。

incoming 带有效 `peer_pair_proof`（对本地保存的未过期配对令牌验证通过）只标记“通过配对码发现”，仍返回 pending，绝不自动 allow；过期、撤销票据不授信。介绍候选也不授信。outgoing 的显式 PairByAddress/JoinByCode 可以沿用主动配对的本机信任语义，但必须由 Engine 当前 attempt_id 授权并持久化；普通后台重连不能冒充该尝试。

backend.connect 的 attempt_id 由 Engine 创建，绑定目标秘密地址、可选已知 peer_id、配对票据、原配对 Operation 和生命周期；连接取消/结束即不再允许用其授予新信任。后端不能只因 direction=outgoing 或握有地址就替 Engine 批准设备。预期身份不符返回 identity_mismatch，不覆盖旧设备记录。两端核对值由 Engine 按待定义的统一身份协议计算并展示，不采用自报 ID 哈希或插件提供的任意“匹配”结论。

allow 返回 session_token 与对应 trust_revision；pending/reject 必须返回 null token。后端只有在双方 wire verdict 都接受后，才可持 token 上报 connected 并收发内容；对方未批准时 connect 返回 awaiting_remote_approval=true，不注册内容连接。已知设备信息更新、候选落库及拒绝去重均由 Engine 执行。

peer_event 包含每连接从 1 起递增的 sequence；重复相同序号/状态幂等，不同内容冲突，旧序号不能把新连接改为离线。Engine 同时验证 connection_id/token 与当前代次，断开的 token 不得重新 connected；重新连接先 check_peer 获取新 token。disconnected 的 remote_accepted 为 false；connected 必须 true。The [runtime generation extension](identity-protocol.md#authenticated-runtime-generation) takes priority when both connections have verified generations. Remaining simultaneous connections follow the existing dialer rule. A late event from a replaced connection cannot change the new connection's state.

builtin.tailcat 通过认证会话上的 `{"t":"introduce","candidates":[{"id":"…","name":"…","address":"…"}]}` 控制消息发送介绍，与剪贴板共用串行写锁，每条最多 64 个；会话建立、状态变化及每 24 小时重发当前列表。发送写入设 5 秒截止，失败关闭会话；接收方使用本地会话 ID/token 调用 `PeerAuthority.Introduce`。禁用 `SyncState.Introduce` 同时停止发送与接收；介绍无需全局内容同步开启。

introduce 仅限已 connected、仍批准的会话，每次最多 64 个候选；名称/地址按上限校验，绝不修改已批准状态或跳过指纹核对。pairing_address 只用于显式地址导出或 Engine 创建配对码，不能放入健康状态、事件或普通初始化结果。配对票据与 rendezvous 服务仍由 Engine 管理，后端不自行创建、续期或消费配对码。

With `sync.introductions` enabled by default, the backend introduces known peers to connected sessions. The receiver calls `sync_host.introduce`. Engine [verifies the session](../../engine/internal/delivery/pairing_port.go) and stores candidates through `ReplaceVouches`. Introductions suggest candidates only. The [identity and trust](../architecture/identity-and-trust.md) approval rules still apply.

### Peer device information

The built-in peer-session backend advertises the optional wire v1 capability `device_info` in `Hello.Caps`. Both peers must advertise it. After both verdicts accept and the current authenticated session is established, each peer queues one bounded control message containing its current [device information](device-contract.md#peer-device-information):

```json
{"t":"device_info","kind":"computer","os":"macos","sync_compat_version":1}
```

The complete JSON payload is at most 128 bytes and carries no target ID or address. For `kind` and `os`, a missing field or an unrecognized string means `unknown` for that field. Ignore malformed `device_info` payloads with a readable type tag, oversize reports, reports on sessions without the capability, and duplicates after the first accepted report on that session. Unidentifiable or incomplete wire frames use the general peer-session framing rules. The optional report does not delay approval or gate clipboard transfer. On reconnect, the new session advertises the local values again.

`sync_compat_version` is an optional positive unsigned 32-bit integer supplied by the running Engine. When a valid report omits the field, record the acceptance time and leave the numeric peer version unset. Use the [device compatibility rules](device-contract.md#peer-sync-compatibility) to derive upgrade guidance. A present zero, `null`, number outside the range, or value with a different JSON type or number form makes the report malformed. Preserve the previous observation when discarding a malformed report. Receivers that only understand `kind` and `os` ignore the additional field. The compatibility value uses the existing `device_info` capability and the wire v1 control frame.

Engine derives the receiver-side device ID from the authenticated session. It checks the current session grant, the device trust and the binding authorization at commit. A peer frame cannot select or update another identity. This extension uses the built-in in-process path. It requires no new external plugin RPC, identity proof version, or pairing ticket version. Backends without this extension supply no report.

### Clipboard catch-up on reconnect

Built-in Tailcat peers negotiate the optional wire v1 capability
`clipboard_catchup_v1` in `Hello.Caps`. Each peer can query once after
publication of a new authenticated session for a previously connected binding.
First pairing, liveness probes, and route changes within an established session
do not trigger a query. Peers without the capability use ordinary sync.

The control exchange has a five-second budget from session startup. Each peer
can send at most one query, one offer, and one request. The complete JSON of
each control frame is at most 128 bytes.

| Type tag | Fields |
|---|---|
| `clipboard_catchup_query` | `t` |
| `clipboard_catchup_offer` | `t` and, when a candidate is available, `id` and `sequence` |
| `clipboard_catchup_request` | `t`, `id`, and `sequence` equal to the offer on this session |

`id` is an opaque 32-character lowercase hex candidate ID. `sequence` is
a nonzero unsigned 64-bit JSON number. The authenticated session determines the
device. Ignore duplicate, oversize, and invalid frames with a recognized
catch-up type tag. General session framing rules govern other frames.
Cancel the exchange when the session ends or is replaced. The exchange
uses the built-in backend and runs independently of ordinary transfers.

The Engine selects the latest retained eligible text candidate for the
authenticated binding and rechecks it before sending. The offer contains
metadata only. The payload uses the existing target queue and authorized route
selection. It carries the original durable `send_seq` and automatic intent,
the `reconnect_candidate` value from the offer, and a separately generated wire
transfer ID. The receive path matches the candidate ID and sequence to the
current request for the authenticated sender. The independent transfer ID
preserves the binding between a Relay envelope and its receipt. Existing
transport results and commit receipts retain their meanings. See the
[pipeline contract](pipeline-contract.md#clipboard-catch-up-on-reconnect).

## 4. 单目标发送与最后授权

The [scheduler](../../engine/internal/delivery/scheduler.go) allows one active
send and one pending send per peer **per lane**. Independent LAN reserves
a second lane for [text-only sends](../../engine/internal/delivery/peer_send.go)
with a nearby target, nonzero `SendSeq`, no file transfer and at most 64 KiB.
The two lanes can send concurrently. `SendSeq` orders native application.
Within a lane, catch-up cannot replace pending work and automatic sends
cannot replace a pending explicit send. An explicit send can interrupt an
automatic send but waits for it to release the transport.

Engine commit 后为每个目标创建独立 backend.send：backend_id、mode（automatic/explicit）、dispatch_id、operation_id、peer_id、connection_id、session_token、content_handle 和 clip 元数据。content_handle 是 Engine 签发的只读短期 token，绑定该根调用/目标与最终发送视图，不是 ContentID、租约或文件路径；不能保留给下次 Send。

clip 包含 wire_id/origin/at_ms/hash 和按原 wire 顺序排列的 parts。part.index 从 0 连续，每项含 kind/mime/name/size；内存表示映射 wire fmt，文件映射 file。mime/name 的组合遵循 wire v1，不改对端字段。origin/at_ms 来自发送构造，不用于接收方授信或历史时间；wire_id/origin 承载共用 TransferID/SourceDeviceID，其认证与有界跨后端去重遵循 0007，不能仅凭远端声称建立去重授权；hash 沿用当前 clip.Snapshot.Hash 算法（文件仅按名称/大小），不能宣称文件内容完整性校验。

每个目标实际占用 writer、准备输出 wire header 之前，后端反向调用 authorize_send。Engine 检查根调用、dispatch/handle/session/peer 的绑定，当前仍批准且 running/active、全局授权、本后端类型策略、automatic 模式下的逐文件阈值及该发送视图大小限制、引用源文件的版本。所有引用文件须在此阶段打开/校验并保留读取句柄，资源不足为 resource_exhausted；不能一边写 header 一边才发现尚未校验的文件引用已经变化。

成功得到 grant_id 和 state_revision，授权仅该次传输、该连接。开始前状态更新与授权串行确定先后；普通后端策略不追溯在途授权，全局关闭/撤销/挂起使其立即失效。mode 来自 Engine 提交来源，不接受后端把 automatic 改成 explicit。没有有效 grant，后端不得输出该 clip 的首字节。返回 source_changed/limit_exceeded/sync_disabled 等传输前失败只让此目标失败，连接保持。

后端逐 part 调用 open_send_part(grant_id,index)，Engine 返回 purpose=sync_part 的流描述，所有流属于 backend.send 根调用；随后 Engine 向后端发送 DATA，后端发 WINDOW。一次可按需打开少量流，不要求 4096 个 part 同时占满 32 个活跃流位；已接收 END 的流释放活跃槽，根调用仅保留其完成元数据/必需资源。

后端将流写入现有长连接，全部 part END 且 wire 字节完整写完后才回应 sent。传输前失败返回稳定 error；写了 header/正文后失败必须丢弃该设备连接，禁止继续读写已失步的 wire。未协商 `clip_ack` 时，成功仅证明本地写完（`local_written`）；协商后可按回执报告远端接收（`remote_received`）或丢弃（`remote_discarded`），具体等待与失败规则见下文远端接收 ACK 小节。接收确认不等于写入 OS 剪贴板或完成粘贴。RPC 中断/超时可能已经写出部分甚至全部，目标失败，不自动重发。

实现状态（§4 RPC 层）：DTO 在 `plugin/rpc/send.go`，SDK 接口 `plugin.PeerSender`/`SendHost`，Engine 侧 `plugin.PeerDispatcher`/`SendSource`，宿主实现在 `internal/pluginproc/send.go`。宿主按所属 `backend.send` 的 dispatch_id/connection_id/session_token/content_handle（常量时间比较）校验 `authorize_send`，每次发送只发一个 grant（再次请求 conflict，Engine 拒绝后可重试），`open_send_part` 须带该 grant、索引在范围内、每个 part 只开一次、同时打开的流 ≤ 4。空 part 不建流：返回 `stream_id=0, size=0` 的描述，后端据此得到空内容（零字节流没有信用额度，END 会抢在宣告它的响应之前）。真实子进程测试覆盖多 part 流式（含超过一个窗口）、授权被拒无任何 part 被打开、part 单次打开与越权请求。

Engine maintains one active and one pending send per lane for each `(BackendID, device, DeviceID)`. Independent LAN can use both lanes concurrently under the text-only rules above. Backends must not add an unbounded queue, start `Send` without Engine dispatch or replay history independently. Targets may run concurrently. Wire writes on one connection must never interleave. The root call revokes all content handles, grants and streams on return. Each operation releases its content reference when its target reaches a terminal state.

## 5. 接收准入、流与交付

后端从可信 connected 会话读到 clip header 后，在读正文之前调用 receive_open，提交会话绑定与完整 clip 元数据。Engine 校验身份、生命周期、全局开关、本后端类型策略、跨后端传输身份、part 数/总字节和每项限制，先取得跨后端去重占位再预留完整声明大小。最大 part 数为 4096，普通内存表示最大 64 MiB，内容总计最大 4 GiB，单个文件可占满总量。无符号大小转 int64 前检查，求和检测溢出。

不满足用户策略、当前限额或容量但 header 仍符合协议硬边界时，返回 discard/null；后端按声明长度读完丢弃，保持连接。身份已撤销、畸形/超协议硬上限的头不授予 drain 权限，关闭连接。不能用“为了保持连接”来接收无界长度。

For a receiver file, representation, or total size limit rejection, `ReceiveGrant{decision:"discard",reason:"limit_exceeded"}` carries a finite reason. The cross-network peer path checks the sum of declared file bytes against `sync.cross_network_file_max_bytes` before admitting the payload. The default and hard limit are 100 MiB. Zero disables cross-network file batches. Representation limits are fixed protocol bounds. Other discards omit `reason`. The built-in peer session drains the declared body and, when both peers negotiated `clip_ack`, sends `clip_ack{status:"discarded",reason:"limit_exceeded"}` only for this case. The sender's `SendResult` preserves that reason with `receipt_stage="remote_discarded"`. An older peer without a reason remains a generic discard. Without `clip_ack`, the sender retains only `local_written`. Neither RPC nor wire reason may contain filenames, paths, policy text, or raw errors.

准入成功返回 receive_id；绑定本次连接/token、元数据和预留。该 token 从响应起 10 秒内必须用一次 sync_host.receive 根调用消费，未使用到期清理预留；不能因重试 receive_open 复用或重复消费，不能以 wire_id 充当幂等授权。默认每 binding 最多 32 个未消费或正在处理的 receive，超过返回 discard 或资源错误，不无界占额。

sync_host.receive 参数只有 receive_id，其 RESPONSE 等所有 part 和 received 处理/commit 完成后发出。后端在该根调用期间按 part 顺序，以 receive_part(receive_id,index,stream) 声明 purpose=receive_part 的流；Engine 接受后发 WINDOW，后端才读网络正文并发送 DATA/END。流属于 receive 根调用，不属于短暂的 receive_part 子调用；子调用成功仅表示允许打开流，不表示正文接收成功。

每个 part 恰好一次、大小等于准入声明，按顺序推进；用 End 释放活跃流槽以容纳大于 32 个 part。Engine 只写自身私有暂存资源，不要求后端先在其目录保存文件。保留完整准入内容以按原算法验证 wire hash，再按交付时策略过滤；不能先丢掉某些内存格式却声称已验证原始全内容 hash。

全部流结束后 Engine 再检查信任/生命周期/交付策略，运行 received 处理器并 commit；成功才建立 Received/可选 History，根结果 outcome=committed。Received 槽位须在持久事务前预留，去重成功记录与可选历史同事务提交（含 persist=false），不能先存历史再发现无法发布 Received。处理期间策略变化、Stop/撤销与提交的竞争、占位及资源释放遵循[流水线状态转换](pipeline-contract.md#7-状态转换与资源交接)。此回应是本机 RPC 的交付结果，不能转成 wire v1 不存在的远端 ACK。策略变化导致过滤后为空，或处理后的提交屏障发现输入选择已不合新策略时为 discarded，不重跑 received；存储/校验/处理不可恢复错误返回稳定 error，清理半成品并发脱敏 receive.failed。

网络中断、取消、重复 part、短读、hash 不符或撤销授权均清理暂存与预留，不能形成可应用条目。若后端仍可按声明精确 drain 剩余字节，策略/存储丢弃可保持网络连接；RPC 故障、超限或无法确定剩余边界时关闭对应设备连接。父进程退出或 binding 更换不恢复半成品，不承诺对端重发。

接收完成只以 validated connection 的 peer_id 记录原始远端来源，首版要求 wire origin 与它一致；共用 TransferID 的跨后端接收按 0007 有界持久去重，同一来源/TransferID/ViewHash 的元数据冲突不得覆盖记录，不同发送视图独立接收、不合并历史。去重占位/成功记录分别随失败回收/commit 原子落库，不把 wire origin 当作未经认证的身份。标签/期限由本机插件决定，不从 wire 接收；首版永不再转发，即使处理后来源变为 plugin 或 SetSync(true)。

实现状态（§5 RPC 层）：DTO 在 `plugin/rpc/receive.go`，SDK 侧 `plugin.PeerHost`（`ReceiveOpen`/`Receive`），Engine 侧 `plugin.PeerReceiver`/`ReceiveParts`，宿主实现在 `internal/pluginproc/receive.go`。`receive_open` 只凭头部决定 accept/discard；接受后的 receive_id 单次有效、10 秒过期、每个绑定最多 32 个未用（第 33 个不询问 Engine，直接 discard）。`sync_host.receive` 是根调用，`sync_host.receive_part` 是它的子调用，part 按序到达且大小必须等于头部声明；空 part 同样不建流（`stream_id=0, size=0`）。头部超出硬限制为 invalid_argument（不可 drain）。`CallOptions.Sent` 在请求帧写出后回调，part 声明由此开始。连接层：子请求的父请求已在途中结束时，对端回复 cancelled，而不是视为协议错误断开连接（拒绝根调用与 part 声明的竞态）。真实子进程测试覆盖顺序交付（含超窗口与空 part）、丢弃/discarded、id 单次使用、大小不符与处理器的授权/顺序检查。

接收时，[`OpenReceive`](../../engine/internal/receive/peer_recv.go) 按后端实例检查连接和会话令牌。进程内回环测试见 [`engine/peerflow_test.go`](../../engine/peerflow_test.go)，双子进程 CLI 与服务验收见[同步插件工作流记录](../exec/sync-plugin-workflow.md)。

## 6a. 外部渠道 profile（0009，进程外 RPC 子集已实现）

声明 `ExternalChannels` 的后端不走 §3 的 hello/连接授权：没有设备身份、指纹或关联审批，授权只来自 Engine 里渠道“已启用”。后端在其私有目录保存凭据，向 Engine 提供渠道的远端上下文（不透明、≤ 256 字节、秘密）和自报名称，目标是一个组；Submit 的 `Targets` 只含已启用渠道，一次发送每渠道一条目标状态。回执语义随后端声明（如微信输入法只表示服务端已接受，界面不得写“对方已收到”）。接收经 `Receive` 一次交付内存中的文本/图片（暂不含文件），由 Engine 做准入与去重。退出组请求（`LeaveChannel`）仅在声明 `remote_revocation` 时存在。组成员、回执语义字段待定。

**进程外 RPC 子集**（`plugin/rpc` 的 `Spec.ExternalChannels`/`RemoteRevocation`，`internal/pluginproc/backend.go`，`plugin/serve_backend.go`）：

- Engine→插件：`backend.submit`（`transfer_id`、`timestamp_ms`、已启用渠道 ID 的 `targets`、`parts`；每个 part 是以请求 ID 为根的 `sync_part` 流，仅内存，文件 part 跳过，总量 ≤ 16 MiB）、`backend.leave_channel`（仅声明 `remote_revocation` 时存在，成功后 Engine 才删除记录）。
- 插件→Engine：`backend.register`（登记本次 transfer 的目标，必须是已启用渠道）、`backend.report`（`queued/sending/sent/superseded/failed`，未登记目标或未知 transfer 被拒绝；失败原因文本被丢弃，只保留状态）、`backend.receive`（`receive_part` 流，准入、去重与历史来源 `external` 同进程内路径）。
- `backend.authorize_channel` accepts `{channel_id,mime}` and returns `{allowed}`. The channel must belong to the calling instance and be enabled while Engine and global sync are active. Use an empty MIME for an initial request check or a specific MIME to include the active representation policy. Check again immediately before returning a publication. For original images this check requires the host-to-plugin send capability for that MIME. This request does not retain content or authorize later requests.
- Engine 为每个 transfer 保存目标表（≤ 256），全部目标终态或进程退出后清除；进程崩溃时未终态目标按失败结束，重启后重新装载。
- 外部渠道的真实子进程测试见 [`engine/pluginchannel_proc_test.go`](../../engine/pluginchannel_proc_test.go)。设备会话另有[状态更新与撤销测试](../../internal/pluginproc/peer_test.go)，身份验证、发送授权与接收准入分别见 §3、§4、§5。

An external Go backend can declare `image_files_as_images = true` in its
host-verified installation manifest. The default is false. For an enabled
channel of a declaring backend with image sync enabled, Engine projects a
single image file into one `image/png` representation before
`backend.submit`. It uses a valid PNG alternative supplied with the clipboard
file when available. Otherwise it reads the selected file through its existing
content reference and validates and converts PNG, JPEG, or still WebP input.
The input and the PNG output each have a 16 MiB cap. The decoded image has a
16-megapixel cap. Multiple files, directories, and unsupported images produce
no submission to the opting-in backend. The resulting representation follows image policy.
The original file remains in local history and retains its file semantics for
other backends.

The manifest field controls host-side preparation and uses the existing RPC
representation and handshake. The host requests clipboard-supplied PNG bytes
only for an eligible automatic file copy and an enabled channel. It discards
the optional bytes if eligibility or spare content quota is lost before import.

The approved cross-platform image target keeps this projection opt-in and
separate from original-byte delivery. Its expanded image representation set
does not change the external RPC implicitly; see the
[original clipboard image contract](original-image-contract.md#5-peer-and-external-channel-boundary).

### Provider pairing and group resolution

An external-channel plugin can implement `plugin.ChannelPairer`. Engine sends
`backend.pair_channel` with a six-digit ASCII code. An empty payload explicitly
resumes an existing provider pairing. The plugin returns a private group context
of 1 to 256 bytes and a display name after the provider confirms membership.
Engine then creates the channel through `AddChannel`. Pairing the same context
again preserves the existing channel and its settings.

Plugins use `backend.resolve_channel` with the private context to look up the
local ID before polling or sending. An empty result means the channel is absent,
disabled, or globally paused. The lookup is scoped to the calling plugin
instance. The plugin verifies that the resolved ID appears in the submitted
targets before publication and pins the provider request to that group.
Engine checks receive authorization again when it admits content.
Providers can return `unsupported` for pairing. Both methods keep the
provider code and group context out of public status and error text.

## 6. 失败恢复、权限与待实现测试

后端重启后重新 Bind、完整 ApplyState、Start，重新握手获取 session_token；旧 attempt、grant、content_handle、receive_id、流和连接事件全部失效。其他后端的 binding 与在途任务不因此失效。本地已保存身份与信任不因插件崩溃清空，未完成发送按失败结束，不重试结果不确定的 dispatch；本后端 pending 历史同步摘要按历史契约转 interrupted，不覆盖其他后端的成功/失败。

秘密字段只出现在必要的专用 RPC（地址、票据、状态快照、授权 token），不得使用通用 payload dump 日志。RPC 自由文本 error 不允许透传，日志/普通事件只写插件 ID、公开对象 ID、方法与稳定错误码。不因 Go 程序受信任而省略 Engine 端的句柄、能力、代次和配额校验。

后续必须使用本地假网络/真实子进程验证：

- 普通插件越权、旧 binding/token/connection、伪造 outgoing、缺失 attempt、配对码仅发现和介绍不授信。
- 状态大于控制帧的流式传输、旧 revision、同修订不同内容、坏快照保留旧状态、撤销等待屏障与卡死后端回收。
- Session replacement ignores late disconnect reports. Reconnect does not
  replay completed or interrupted transfer jobs. The negotiated catch-up
  exchange can independently request one eligible text candidate.
  `sync.enabled=false` cancels content work and can retain control
  connections and pairing.
- 多目标长连接复用、授权前无 wire 字节、源文件变化/限额变化、传输中断丢连接、成功不冒充远端应用。
- receive_open 拒绝后 drain 保持连接，硬上限/溢出关闭，预留过期/重复消费，超过 32 个 part 的顺序流回收。
- 交付前撤销/挂起/过滤、hash 校验后处理、persist=false、历史失败不建立 Received、半成品和配额全部回收。
- 每种错误/取消时序的原子状态与资源清理，以及地址/票据/正文/token 不进入日志事件错误。

## Global file permission (0016)

The effective backend file policy is `Settings.Sync.Files && BackendSyncPolicy.Files`.
External peer backends receive this effective policy in `SyncState.Policy.Files`; protocol version remains 1.
Engine still checks file permission and receive limits at admission.
The built-in cross-network path limits the sum of file bytes to 100 MiB by default. Zero disables cross-network file batches.
The SDK's internal content limits and resource quotas still apply to ordinary clipboard frames. The backend state publishes its effective internal per-file and total limits.
Default-cache reservations do not apply to custom receive files. All receives still obey transient resource limits.
See [desktop runtime](../architecture/desktop-runtime.md).

## Callback and state-publication ordering

Backend authority callbacks must not synchronously invoke `ApplyState`. A backend may wait for those callbacks to return while applying a suspended state. Reviving a revoked device remains a pending identity operation; it queues a coalesced Engine-owned state refresh. Stop rejects new refresh work and drains the refresh worker before releasing storage. User-requested revocations retain the synchronous state-application barrier.

## Directory extension

Directory selection references, preparation, manifests, file-policy grouping, bounds, and acceptance follow the [directory content contract](directory-contract.md). The 0024 execution receipt distinguishes specified behavior from verified implementation.

## LAN Direct control and data

The built-in Tailcat backend exports a pinned address for a new approved
peer when one exists. Before first network startup it can instead reserve
a private address with the same node public key, discovery public key and
pre-shared key, zero region ID and no embedded region. Persist the reservation
in the existing protected credentials file before sending it. Do not wait
for a relay lookup during pairing. This capability is local to the built-in
backend. It does not change the plugin RPC for ticket export.

For a reservation, both the listener and the dialer use the client DERP
map. Exclude nonpositive region IDs, avoided regions and regions without
a relay node. Choose the greatest SHA-256 digest of the server node public
key followed by the unsigned big-endian 64-bit region ID, comparing bytes
lexicographically. This requires a compatible relay directory on both
devices. The listener pins its resolved address. After identity verification,
the dialer stores the actual resolved endpoint. Ordinary startup without a
reservation retains latency-based selection.

While active with approved peers, retry failed transport startup with
exponential backoff from one to thirty seconds. Suspend and shutdown cancel
the wait. Neither device needs another LAN session or another approval.

LAN control belongs to the host. The built-in peer backend no longer advertises `lan_direct_v1` or `lan_endpoint_v1`. It accepts only the negotiated invitation extension below for LAN discovery. Ordinary cross-network sync retains wire version 1. Existing cross-network approvals grant no LAN access.

### Endpoint exchange and authentication

Only the built-in Tailcat session may negotiate `lan_invite_v1` in both hello capability lists. Keep wire version 1. Use the authenticated connection, token and peer, never a claimed identity. No invitation starts a plugin, uses Relay storage or extends plugin RPC. Loss of this session retires unused candidates. An independently authenticated review can survive a WAN disconnect.

Frame `t=lan_invite`, `v=1` is a JSON object of at most 4096 bytes. Reject duplicate and unknown keys. A is the smaller canonical device ID. B may send `op=hint` without other fields. A sends `probe` with a fresh 16-byte standard padded Base64 `id` and `purpose=add|recover`. B may reply with `endpoint` carrying the same fields, `ttl_ms` (1–30000) and `addrs` (1–4 distinct private IP:port strings). Either side may withdraw a candidate with `close` and its ID. Ignore stale or out-of-role messages. Before consent B can disclose these short-lived endpoints to the authorized peer, even across networks. Limit dialing to a matching local route within both the probe deadline and the received TTL. Never persist or log candidates.

Both peers must also advertise `lan_restore_v2` for `purpose=restore` or a reverse offer. On the authenticated current session, scan asks for eligibility, retained advertises an enabled LAN grant and quiet reports local suppression. Each has only t, v and op. Reconcile after reconnect. Quiet removes only an unrefused waiting card and cannot reset the other user's decision. D automatically starts a fresh attempt on retained when eligible. When D (missing LAN) has the smaller ID, use the normal probe and endpoint direction. When D has the larger ID, D sends an unsolicited endpoint with its own fresh ID to the smaller peer K. This reverse offer is permitted only for restore or for `recover` with D holding a seal and K a matching grant and receipt. The smaller peer always dials. K may admit restore only with an existing enabled LAN grant and an open review gate. Bind purpose and ID to the fresh TLS transcript. No fallback to add. Keep the existing setup and response limits. Limit repeated scans and reserve setup capacity for proof recovery.

Limit concurrent setup to four slots per host and responses to four probes per session per five minutes. Allow up to two probes to establish one authenticated stream. After setup exhaustion or an interrupted exchange with a valid seal, allow one 15-second wake and up to two probes for a second stream. Recheck the session, network, source and current need each time. Suppress repeat automatic cycles for five minutes per peer and sealed review. An earlier add cycle cannot suppress the first recovery of a different seal on a replacement session. A blocked restore does not spend a setup slot. Reserve the last slot for recovery when handling restore offers. A failed explicit exchange with its own seal uses the delayed wake only. Wait for another eligible event after exhaustion. No clipboard payload or user vote is retried.

For automatic add only, both authenticated peers may negotiate `lan_reapproval_v1` alongside `lan_invite_v1`. Before sealing, a broken vote exchange allows a single additional setup after a 15-second delay. Exchange `lan_invite` frames on the same Tailcat session. Both send `op=retry` with the interrupted probe's `id` only after local approval. A also supplies `next_id`, a distinct fresh 16-byte ID encoded as standard padded Base64. B must omit it. A matching notice can signal a broken stream before the local read fails. A peer that cannot continue can send `op=withdraw` with the old ID. Neither notice conveys approval for a new connection. Match both notices before reconnecting. A sends one add probe with the new ID after the delay. B matches the probe against the notice and charges the normal response budget before returning an endpoint. The existing setup slots, address limits, network generation, authorization checks and original decision deadline still apply. No new probe cycle, saved retry permission or repeated retry is allowed. An unsupported peer receives neither frame.

A discovery source contributes short-lived hints. The Engine restricts dialing to eligible local subnets. Discovery cannot establish identity, grant permission or authorize content. See the [identity protocol](identity-protocol.md) for pairing, paired recognition and proof of possession.

Both devices approve the LAN binding separately. The Engine checks the current binding ID and authorization revision before admitting an exchange. A new connection proves identity again. The file capability is optional and leaves the mandatory identity handshake unchanged.

Listeners and discovery hints live only in memory. On network notification, retain each link only if its interface name, index and address prefix are unchanged. Refresh the eligible set while scanning. Discard superseded listener snapshots before publication. Network changes on an unrelated interface preserve admitted sessions on the remaining links. Suspension, shutdown and disabling sync or LAN Direct close the listener and its connections. Removing a LAN binding ends its sessions. Removing only a cross-network binding preserves the independent LAN grant. Keep all addresses and credentials out of logs, audit, public errors and diagnostics.

For active authorized discovery, retry transient listener, advertisement
and browser failures independently. Use exponential backoff from one to
30 seconds. A permission denial stops timed retries for that run. Wake
failed sources on an explicit refresh or network notification. Retire
the old source before starting its replacement. Preserve independent
sessions and stop obsolete work on cancellation. Discovery recovery must
never delay an otherwise eligible send.

### Ordinary clipboard on LAN

An approved nearby connection carries one multiplexed session for the independent `engine:lan` binding. Either endpoint can open an ordinary clipboard stream on that socket without a Tailcat session. Closing the pairing window leaves the connection active. The same listener accepts paired recognition with valid grants. Simultaneous connections select the same primary by ordered device IDs and authenticated transcript. Retiring sessions admit no new streams. Session expiry, network retirement, sync or LAN shutdown, and revocation invalidate the affected streams.

For ordinary submissions without an explicit backend selection, the Engine registers eligible nearby devices first. It excludes those devices from other peer routes, including offline relay, for the same submission. Queue once per selected verified device. Pin its LAN binding ID and authorization revision. At execution, reacquire the current primary for that exact binding and recheck permission. A changed grant cannot inherit a queued transfer. Provider-owned targets retain their own identities. A lost receipt does not authorize another body. Keep the sender’s automatic filters, manual selection and size checks. The authenticated LAN stream admits ordinary file batches and directory snapshots up to the fixed 100 MiB ordinary ceiling regardless of the receiver’s cross-network setting. Keep the file permission, resource and protocol checks, deduplication and history publication. A route claimed by a peer or plugin grants no exemption. The sender retains the target under `engine:lan` and records the actual transport route, normally `lan_direct`. Only a positive receive acknowledgement establishes `remote_received`.

#### LAN original image negotiation

The authenticated smux stream for a clipboard view containing any original
image starts with one length-prefixed JSON control frame. Its type is
`lan_clip_caps`, its `v` is 1 and its `caps` array contains
`original_images` and `original_images_v2`. The receiver replies on the
same stream with `lan_clip_caps_ack`, version 1 and its supported capabilities.
These frames are bounded by `MaxLANControl`. Neither contains a transfer ID,
an image description, a hash, a filename or a body. The sender waits up to
three seconds within the caller's deadline. A receiver accepts at most one
subsequent framed clip on that stream. The grant is checked again before
the clipboard offer and receiver admission.

Both ends must advertise `original_images` for JPEG and TIFF. WebP, GIF,
HEIC and HEIF also require `original_images_v2`. All original parts must
qualify. A receiver rejects an unnegotiated original before `clip_ready`.
An agreement cannot be reused on another stream. PNG retains the existing
`fmt` framing and requires no capability exchange. All image data follows the
[original image contract](original-image-contract.md#5-peer-and-external-channel-boundary).

An older peer closes the unknown stream. A live session with no compatible
reply can fall back to an independently authorized alternative for the
same content view before any clipboard offer. Without a compatible route,
report `unsupported`. No image conversion or automatic downgrade is allowed.
Once the header is offered, loss of the reply cannot authorize a resend.
The original receipt recovery rules still apply. The pairing transcript,
approval state and file negotiation are unchanged.

For a known recent listener, ordinary sends may join an outstanding connection attempt within a shared 1.5-second ceiling or the earlier caller deadline. Without a candidate, do not wait for discovery except for the bounded automatic clipboard cases below.

After suspension, only a new automatic clipboard change with no available route can wait for an independent LAN primary to authenticate again. Only live primaries at suspension qualify. Match the same binding ID and authorization revision. All changes share one deadline of 1.5 seconds from runtime activation, subject to earlier cancellation. A repeated activation does not extend it. Use the normal authentication and delivery checks. Do not open a discovery window, initiate a pairing, retain a suspended send or replay a copy after expiration or revocation. Baselines, user-initiated copies, explicit sends and catch-up do not use this exception. Echo detection and cross-network policy remain unchanged.

On Android cold start, the first eligible new automatic clipboard change may also wait when no other route is ready. Snapshot only enabled, trusted independent LAN grants at Engine start. Require the same device, binding ID and authorization revision on the authenticated primary. The 1.5-second budget starts at Engine start even if the host initially suspends networking. Activation cannot extend it. A first copy with a ready route consumes the exception too. Retained clipboard baselines, explicit actions, later changes and catch-up cannot claim it. Cancellation, expiry or revocation ends the wait without replay. Keep the normal echo, content, authorization and cross-network checks.

When a queued clipboard send has an independently eligible alternative,
check the authenticated LAN primary before offering any content. Half-close
an empty multiplexed stream and wait for the peer to close its end. This
sends no clipboard metadata. Run the eligible P2P check at the same time.
Recent traffic or a matching pong alone cannot establish a direct path.
Prefer LAN on a tie. Only the selected path may offer the clipboard.

When the same content is eligible for Relay, give both checks a single
100 ms deadline. A known direct P2P path needs a fresh authenticated
reply to win the race. For stale P2P evidence, use the [bounded path
check](#peer-session-liveness-probes-and-link-inspection) within the same
deadline. A confirmed direct reply can win immediately. A DERP reply leaves
the LAN check running. If LAN fails early, use only the time left for P2P.
Do not start another check on fallback. Revalidate the winning route before
sending. Do not create a Relay transfer during the checks.
The LAN reply and the local grant check share the same deadline, including
the wait for a database connection. An unfinished check cannot authorize
an offer. Fallback still requires independent authorization before sending.
The preference deadline alone does not invalidate either session.
Without eligible Relay, retain the 500 ms LAN probe limit and the eligible
peer session as a compatibility path. Honor earlier caller and setup deadlines.
Retire a failed primary for new work and let existing streams drain.
A faster P2P reply or cancellation alone does not retire a healthy LAN primary.
Do not run idle probes or change receipt recovery after an offer.

If a queued primary becomes unavailable before an offer, only independently authorized peer routes eligible at registration may take over. Recheck the original and alternate binding identities and authorization revisions, the alternate policy and the exact view hash. Preserve the original wire ID, sequence, operation and history target. Do not start a second queue job or extend the setup deadline. A failed identity check or revocation must not enable fallback. A sequenced text-only submission up to 64 KiB can use a separate serial lane on the same authenticated session. Native application still respects send sequence.

If only the receipt stream fails after the local write, retire the primary for new work and let admitted streams drain. On a lost receipt, query a different authenticated session under the same LAN binding revision using the original transfer ID and view hash. The receiver checks its committed deduplication record for that authenticated sender. Missing evidence, expired authorization and unsupported queries cannot establish receipt. Never replay the body to recover a receipt.

The authenticated local stream carries one ordinary framed `clip`. Wait for `clip_ready` after the header and before writing the body. It preserves the wire ID, content view hash, send intent and send sequence. It applies the existing body I/O inactivity bounds. The Engine uses shared send authorization, receive admission and commit rules for clipboard content, including ordinary file policy and destination. The receiver reports the result with `clip_ack` on the same stream. A committed peer sequence counts toward the same device’s reconnect checkpoint across approved LAN and cross-network sessions. Both paths suppress duplicate automatic text for the same authenticated sender, sequence and content view. A LAN connection alone never requests catch-up. `remote_received` confirms the receive result and does not assert a native clipboard write.

If the sender loses the receipt after send authorization, it can open another authenticated local stream and use `lan_clip_result_query` with the original `id` and `hash`. The receiver checks the retained ordinary deduplication result for that sender, ID and view. It returns `clip_ack` with `received` for a processed receive or `failed` when it cannot establish the result. The lookup cannot trigger another body or clipboard application. An unavailable result leaves delivery unconfirmed.

### File control

The sender pins one device and its grant before queueing. An independent target must negotiate [file control v1](identity-protocol.md#independent-file-control-v1) on a new smux stream of the current approved session. Each side can initiate a stream. The Engine permits four concurrent outgoing transfers and one incoming offer per Engine. A second incoming offer can receive a busy rejection. Small text retains its separate queue. A file-control failure closes the affected stream without authorizing another route.

Use one 32-character lowercase hexadecimal transfer ID for all frames of an exchange. File frames use the common wire envelope and a 4 KiB limit. Only a sender can open with an offer or query. After an offer, the same sender can only cancel that transfer. A query is terminal except for the independent v1 continuation below. Reject cross-stream, mismatched and out-of-order controls.


| Frame | Fields and transition |
|---|---|
| `lan_offer` | Sender supplies a root name, directory flag, file count, entry count, file byte total, 4 MiB chunk and small-file sizes, candidate addresses, certificate fingerprint, transfer token and expiry. Entry count includes directories, fits `uint32`, and is at least the file count. |
| `lan_accept` | Receiver sends its candidate addresses and certificate fingerprint after admission, or declines with `sync_disabled`, `files_disabled`, `disk_full`, `busy`, `rejected`, or `unsupported`. |
| `lan_dial_fallback` | Receiver asks the sender to initiate the LAN connection in the other direction. |
| `lan_complete` | Receiver sends `status: received` after verified publication and history and deduplication commit. A repeated offer for a committed ID can receive the same result. |
| `lan_result_query` | Sender asks for the retained result of the original ID on an authenticated LAN control connection. The receiver returns `lan_complete` for a retained commit. It can return `lan_file_resume` only under the conditions below. Otherwise it rejects with `lan_accept` and `reason: rejected` or closes without a result. An active receive can exhaust the query deadline. |
| `lan_file_resume` | Independent file control only. A JSON object carries `t` equal to `lan_file_resume`, `v` equal to 1 and the original `transfer_id`. Only the querying sender can issue one matching `lan_offer` on that same authenticated stream. |
| `lan_cancel` | Either end can end the transfer with `user_cancelled`, `source_changed`, `lan_unreachable`, or `disk_full`. |

The receiver checks for a retained commit before opening the destination. A query alone cannot start a receive. The sender never retries a LAN file on another route.

1. Before the first offer write, an unavailable stream allows one replacement. After a write attempt, query the original ID on a freshly authenticated stream under the same grant. Only a matching completion proves delivery.
2. Wait for an active receive to finish. Check current policy, authenticated sender, binding ID and revision, transfer ID and retained commit. Only a live admission record that still permits publication and has no commit can produce `lan_file_resume`. Close this permission durably before the first exclusive rename, or when abandoning the receive. Use the deduplication lifetime and entry limit for these records. A missing or expired record cannot supply proof.
3. Automatic continuation requires a matching positive acceptance on the first stream and an unused replacement. Recheck the offer metadata, destination and policy. Keep the transfer ID and issue new data credentials. After another interruption the sender can look up the receipt but cannot issue a third offer. The one data reconnect under live control remains separate.
4. A missing, rejected, unsupported or mismatched result leaves delivery unconfirmed. A later explicit retry of that history item and target checks the original grant and manifest and queries first. A retained receipt can confirm the original delivery even when the history copy has a different modification time. Only a matching manifest and continuation permit one new offer. Never send on startup.
5. A fresh file submission starts a distinct transfer even if history reuses the same item. Keep an existing recovery entry for that item and target through setup, admission and the receiver's decision. A rejected offer leaves that entry intact. Replace it only after positive acceptance and before serving the manifest or file bytes. If storage fails, close the transfer without serving data. A late confirmation can clear only its own transfer.

The sender waits up to 20 seconds for the offer decision. Offers carry at most 16 literal private IPv4 or IPv6 ULA candidates. The data endpoint filters candidates to eligible local interface subnets and opens at most six listeners. The receiver first attempts four direct TCP connections to the sender. If that fails, the sender connects to the receiver and writes a transfer ID and token binding before reversing the HTTP/2 roles. Establishment has a 1.5-second budget in each direction. Data connections use TLS 1.3 with mutual SHA-256 leaf certificate pinning and HTTP/2 ALPN. The endpoints keep the ephemeral key pairs in memory for one transfer. A certificate allows reconnection for up to 24 hours after issuance. Every HTTP request carries the transfer token as a Bearer credential. Certificate fingerprints and transfer tokens encode 32 bytes as unpadded base64url. The payload uses the negotiated LAN connection set. DERP and Cloud Relay can never carry it. Candidate addresses, fingerprints and tokens stay out of logs, diagnostics, audit and public errors.

Requests are scoped to `/v1/transfers/{id}`.

| Endpoint | Payload |
|---|---|
| `GET /manifest?cursor=<n>&limit=<n>` | Up to 1000 entries per page. Entries carry a file ID, relative path, size, mode, modification time and directory flag. The receiver requires exact file bytes, file count and entry count from the offer. The manifest and its index use memory proportional to entry count. |
| `GET /files/{file_id}/chunks/{chunk_index}` | For files over 4 MiB, the receiver pulls up to four 4 MiB ranges concurrently. The sender computes BLAKE3 while streaming each range and sends `X-Chunk-Blake3` in the trailer. The receiver verifies it before checkpointing the range. `HEAD` on the same endpoint returns the digest without sending the body for cross-session checkpoint validation. |
| `POST /batch` | For files at most 4 MiB, one request can name up to 256 files totaling at most 16 MiB. The response streams records with a 4-byte file ID, 1-byte status, 8-byte size, file bytes and 32-byte BLAKE3 digest. |

Each chunk GET and batch POST carries one `X-Unic-Verified-Bytes` header with the receiver's cumulative verified byte count. The decimal count ranges from zero to the offered total. It includes revalidated checkpoint data and the bytes verified before the request or parallel chunk wave. The sender rejects invalid counts with HTTP 400 and uses only increasing samples for in-flight progress. The final authenticated `lan_complete` remains the delivery receipt. A progress sample cannot confirm delivery.

A chunk or batch error detected after streaming starts can report `source_changed` in the `X-Unic-Error` trailer. A chunk can also report that error in a 409 response before streaming. Batch status `0` marks a file record with bytes and a digest. Status `1` reports a source change before any file bytes for that record.

The sender waits 60 seconds for transfer progress or a receipt. Opening a source file and completing a file body or chunk refresh this timer. The receiver can reconnect once when the pull reports that the data path is unavailable. This reconnect uses the same active control connection and transfer ID. Persistent checkpoints support a later explicit send. See the [directory content contract](directory-contract.md#lan-direct-preparation-and-receive) for staging, path validation and resume ownership.

## Source application metadata

Clipboard content and history preserve optional source application identity and cached PNG icons.
See the [source application contract](source-application-contract.md) for capture attribution, resource bounds, and transport semantics.

## Built-in peer-session body lifetime

The built-in session reader applies the 30-second body I/O inactivity budget to each blocked underlying body read or write while consuming a declared clip body. It refreshes the corresponding deadline for the next I/O call and clears it outside the body. This is an inactivity bound, not a 30-second total transfer limit. Waiting for a new clip on an idle authenticated connection has no body deadline.

A receive error or aborted batch ends that session instead of draining an unfinished rejected body. The ordinary receive failure path closes file readers and removes unpublished staging; it never publishes a partial directory. Fresh authenticated session recovery remains available. Valid complete batches may still drain intentionally skipped parts under the same blocked-read bound. This prevents a cancelled or disconnected sender from retaining receive staging indefinitely when transport EOF is delayed.

### Original image parts

The built-in peer transport negotiates `original_images` in `wire.Hello.Caps`.
A target without the capability cannot receive a send view containing a
JPEG or TIFF representation. The operation reports `unsupported` with an
upgrade hint for that target. The sender uses the same rule for an offline
target with a saved Relay route. Legacy PNG parts use the existing format.

The new part uses `kind="image"`, MIME as `name` and the exact original byte
count as `size`. Supported values are `image/jpeg` and `image/tiff`, up to
128 MiB before compression and within the receiving Engine's total limit.
JPEG bodies carry the original bytes. TIFF bodies can carry a Zstandard
frame with `zstd_bytes` equal to its wire length. The wire cap allows up to
1 MiB of frame overhead and the frame window is at most 512 KiB. The receiver
reserves space for the original size and rejects short or oversized output.
When dropping a part before admission, it skips the encoded size without decoding.

The original-image component of the clip hash uses the existing format
prefix and original size followed by the binary SHA-256 of the original
body. The receiver hashes the restored bytes while staging them and
checks the clip hash before committing. External Go channels use the [plugin capability declarations](plugin-contract.md)
for JPEG, TIFF, WebP, GIF, HEIC and HEIF independently of peer negotiation.
The host requires an enabled authorized channel, sync and Images policy,
and the declared direction and MIME. Processor restrictions still apply.
The RPC limit remains 16 MiB total per submission or receive, subject to
stricter host limits. The host stages inbound originals in private storage,
checks size, digest and container, and releases failed reservations.
Only original encoded bytes may cross this boundary for a declared original.

WebP, GIF, HEIC, and HEIF use a distinct `original_images_v2` capability.
A v2 peer also advertises `original_images`. Direct and saved offline Relay
routes reject these four MIME values when the peer lacks v2. The receiver
rejects an unnegotiated v2 image part. These parts carry their original bytes
without TIFF packing. PNG/JPEG/TIFF compatibility remains. The wire rules are in the
[original clipboard image contract](original-image-contract.md#5-peer-and-external-channel-boundary).

### Legacy large-file capability

The built-in P2P transport retains `large_files` in `wire.Hello.Caps` for wire v1 framing compatibility. An incoming `clip` header with a file above 2 GiB from a peer without that capability closes the session. On that P2P transport, ordinary clipboard send and receive admission apply the current cross-network limit. LAN Direct uses its own negotiated capability and data plane.

### Concurrent receive handlers

The RPC reader accepts a receive root before its child requests, but their handlers run concurrently. An admitted child waits for its granted receive root to publish state, bounded by the grant expiry and call cancellation. The proxy then checks both the actual parent ID and receive ID. Handler scheduling cannot turn a valid admitted part into a permission failure. Unknown grants, mismatched parents, duplicate consumption and out-of-order parts remain rejected.

## Peer session liveness probes and link inspection

Built-in `peer_sessions` connections support lightweight authenticated control frames `{"t":"ping","id":"<nonce>"}` and `{"t":"pong","id":"<nonce>"}` (wire version remains 1). No periodic background probes run while idle:

- When `NetworkGeneration` advances (e.g. host sleep/wake or interface change), the built-in session backend resets dial backoff for disconnected peers and launches a bounded asynchronous `ping`/`pong` warmup probe (4s timeout) on each live session. Sessions that fail to respond while idle are closed promptly so fresh recovery starts before the next clipboard copy. Probe waits for the write slot and for the pong use independent `4s` budgets. Active bulk body transfers with I/O progress within the body idle timeout (`30s`) and sessions whose sender still awaits a `clip_ack` are not falsely closed by a concurrent probe.
- When a queued send selects P2P and its authenticated session has had no inbound activity for five seconds, the built-in backend checks the selected session. One second covers the write slot, ping write, and matching pong. Inbound activity during the check, recent body progress, or an active clip send can keep the session alive. If the session is still idle after a timeout, the backend closes it and wakes the dialer. Engine can immediately select an eligible Relay route for that delivery. A send racing session publication uses the normal dispatch barrier. This liveness check does not run transport path discovery.
- Before choosing eligible Relay over a `stale` observation, check the current authorized P2P session once if policy permits. With or without a LAN competitor, allow at most 100 ms for the authenticated reply and transport check together. Require `direct` on the same connection and network generation before the deadline. Discard late results. A replacement session cannot inherit the result. Leave other unknown reasons, known indirect paths and missing sessions on the usual routing order. Keep this check independent of the link display cache.
- The built-in backend and Engine apply [authenticated runtime generation](identity-protocol.md#authenticated-runtime-generation) before dialer priority. A newer verified generation can replace an older one without a probe. Equal or unavailable generations retain the existing election rule. If the preferred old session blocks an authenticated candidate, the built-in backend probes that session and retries publication after it closes. This check uses the existing probe and transfer protection.

## Distributed trace propagation

`rpc.Clip` and the built-in `wire.Clip` header (wire version remains 1) carry an optional `traceparent` string (`json:"traceparent,omitempty"`) formatted per W3C Trace Context v00 (`00-<32 lowercase hex>-<16 lowercase hex>-<2 lowercase hex>` with non-zero trace and span IDs). `tracestate` and `baggage` are prohibited.

- Engine sets `traceparent` only when the outbound `unic.sync.send` span is sampled; unsampled sends omit the field.
- The built-in session layer sanitizes inbound `wire.Clip.TraceParent` before `sync_host.receive_open`: malformed peer values are silently discarded as empty and never reject a valid clip.
- External `peer_sessions` backends may omit or pass through `traceparent` on `rpc.Clip`; protocol compatibility with older peers and plugins is preserved. See section 13 of the [observability contract](observability-signals-contract.md#13-sampled-distributed-pipeline-and-mobile-traces).

### Peer send ordering

The sequenced clip adds optional `send_seq` and `send_intent`. The RPC DTO
uses a decimal string for `send_seq`. The session wire uses a JSON number.
The intent is `automatic` for clipboard sync, `explicit` for ordinary manual
sends including history resend, or `share` for a system share of any type.
A share uses the same manual scheduling and one payload and receipt. The
receiving host handles files normally, leaves text in history and can also
save a single image independently of its clipboard representation. Older
peers that validate only the original two values reject `share`.
Zero or omission indicates an
unsequenced send. Wire v1 receivers ignore unfamiliar JSON keys. The Engine
sends these RPC fields only to an in-process backend that opts in. External
plugins continue to receive the existing shape through the strict decoder.
- Optional in-process capability `plugin.PeerLinkInspector` (`LinkSnapshots`, `ProbePeers`) exposes sanitized per-peer link status (`connected` / `connecting` / `disconnected`, finite path category `direct` / `derp` / `peer_relay` / `unknown`, `latency_ms`, and `last_checked_ms`) for explicit user-triggered connection refreshes. For `builtin.tailcat`, incoming paths use fresh `Server.Status()` snapshots and outgoing active checks may run one bounded `Client.DiscoPing` during manual refresh, network-change warmup or the stale send check, reducing the result to a finite category inside `internal/tcnet` without feeding passive OTLP path metrics. Backends that do not implement `PeerLinkInspector` continue to work unchanged.

## Transfer progress reporting and remote receipt ACK (0034)

`peer_sessions` backends may report throttled outgoing transfer progress and remote receipt confirmation within one live `backend.send` root call:

- **`sync_host.send_progress`** (backend → Engine, optional, nested under the live `backend.send` root): carries `{grant_id, stage, bytes_sent, total_bytes, part_index?}`. `stage` is `"sending"` or `"awaiting_receipt"`. `total_bytes` must equal the declared sum of `Clip.Parts`; `bytes_sent` must be monotonically non-decreasing within the grant and `<= total_bytes`; `"awaiting_receipt"` requires `bytes_sent == total_bytes` and cannot revert to `"sending"`. Payloads contain no filenames, paths, content or addresses. Backends that never call `sync_host.send_progress` remain valid and degrade to indeterminate `sending`.
- **`SendResult.receipt_stage`**: optional finite enum `"local_written"` (default when omitted), `"remote_received"`, or `"remote_discarded"`. `"remote_received"` means the remote Engine received, verified and committed the clip (`outcome == "committed"`); it never proves remote OS clipboard writes or user paste. `"remote_discarded"` means the peer cleanly drained and discarded the clip under its policy, deduplication or quota rules.
- **`SendResult.reason`**: optional finite `"limit_exceeded"` only with `receipt_stage="remote_discarded"`. The Engine retains a `TargetDiscarded` state and adds a target error with code `limit_exceeded`. A missing reason remains `TargetDiscarded` without a target error.
- **Wire v1 `clip_ack` negotiation and deadlock discipline**: wire version remains `1`. `wire.Hello` adds optional `"caps": ["clip_ack"]`; `clip_ack` is enabled on a session only when both peers advertise `"clip_ack"`. When enabled, the receiver sends an authenticated control frame `{"t":"clip_ack","id":"<wire_id>","status":"received"|"discarded"|"failed"}` via a bounded asynchronous write queue (never blocking `recvLoop` on the write lock). The sender releases its session write lock immediately after writing the last body byte, reports `stage="awaiting_receipt"`, and waits up to 30 seconds for `clip_ack` without holding the write lock. For ordinary sends, disconnect or ACK timeout after local write fails the target (`unavailable` / `timeout`) while retaining `receipt_stage="local_written"` (uncertain remote outcome; never auto-retried). Legacy peers without `"clip_ack"` complete immediately on local write with `receipt_stage="local_written"`. Cancellation, suspension, global sync disable or trust revocation immediately cancels the ACK wait so revocation barriers are never delayed.
- The authenticated `clip_ack` frame may include `"reason":"limit_exceeded"` only with `status="discarded"`. Unknown or misplaced reasons are ignored by the sender. The wire version remains `1` and the optional field is safe for existing peers.
- **Receiver-side progress and user-initiated discard**: Engine tracks in-flight `peer_sessions` receive byte progress directly while consuming `ReceiveParts` streams (no additional plugin RPC method is required). When the receiving user discards an in-flight receive, Engine immediately stops disk writes, deletes unpublished staging files, releases reservations and returns `outcome="discarded"` to the backend. The session immediately enqueues `clip_ack{status:"discarded"}` before draining remaining body frames so the sender can abort mid-body and transition to `TargetDiscarded` (`receipt_stage="remote_discarded"`).
- **Wire v1 `clip_framed` mid-body cancellation**: When both peers advertise `"clip_framed"` in `wire.Hello.Caps`, clips are sent with `framed: true` and 64 KiB length-prefixed body chunks terminated by `0x00000000` (part end) or `0xFFFFFFFF` (sender cancel). Either peer cancelling mid-body terminates cleanly at the next 64 KiB boundary without closing the authenticated P2P session (avoiding transient offline flaps), and the receiver classifies `0xFFFFFFFF` as `CodeCancelled` (distinguishable from connection drops). Legacy peers without `"clip_framed"` fall back to unframed `SendClip`.

Built-in chunk continuation can negotiate authenticated receiver byte
progress. The sender uses those reports for its chunk inactivity timer. A
verified chunk acknowledgement remains the basis for resume, and `clip_ack`
remains the receipt for delivery. [Chunk continuation protocol](hybrid-relay-contract.md#54-p2p-to-relay-continuation)

## Small online delivery controls

The built-in peer session stays on wire version 1. Both peers must advertise `relay_hedge_v1` and negotiate `clip_ack` to use the controls. The Engine uses them only for eligible [small online deliveries](hybrid-relay-contract.md#44-small-online-deliveries-with-releasable-relay-quota). The peer clip and the encrypted Relay clip carry the same delivery ID and an optional `hedged` marker. The immutable view is the SHA-256 of the normalized wire clip, including its body hash and metadata. The trace parent is omitted from the digest.

The authenticated frame uses `t="relay_hedge"` and a nonempty `id` of at most 96 bytes. The receiver accepts frames of at most 512 bytes. States carry these fields.

| State | Additional fields | Meaning |
| --- | --- | --- |
| `progress` | `consumed` | Positive consumed PNG bytes on the original session. The sender accepts only an increasing value within the declared size. |
| `query` | `view`, `nonce` | Exact immutable view and request correlation. |
| `pending` or `unknown` | `view`, `nonce` | An unresolved result or no existing result for the authenticated delivery. |
| `committed` or `discarded` | `view`, optional `nonce` | Receiver outcome. A queried reply echoes the nonce. An unsolicited result is valid only on the original session. |

`view` uses 64 hexadecimal characters. `nonce` uses 32 hexadecimal characters. The session uses the bounded asynchronous control queue. It rate-limits result queries to one per 100 ms. The sender allows at most six queries per operation, with backoff starting at 200 ms and capped at 2 s. The sender validates authorization, session, ID, view, nonce and the original deadline. A successor session may resolve the delivery through a correlated query.

PNG progress is coalesced using a minimum 1,024-byte increment and 100 ms interval. It records consumed bytes. Receiver content validation and the commit determine success. The receiver keeps independent route claims and uses the existing durable deduplication lifetime and entry limit for matching outcomes. The default lifetime is seven days. The default limit is 100,000 entries. When receive policy persists history, the history write and deduplication entry share a transaction. A delivery without history persistence records the deduplication entry. Cancellation and authorization loss invalidate new result use. Device addresses, credentials, clip bodies and filesystem paths are absent from these controls.

## Interactive channel registration

Interactive backends may additionally use [management operations](plugin-rpc-contract.md#management-profile) for provider-specific approval. The provider must serialize its pairing lease with CLI pairing and release it on cancellation, timeout and shutdown. Only a registered, enabled channel can resolve for content traffic. A completed remote association can be recovered explicitly if local registration was interrupted.
