# 0078 协议评审与实现验收矩阵

- 审查基线：fb52df068308fe3fff586b3b3ce42418a03b1179，2026-12-26
- 设计落点见[身份与信任](../architecture/identity-and-trust.md)及[单端移除后的重新授权](../contracts/device-contract.md#one-sided-lan-restore)。
- 状态：五项设计决策均已批准。前半部分保留第五阶段对基线的评审，文中的「现有」「拟改」「需审批」均指该时点。见[第六阶段验收](#第六阶段验收)。

## 复现与原因

准备两份隔离配置，通过已批准的内置跨网路径互信，每端恰有一个已授权 Tailcat 关联且无 LAN 关联。两端启用同步与 LAN，处于同一私网，跨网连接已认证。重新连接，不打开“添加设备”。观察两个 120 秒审核窗口长度，记录去敏后的待审批次数、设备数、各路径状态及修订。再由双方手动打开附近配对，选择原设备并批准 LAN，比较前后差异。

基线预期为自动请求数 0，手动追加复用原身份。证据来自代码、现行契约和[发现阶段交付记录](0058-independent-lan-direct.md#delivery-closeout-2026-12-19)。本轮未在真实设备复现，不把预期当作实测。

1. [升级测试](../../engine/lan_binding_e2e_test.go)明确要求关闭、重启再启用 LAN 后旧授权不变，普通单绑定和批量审批均不能绕过 LAN 审核。该要求应保留。
2. [现有发现适配器](../../engine/internal/transport/lan/discovery/tailcat.go)消费已校验的 Frames；[发现测试](../../engine/lan_discovery_e2e_test.go)自行提供 channel 和端点。现网没有这个生产消息源。旧 [LANEndpoint.Valid](../../internal/wire/landirect.go) 强制旧类型与证书字段，不能直接把新消息强转成旧公告。
3. [beginLAN 与 NegotiateLAN](../../engine/internal/devices/lan.go)在证明后登记请求，exchange 后检查同一在途请求、截止时间和取消状态，调用 ApproveLANSelection，随后 lanReady。当前没有“先保存本地最终决定，后发布 final”的可恢复边界。用户操作成功仅表示本地已投票。
4. [RecognitionAccess](../../engine/internal/devices/lan.go)要求有效授权、启用同步及 32 字节私有上下文。[resumeNearby](../../engine/nearby.go)通过 LANReady 后才交给 serveNearby。将 sealed 直接加入识别集合会破坏权限分层。恢复必须有独立的控制入口。
5. 当前授权关联保存原连接的 Transcript。[lanReady](../../engine/internal/devices/lan.go)会比较 MatchesGrant 及可选 expected。新连接的 Transcript 仅用于当前证明，补写时必须保留原始授权摘要；把新摘要当作原授权会使双方无法就绪。

## 公开契约逐项评审

| 编号及结论 | 现行条款 | 建议变更、兼容性和拒绝条件 |
|---|---|---|
| C1 必改 | [同步后端 LAN Direct control and data](../contracts/sync-backend-contract.md#lan-direct-control-and-data)、Endpoint exchange and authentication | 增加内置会话可选 lan_invite_v1，说明私网端点披露、TTL、来源撤回和资源限制。保留旧控制能力下线。未协商、非内置、无授权、旧连接均不送新帧。禁止为邀请启动插件。 |
| C2 必改 | [身份协议 §4 和 Independent LAN identity v1](../contracts/identity-protocol.md#independent-lan-identity-v1)、[LAN readiness](../contracts/identity-protocol.md#lan-readiness) | 新 ALPN 和有界已知密钥入口，规定每步方向、角色、代次、原授权与新连接的绑定。保留旧 hello、票据、首次接触、34 字节 readiness 和未知模式拒绝。需补互操作及错误向量。 |
| C3 必改 | [设备契约 §3、§5、Unified device pairing、Scoped LAN approval](../contracts/device-contract.md#scoped-lan-approval) | 增加旧设备的主动邀请、自动拒绝抑制、最终提交点和仅限原决定的恢复。过期或中断的普通投票仍失效。新路径不取代原有路径，拒绝追加不解除信任，移除不自动重建。 |
| C4 必改 | [Engine Scoped LAN decisions 与 Nearby pairing](../contracts/engine-contract.md#scoped-lan-decisions) | 为经过证明的已知设备增加无需打开 Nearby 窗口的请求来源。Nearby 的首次接触窗口不变。DecideLAN 签名不变，明确发布 final 前后的取消结果、冲突和刷新时机。 |
| C5 必改 | [本地服务 Scoped LAN requests](../contracts/local-service-contract.md#scoped-lan-requests) | 保留 POST /v1/pending/{id}/approve、lan_action、绑定修订和 CLI 语法。补充自动请求可见性、拒绝后果、重启后不再接受旧 ID。服务端不能接受客户端声明的请求来源。 |
| C6 建议新增只读字段，需单独批准 | [Engine Device](../../engine/api/devices.go)、[本地 PendingPeer](../../internal/localapi/api.go)及上述 C3–C5 | 建议增加可选布尔 LANRequestAutomatic，JSON 名 lan_request_automatic，仅自动申请为 true，缺省按手动展示。便于 UI 提示拒绝会停止自动邀请。LANRequestSent 现表示 req.voted，不能借用。旧 SDK 无需传新参数，需检查旧宿主解码与 Go 无字段名复合字面量。未支持此语义的宿主禁用自动申请，不能默认其已支持。 |
| C7 保持 | [插件协议](../contracts/plugin-contract.md)、[RPC](../contracts/plugin-rpc-contract.md)、[同步集成](../contracts/sync-integration-contract.md) | 仅使用 Go internal 中的可选内置接口和适配器，不增公开插件方法、RPC 消息或 schema。若需外部插件参与，必须另审。 |
| C8 保持 | [设备兼容版本](../contracts/device-contract.md#peer-sync-compatibility)、[可观测性](../contracts/observability-contract.md) | 新能力可拒绝且无基线行为依赖。保持旧版本间正常同步，不发原始错误、地址、凭据、摘要或内容，不增遥测计费。无需更改普通传输帧、Relay、文件路由和配对码审批。 |

**C3 的历史数据风险**　[当前 Store.RemoveBinding](../../internal/store/devices.go) 按 ID 和修订直接删除单条关联，整机撤销才保留设备墓碑。仅凭 LAN 行缺失无法区分两类旧设备。建议允许一次提示，绝不自动授权。T05 需增加旧版删除后升级和新版删除后重启两组对照。未决定前不应宣称所有历史移除都能免提示。

C6 的宿主支持判定建议采用启动时宿主显式声明。若沿用共享服务，应在客户端能力协商中增加可选 auto_lan_review_v1，在现有单一 [adapter 会话](../contracts/local-service-contract.md#adapter-session)登记能力，随心跳租约到期或代次替换撤回，停止新自动请求；内嵌 Engine 通过可选启动参数声明。默认关闭，旧宿主仅手动配对。此项同时影响 Engine 启动选项、本地服务握手及移动绑定，需按 C4、C5 评审，不能仅根据对端 wire 能力推断本机有 UI。独立 CLI 仍可处理已显示请求。无需为此新增持久化用户设置。

## 模型到 Go 及测试的映射

来源为 [M1](../../formal/lan-invite/LanInvite.tla)、[M2](../../formal/lan-invite/distributed/Distributed.tla)、[M3](../../formal/lan-invite/recovery/Recovery.tla)、[M4](../../formal/lan-invite/lifecycle/Lifecycle.tla)。M4 直接扩展 M3，审批流压缩为有序消息，仍需保留 M2 的跨轮乱序用例。

现有测试简称如下。下表中的斜线后为子用例名。所有 T 编号是拟新增验收项，不是已存在的 Go 测试名。

- U 为 [TestLANBindingUpgradeEndToEnd](../../engine/lan_binding_e2e_test.go)，S 为 [TestLANBindingLifecycle](../../internal/store/lan_model_e2e_test.go)。
- A 为 [TestLANBilateralApprovalEndToEnd](../../engine/lan_approval_e2e_test.go)，D 为 [TestLANSessionDiscoveryEndToEnd](../../engine/lan_discovery_e2e_test.go)。
- I 为 [TestLANPeerProofEndToEnd 和 TestLANRecognitionReplayEndToEnd](../../internal/landirect/identity_e2e_test.go)，N 为 [TestNearbyEndToEnd](../../engine/nearby_e2e_test.go)。

| 性质或模型动作 | 现有 Go 落点及缺口 | 已有相关测试 | 必须补的可失败断言 |
|---|---|---|---|
| T01 M1 Propose、M2 Send(hint) | [wire](../../internal/wire/wire.go)、[会话](../../internal/session/engine.go)目前有 CapDeviceInfo 协商范式。[Tailcat](../../internal/plugins/tailcat/tailcat.go)与 [PeerBackend](../../engine/internal/delivery/peer_backend.go)有内置回调和令牌校验范式。需新增独立能力和宿主接收器 | D 使用注入源，不能证明生产接线 | 双向真会话触发一次；旧端、能力缺失、插件禁用或缺失、替换会话回调均为零新帧与零拨号。原跨网同步仍可用。 |
| T02 M1 NoDuplicateInvitation、NoDuplicateDevice，M2 OnePrompt | [beginLAN](../../engine/internal/devices/lan.go)按身份与方向择优，已投票请求不可替换；[StageLANBinding](../../internal/store/lan_binding.go)检查身份和修订。新增自动与手动共用仲裁 | A/crossed、trusted，S | 同时发起、重复提示和手动选择交错后各端仅一条设备、一个有效请求、最多一次展示。迟到取消不能删掉胜者。 |
| T03 M1 NoImplicitAuthorization、MutualApproval，M2 BothClicked，M4 Evidence | [DecideLAN、exchange](../../engine/internal/devices/lan.go)检查显示快照与范围；新增自动 LAN 专用选择和最终确认顺序 | U，A/trusted、disjoint、both | 未确认、单边、选错路径、密钥不符、缺少 echo 均零有效记录和零传输。两端批准后只追加 LAN，不改变跨网策略。 |
| T04 M1 NoStaleApproval，M4 NoReplay | [设备请求发布](../../engine/internal/devices/service.go)与 DecideLAN 复核 live ID。需绑定网络代次和自动来源 | A/stale、voted-expiry、cancel | 延迟第 1 轮回调、控制帧、过期或断线后重放 final 到第 2 轮，均不落库，不关闭新请求。 |
| T05 M1 NoInvitationSpam、PreserveExistingTrust，M2 NoRepeatAfterDeny | 现有 reject 与 cancel 仅取消 lanRequest。新增本地持久化抑制及过期清理 | A/cancel，U，S | 丢弃拒绝通知后重启并重连，不再展示自动请求，原授权修订不变。取消与拒绝分开验证，显式追加仍可用。 |
| T06 M4 PublishAfterWrite、NoOrphanGrant，M3 NoExpansion | [ApproveLANSelection、approveSelectedBinding](../../internal/store/lan_binding.go)有原子审批，缺少 sealed 记录和消费事务 | S、A/partial 只涉及现有选择语义 | 分别在保存前、保存后发布前、发布后对端提交前杀进程。重开原 SQLite，未持久化不得发 final，孤立记录不能产生授权。写入失败、到期、CAS 失败同样拒绝。 |
| T07 M2 Durable，M3 NoForgottenGrant、KeepGrant，M4 NoFullPath 的反例 | [NegotiateLAN、lanReady](../../engine/internal/devices/lan.go)需要独立恢复控制入口，不扩大 RecognitionAccess | A/restart、rediscover 只覆盖既有授权路径 | 对端提交后、发证明前崩溃，双方从原目录重启。两种角色分别验证一次补写、同一授权、无新审批。普通 pending 不能恢复。 |
| T08 M2 AckRequired，M3 FreshProof、ReadyWithProof，M1 SessionCurrent | [PeerAccess、PeerConn](../../internal/landirect/identity.go)、[lanReady](../../engine/internal/devices/lan.go)目前校验当前上下文及角色。增加新 ALPN 分派和代次校验 | I，A/relay-stale-lan | 旧 proof、错误角色、错误端口、过时代次、过早 done 均不得进入 serveNearby。新连接证明不得替换原授权摘要。 |
| T09 M1 RevocationWins，M3 NoResurrection、SafeAdmission、ClosedUntilFresh | [LANGrantCurrent](../../internal/store/lan_binding.go)、LANSession.Current、[resumeNearby](../../engine/nearby.go)。补齐记录、端点和计时器的撤销屏障 | A/unpair、repair，D/remove | 在补写前、接收前及计时回调中撤销，迟到结果不能复活本地授权。仅移除 Tailcat 保留独立 LAN。验证接收方本地拒收，不断言远端同步获知。 |
| T10 M3 Bounded，M4 AfterTimer、ResetTimer | [maintainNearby、reconnectNearby](../../engine/nearby.go)与[发现 Backoff](../../engine/internal/transport/lan/discovery/presence.go)已有生命周期。缺少按恢复步骤持有的延时任务 | [TestLANListenerRecoveryEndToEnd](../../engine/internal/transport/lan/discovery/matrix_e2e_test.go)只覆盖监听恢复 | 可控时钟耗尽两次且无网络事件，截止前零换代，到期仅一次。迟到有效回复、暂停、替换和撤销清理旧任务；每步至多两次，每代至多四次主动控制发送。 |
| T11 M1/M2 EventuallyReady、AfterRetry，M3 Converge，M4 Connected、Recovered | [serveNearby](../../engine/nearby.go)仅在就绪后接入数据面。复用既有接收及历史断言 | A/restart，N，D/withdraw、expire | 从旧互信开始，经真实自动提示、审批、静默丢包或双端崩溃、恢复，核对实际接收、唯一历史和回执，再撤销并尝试新发送。永久丢包不得报成功。 |

## 联合验收与阻断项

沿用[现有目录](../../e2e/CASES.md)的 Unified nearby and ticket pairing、Approved LAN rediscovery 和 Silent LAN loss。归属为 Engine 双端测试，扩展 A、D 和 U，复用宿主内置 Tailcat、私网与隔离配置。参考[样例索引](../../e2e/samples/README.md)的 [Engine 真实接收断言](../../engine/clipboard_echo_e2e_test.go)。Runner 用 Go 测试，Scenario 只描述双端动作和结果，Driver 提供现有 Engine API、可控时钟和提交故障点，Lab 负责两份可重开的临时目录、私网接口和网关。生产路径验收禁止直接注入 discovery.Tailcat.Frames 或手工写入 sealed。

- 先保存复现基线。分别覆盖旧旧、旧新、新旧、新新，交换 A/B 角色，关闭组播仍须经过真实跨网消息。桌面与移动宿主另验前后台切换、关闭后迟到回调、同一请求的展示次数及不同语言。未具备授权设备或实际执行条件的项目记 NOT_RUN。
- 示例基线命令为 `UNIC_LAN_E2E=1 go test -race -tags unic_e2e -count=1 -timeout=4m -v -run '^TestLANBilateralApprovalEndToEnd$/(trusted|crossed|stale|cancel|restart|unpair)$' ./engine`。该命令不覆盖新增断言。检查每个子用例实际运行，跳过不算通过。故障点和时间只以阶段及计数留证，保留首败，避免记录地址、标识、票据和正文。
- 性能验收缺口包括插件缺失/禁用的空闲成本、1 与 64 个候选的控制帧和并发拨号峰值、重复上下线后的计时器及 goroutine 残留、每次确认事务次数。比较无能力基线与启用场景。预算是设计目标，尚无实测。
- 审批前需裁定 C1 的端点披露、C2 的互操作及恢复证明、C3 的最终性和拒绝语义、C4–C6 的宿主接入。具体协议向量、定时策略、多次断网和平台挂起需后续独立验证。第四阶段的单轮、两代模型不证明上述生产扩展。公开契约批准前不修改实现。

## 第六阶段验收

生产协议见[会话发现](../contracts/sync-backend-contract.md#endpoint-exchange-and-authentication)、[身份及恢复](../contracts/identity-protocol.md#known-peer-invitation)、[设备](../contracts/device-contract.md#automatic-requests-for-existing-peers)、[Engine](../contracts/engine-contract.md#scoped-lan-decisions)和[本地服务](../contracts/local-service-contract.md#scoped-lan-requests)。旧的插件和 Relay 协议保持不变。下表按前述模型属性列出可重放断言。

| 编号 | 实现与测试 | 检查点 |
|---|---|---|
| T01 | [TestInviteNegotiation](../../internal/session/invite_test.go)、[TestInviteFrames](../../internal/wire/invite_test.go) | 四种能力组合使用同一实现协商，只有双方支持才建立回调。非当前会话不能发送。拒绝未知字段、重名、越界、重复地址及外网目标。 |
| T02 | [beginLAN](../../engine/internal/devices/lan.go)、[StageAutomaticLAN](../../internal/store/lan_binding.go)、[TestLANReviewDurability](../../internal/store/lan_invite_test.go) | 单一拨号角色，手动审核占用时不抢占。待审关联和一次提示标记同事务，重复提交失败。双端检查同一受信设备的两个关联。 |
| T03 | [autoDecide](../../engine/lan_approval_e2e_test.go)、[TestInviteWriteBoundary](../../engine/internal/devices/invite_test.go) | 超范围选择和重复批准失败，单方同意未获识别凭据。断开 echo 无确认。 |
| T04 | auto-withdraw、stale、cancel、TestLANReviewDurability | 关闭 LAN 发送策略后旧决定失效。过期写入回滚，旧审核 ID 不可补写。 |
| T05 | auto-reject、auto-cancel、TestLANReviewDurability | 拒绝后重开双方配置，原跨网发送仍成功。取消与移除不再获得自动资格。旧版本删除无痕的场景按无 LAN 行处理。 |
| T06 | [SaveLANReview](../../internal/store/lan_invite.go)、TestInviteWriteBoundary、TestLANReviewDurability | 在 echo、final、proof、confirm、done 的写边界切断双向流。注入 SQLite 回滚、修订改变、过期、时钟倒退，核对封存记录及各端可用授权。 |
| T07 | auto-recover | 两端真实批准。在 A 用 SQLite 触发器阻止提升，等待 A 只有封存、B 已授权且审核号相同。停止两个 Engine，去掉故障，重开原目录，无手写授权、无端点注入及再次投票。 |
| T08 | [TestLANPeerProofEndToEnd](../../internal/landirect/identity_e2e_test.go)、TestInviteProofVector、TestInviteWriteBoundary | 不同 ALPN、用途、申请号不互通。固定证明向量对端口、转录、密钥及原审核号敏感。错误端口和丢失 done 不能就绪。 |
| T09 | TestLANReviewDurability、auto、unpair | 来源暂停、删除和整机撤销使补写失效。接收方移除 LAN 后再次发送无成功回执，不新增接收。 |
| T10 | [retryInvite](../../engine/internal/devices/invite_runtime.go)、TestInviteRetry、TestInviteLostRequest | 虚拟时间验证两次探测、15 秒单次唤醒、失效回调和两代上限。分别丢弃第一次 resume 与 confirm 后完成第二次交换，保留就绪端口。 |
| T11 | [verifyAutomaticPath](../../engine/lan_approval_e2e_test.go) | 仅启用 LAN，检查实际内容、发送方、成功回执、一条接收和一条历史，再撤销。 |

### 重放与证据边界

在私网接口可用、Go race 工具链就绪的仓库根目录运行。使用全新的产物目录保留首败。

```sh
export UNIC_LAN_E2E=1 UNIC_E2E_ARTIFACTS="$PWD/.artifacts/0078-replay"
go test -race -count=1 -run 'Test(Invite|LANReview|LANBinding|LANPeerProofEndToEnd)' ./engine/internal/devices ./internal/store ./internal/session ./internal/wire ./internal/landirect
go test -race -tags unic_e2e -count=1 -timeout=4m -v -run '^TestLANBilateralApprovalEndToEnd$/^(auto.*|trusted|crossed|stale|cancel|restart|unpair|voted-expiry|disjoint|both|partial)$' ./engine
```

本机 Windows 双 Engine 使用隔离 SQLite 配置、内置 Tailcat 会话协议和回环网络替身，LAN 通过真实私网 TLS 套接字。身份测试和双端用例需检查实际运行，跳过不算通过。写入边界断线使用内存双向流。重启用例在真实事务失败后正常关闭进程内实例。它不覆盖操作系统强杀、断电或磁盘损坏。模型中的任意消息乱序与重复不直接等同于 TCP 字节流。生产实现拒绝越序帧，仅在完整帧边界重试恢复操作，失败后按当前持久化状态重新建立连接。

- 首次自动审核超时源于错误复用无授权时会退出的附近发现运行期。已拆分邀请生命周期，在就绪后交回普通 LAN 运行期。策略撤回用例首次误传空传输集合，修正为只启用 P2P。虚拟时钟测试的计数器曾有并发读写，改用原子计数。
- 本地 `sync.local` 基准使用共享主机、两个节点和 1 KiB 文本，三轮双向验证耗时中位数分别约 307 ms 和 286 ms。该测量覆盖常规同步，未测邀请弹窗延迟或 64 个候选的资源上限。
- NOT_RUN：独立物理设备、真实跨网中继与禁组播组合、已发布旧二进制、移动端原生前后台及系统权限、桌面与移动多语言截图。尚需这些证据才能判定平台覆盖。模型结果仅见[原始验证记录](../../formal/lan-invite/README.md)。

## 7.1 可复用验收计划

| 动作与禁止结果 | 级别、角色及输入 | 归属与重放 | 基线与相邻用例 | 证据 |
|---|---|---|---|---|
| 自动邀请不得依赖手动 Nearby，不得单方开通 | E4，已互信的桌面和手机 | EXTEND mobile-to-desktop，复用原真实粘贴驱动和统一入口 | lan-paste 只接受单 LAN，Nearby 要求空配置，保留两者 | 本阶段真机 NOT_RUN |
| 断线、丢帧和进程中断不能生成授权 | 双端控制流和 SQLite，独立测试目录 | EXTEND Engine 及 devices 测试，复用原断流、时钟、存储断言 | 第六阶段五个 auto 用例及 TestInviteWriteBoundary | 只在本机测试构建验证，禁止用模拟结果替代真机 |
| 旧端不得启动新协议 | 双端 hello | REUSE TestInviteNegotiation | 四种能力组合 | 旧版本二进制另验 |

### 7.1 不变量与可重放断言

[0078 机器可读矩阵](../../formal/lan-invite/matrix.yaml)沿用下表的 T01 至 T11。按[证据核对流程](../../formal/README.md#检查验证追踪矩阵)生成本次报告。T01 的发送入口由 M1 和 M2 描述，另用[能力协商模型](../../formal/lan-invite/negotiation/README.md)检查句柄交付和发送准入。各项实际执行结果随输入快照保存。

沿用上表的 M1–M4 和 T01–T11。P 代表 `invite-protocol`，使用独立进程时从已认证的流边界开始。E 代表 `invite-engines`，在一台主机上用完整 Engine 与真实 LAN 套接字。原双 Engine 用例保留 `auto-` 前缀。最后一列为 `lan-invite` 的原生操作，编号按 LAN-01 至 LAN-22 排列，另补封存后与提升后的边界。每行只覆盖所列可观测性质，不能据此推定整个模型已在真机上成立。

| 编号与性质 | 本地选择与判据 | 原生选择（7.1 全部 NOT_RUN） |
|---|---|---|
| T01 Agreement、CurrentOnly、Propose、Send(hint) | P hello、frames 检查协商组合和输入边界 | 01 upgrade、02 automatic、22 mixed。核对同一绑定，旧端不进入协商 |
| T02 NoDuplicateInvitation、NoDuplicateDevice、OnePrompt | E duplicate 重发相同探测，双端各一个审核和决定 | 08 duplicate。原有设备 ID、指纹、来源绑定及版本不变 |
| T03 NoImplicitAuthorization、MutualApproval、BothClicked、Evidence | P boundary、store 检查单边票据，原 auto 拒绝扩大授权 | 03 approve、04 one-vote。交换投票顺序，单票不得授权 |
| T04 NoStaleApproval、NoReplay | P store 和原 auto-withdraw 拒绝过期及旧修订 | 06 cancel、07 expire。待审消失后继续观察 16 秒 |
| T05 NoInvitationSpam、PreserveExistingTrust、NoRepeatAfterDeny | P store、原 auto-reject 和 auto-cancel 检查拒绝后资格及原路径 | 05 reject。禁止新增授权和再次弹出 |
| T06 PublishAfterWrite、NoOrphanGrant、NoExpansion | P before-seal、sealed、boundary、store 在崩溃后重开数据库验证授权边界 | 09 before-seal、sealed。没有接收方凭据时不得补写 |
| T07 Durable、NoForgottenGrant、KeepGrant、NoFullPath 反例 | P grant、both、promoted 检查双方持久状态，原 auto-recover 检查原目录重启 | 10 grant、11 both、promoted。需要重启证据，不能再次投票 |
| T08 AckRequired、FreshProof、ReadyWithProof、SessionCurrent | P proof、boundary、loss 和 E drop-proof 检查证明与重发后实际送达 | 12 drop-proof。必须命中一次丢弃和第二次证明 |
| T09 RevocationWins、NoResurrection、SafeAdmission、ClosedUntilFresh | P store 和 E 全部用例检查撤销后的新发送不能走 LAN | 14 remove-lan、15 remove-source。单独移除指定路径，另一路保留 |
| T10 Bounded、AfterTimer、ResetTimer | P retry、drop-proofs 和 E drop-proofs 验证同一会话耗尽后至少 15 秒才恢复一次 | 13 drop-proofs、16 background、17 denied、18 restore。系统条件须独立取证 |
| T11 EventuallyReady、AfterRetry、Converge、Connected、Recovered | E 三项均检查实际内容、回执、唯一历史及撤销 | 19 wifi、20 no-multicast、21 no-wan。另需隔离网络探针和系统粘贴 |

[执行入口](../../e2e/README.md)和[原生实验室准备](../../e2e/mobile-to-desktop/README.md#automatic-lan-invitations)。在仓库根运行以下命令。第二条真实套接字用例需要本机允许使用 LAN 接口。Windows 上使用 Python 3 和支持 Go race 的 C 工具链。

```sh
python3 -B e2e/run.py run invite-protocol hello frames store boundary proof retry loss before-seal sealed grant both promoted drop-proof drop-proofs
UNIC_LAN_E2E=1 python3 -B e2e/run.py run invite-engines duplicate drop-proof drop-proofs --lab-ready
python3 -B e2e/test_invitations.py
python3 -B e2e/run.py plan lan-invite automatic
```

本地双进程首轮失败源于测试连接未设有效期，重启时又重新装载了一次性丢包模式。修正连接有效期并在重启前将夹具改回观察模式，保留原数据库。双进程用例主动重建本地流，不能单独证明定时唤醒。双 Engine 首轮与新目录重放分别观察到 15012 ms 和 15011 ms，期间没有重新建立 Tailcat 会话。真机需要另验单端崩溃后旧会话消失、前后台变化和系统权限恢复，不能用本地结果替代。

### 7.2 Windows 与 Android

| 范围 | 归属与复用 | 授权与基线 | 禁止结果和观察窗口 |
|---|---|---|---|
| LAN-02 至 06、14，T02–05、09、11 | EXTEND mobile-to-desktop 的 lan-invite。保留原审核事件、角色顺序、Android 真机检查与真实粘贴，替换桌面套接字和系统剪贴板驱动 | 初始 doctor 在 Windows 选择了 macOS，旧驱动离线 9 项通过。要求私有配对、Windows 授权锁和 USB 测试机 | 单票 5 或 16 秒内不得授权。拒绝、取消及移除后观察 16 秒。成功必须有 LAN 回执及 Android 粘贴，5 秒内无重复。缺设备或授权记 NOT_RUN |

### 7.3.1 Go 工具等价性验收

以第 7.2 阶段的全量 TLC 报告和第 7.3 阶段的矩阵结果为基线。使用[声明式套件](../../formal/lan-invite/suite.yaml)和[验证矩阵](../../formal/lan-invite/matrix.yaml)重跑。按用例 ID 比较配置及模块字节、目标性质、运行参数、判定、退出码、生成状态数、不同状态数和队列长度。反例逐状态比较动作、变量和值及循环回边。允许工具摘要、路径、耗时和 JSON 序列化方式变化。

76 个用例全部一致，包括 14 项正常检查、46 项错误注入和 16 项探针。Go 直接重放了旧工具保存的 62 条反例。重新执行 14 项协议回归和 3 项双 Engine 场景，24 项真机观察仍为 NOT_RUN。按保证比较全部 11 行的选择器、观测状态、注入目标及缺口，结果一致。T01 缺少能力协商性质和注入，另有 7 处未关联直接注入，矩阵预期返回 GAPS。

REUSE 既有邀请场景、驱动与环境。E2E 清单只读出口复用运行器选择器，检查矩阵时不触发设备操作。重放与证据绑定见[工具说明](../../formal/README.md)。

#### 7.2 Windows 与 Android 模拟器

EXTEND 同一 lan-invite 驱动，单独标记 windows-android-emulator。适配器仅改变设备选择和证据标签（F0），复用 F3 的 T02–T05、T09、T11 及原有时间窗口。拒绝后到达的旧批准不得激活 LAN。模拟器需通过独立 AVD 名称、启动完成、QEMU 身份和序列号检查。禁止用端口转发替代直接路由。模拟器结果不计入真机通过数。

### 7.3.2 Go AST 关联验收

按[源码核对说明](../../formal/README.md#检查-go-实现与测试)解析 T01 至 T11。去重后共 23 个实现声明、9 个测试函数、17 个测试选择项。24 条调用关系包括 T06 的保存与发布顺序。仅匹配首参数为 `"final"` 的发送，避免提前发出的 vote、echo 误触发。持久化失败时能否阻止授权仍由断流和存储回滚测试验证。

使用内存覆盖验证以下缺口，不向生产代码写入故障。

| 保证 | 改动 | 应报告 |
|---|---|---|
| T04 | 重命名取消实现 | 原方法缺失 |
| T05 | 把 Store 指针接收者改为值接收者 | 接收者变化 |
| T06 | 仅在部分分支写入确认，或替换 sealed 子测试 | 存在绕过写入的路径，或缺少指定子测试 |
| T08 | 增加测试参数，或修改证明函数体 | 签名无效，或相对基线的声明变化 |
| T10 | 移除对 retryInvite 的直接调用 | 缺少关键调用 |

## 7.4 能力协商与直接错误注入

T01 枚举四种能力组合，正常检查生成 96 个状态，其中 64 个不同，队列清空。只让 A 支持时，`ignoreRemote` 在第 4 个状态错误交付句柄。双方支持时，`disable` 在第 4 个状态遗漏句柄。`staleSend` 在第 6 个状态允许已退役的本地句柄发送。两个无故障探针分别见证双端发送和混合版本完成协商。模型假定会话已认证，不验证真实设备的互信建立或拨号。

下表记录另外七项单独注入的首次违例或循环。故障只在模型中启用。每项对应[矩阵](../../formal/lan-invite/matrix.yaml)中同模型组的性质，保留正常检查的时序假设。

| 保证 | 注入 | 性质 | 反例 |
|---|---|---|---|
| T06 | recovery/retainRejected | Converge | Missing 中 B 缺少记录，拒绝后仍保留两条 open，第 5 步起停顿。授权未扩大，但队列无法排空。 |
| T07 | recovery/downgrade | KeepGrant | 第 2 步换代时双端 grant 退回 sealed。只检查记录未删除会漏掉这次降级。 |
| T07 | lifecycle/loseCommit | KeepGrant | 第 11 步 B 提交授权，第 12 步崩溃使其退回 sealed。 |
| T08 | basic/keepReady | SessionCurrent | 第 13 步 LAN 断开，旧 ready 仍为真。 |
| T08 | lifecycle/dropProof | ReadyWithProof | 第 16 步 B 进入 ready 时证明代次为 0，当前代次为 1。 |
| T11 | distributed/lostRetryOffer | AfterRetry | A 不发送第二轮 offer，状态 9 回到 8，B 一直停在第一轮。 |
| T11 | lifecycle/silentProof | Connected | 换代后 B 不回复 proof。第 24 步起停顿，A 已重试两次，队列为空。 |

按[统一流程](../../formal/README.md)执行 `all lan-invite`，对每个 TRACE 目录运行 `replay`。核对矩阵时分别检查直接注入、运行证据和真机观察，探针不可代替直接注入。

#### 7.2 隔离 Engine 与模拟器网络验收

EXTEND mobile-to-desktop，复用 automatic、approve、one-vote、reject、cancel、remove-lan 的操作顺序、观察期和禁止结果。F0 测试适配，沿用 0078 F3 的 T02–05、T09、T11。两进程使用各自新目录，先对比指纹再显式批准 Tailcat，之后才开启自动审核。单边票据不得生效。审核后强制核对真实路径、内容和唯一接收。只验证 Engine 协议和应用内数据，不覆盖生产网卡枚举、原生 UI 和系统剪贴板。

#### 7.3 单端删除后的重新授权设计验证

F3，仅设计。沿用 T02、T03、T04、T05、T06、T07、T08、T09、T11。先删除一端 LAN，保留另一端同一身份的旧授权，延迟旧消息，再显式重开、投票、换代、撤销。禁止自动弹回、单票晋升、重放、破坏旧授权、旧会话可用或撤销后本地复活。验证双方在线、均同意且最终可靠时可重新建立连接。两台设备、一个新请求、两次传输代次、一次崩溃、一次丢包，独立核对请求、落盘与新鲜证明。复用 0078 生命周期的确认顺序。Go 与设备验收待设计批准后单独执行。

[M6 协议提案与反例](../../formal/lan-invite/asymmetric/README.md)已完成有界检查。安全性 1,672 个不同状态，进展性 72 个。12 个故障和 4 个可达性探针均命中并重放一致。建议在删除端显式发起，保留端带旧授权复核，双票后换代。进展假设保留端提交前无故障，提交后只允许一次证明丢失和一次崩溃。新用途及交互待批准，新增 Go 和双端验证 NOT_RUN。

#### M6 实施与交接

五项决策已批准。F3，基线 fb52df068308fe3fff586b3b3ce42418a03b1179，保留工作区 0078 变更。EXTEND invite-engines 和 invite-protocol。复用 invitations.py、pairedPair、lanReview、restartReviewed、verifyAutomaticPath 和独立 SQLite 目录。D 分别取较小和较大 ID。删除后无主动重开不得提示，K 拒绝后保留旧授权，重开须重新双票，实际 LAN 收发且唯一历史，再次移除须立即拒收。T02–T09、T11 的禁止结果与界限见 M6 表。双 Engine 只证明真实套接字与合成剪贴板。原生桌面和手机手势需另验。

#### M6 不变量与实现证据

| 保证 | 实现检查点 | 回归与可观察结果 |
|---|---|---|
| T01、T05 ExplicitOnly | `lan_invite_v1` 与 `lan_restore_v1`、restoreDecision、RequestLANRestore、StageLANRestore | hello、frames、restore-store。未验证 K 的请求不抑制首次 add。单端删除后静默观察 500 ms，重启也不把旧授权当作请求。 |
| T02 OneReview | 同一会话的消息 ID、lanPending、K 的持久化拒绝标记与 rearm 比较 | restore-store/reject、restore-low。重复 offer、拒绝后换 ID、重复 rearm 不产生第二次有效审批。 |
| T03 BothClicked | K 发 shown，D 在本次投票后发 vote，K 本次同意后发 echo。DecideLAN 只准 LAN | restore-low、restore-high。单票不产生 D 授权，混入 Tailcat 失败。 |
| T04 NoLateDecision | DecideLAN 的活动请求及修订、reviewAutomatic 的锁内复核 | restore-high 在 D 投票后取消，下一次请求拒绝旧回调。restore-store/timeout 校验超时回滚。 |
| T05 KeepOld | K 复用已授权行，SaveLANReview 只在匹配 final 后修改 | restore-store/reject、rollback、success。拒绝和中断保留原上下文与回执，成功仅推进一代并保留策略。 |
| T06 WriteFirst、ReceiptRequired | D 的 SaveLANReview 先于 final，K 在同一事务换代与写回执，D 通过 ReviewSecret 补写 | boundary、before-seal、sealed、restore-store/delete。孤立 seal 无权接收。 |
| T07、T11 Restored | watchInvites、invitePurpose 分离拨号与封存角色。K 提交后使用现有证明恢复 | restore-restart 重启两端，restore-peer 只重启 K。D 分别为较大和较小 ID。恢复后两端上下文相同且与旧值不同。 |
| T08 FreshProof | inviteProof 的当前连接 transcript、实际监听端口和原请求 ID，lanReady 按实际拨号方向执行 | proof、boundary、restore-high、restore-restart。旧流证明、错误端口无法得到就绪会话。 |
| T09 NoResurrection、SafeAdmission | SaveLANReview、ReviewSecret 校验修订及当前来源，LANGrantCurrent 保护准入 | restore-store/stale、source、revoke。所有恢复用例要求 LAN 独占传输、唯一历史和回执，最后移除并拒绝新传输。 |
| T10 有界重试 | retryInvite 已消耗首流时从延迟步骤开始。claimCycle 按 peer 和 seal 区分重连冷却。受阻请求不消耗建流预算 | retry、restore-wake。以失败事务退出为故障观测点，15 秒之前不能就绪，23 秒内须恢复，期间无新审批。 |

双 Engine 用例在 Windows 运行，真实套接字，私有 SQLite，合成剪贴板。`restore-peer` 首先复现 K 单独重启后 D 在旧冷却期内停滞。首次 race 批量中的 `restore-low` 曾在 verifyAutomaticPath 调用位置失败，原始汇总没有保留具体子断言。单独复跑及后续批量均通过时仍保留这个未定位的风险。原生 `reauthorize` 要求隔离的桌面端和 Android，执行步骤见[双端验收](../../e2e/mobile-to-desktop/README.md#one-sided-restoration)。原生点击、权限及实际系统粘贴未被 Engine 验收覆盖。

```powershell
$env:CGO_ENABLED="1"
$env:UNIC_LAN_E2E="1"
go run ./tools/formalcheck matrix lan-invite --snapshot
go run ./tools/formalcheck all lan-invite
python -B e2e/run.py run invite-protocol hello frames store restore-store boundary proof retry loss before-seal sealed grant both promoted drop-proof drop-proofs
python -B e2e/run.py run invite-engines duplicate drop-proof drop-proofs restore-low restore-high restore-restart restore-wake restore-peer --lab-ready
python -B e2e/run.py doctor lan-invite reauthorize
```

### M7 自动恢复与待批准

F3，基线 fb52df068308fe3fff586b3b3ce42418a03b1179 加工作区。[模型和反例](../../formal/lan-invite/pending/README.md)覆盖到 Seal。删除后不再要求显式发起，重启不能复用票，拒绝后只能由本人重开。T06、T10 和封存后恢复沿用原模型。更新 device-contract、sync-backend-contract、identity-protocol、engine-contract、local-service-contract。

EXTEND invite-protocol、invite-engines、lan-invite。复用上方重放命令、原 Runner、双端驱动、隔离数据与合成内容。D 为删除方，K 为保留方，交换 ID 顺序。M6 的手动触发与抑制断言仅供历史对照。

| 保证 | 实现和验证 |
|---|---|
| T01、T02 Verified、OneReview、InlineOnly、Visible | watchInvites、RestoreStatus、projectDevice。hello、frames、restore-low、restore-high 和两端 UI 测试检查当前会话、自动进入待批准和无强制弹窗。原生 reauthorize 操作前观察双方列表。 |
| T03、T04、T08 BothClicked、FreshVotes、FreshProof | DecideLAN、reviewAutomatic、StageLANRestore。restore-restart 在首票后关闭并重开两个独立数据库，检查待批准行仍在、截止时间及旧票清空，拒绝旧回调。 |
| T05、T07 RefusalWins、Silent、Quiet、Durable | RefuseLAN、RemoteLANRefused、RearmLAN。restore-store、restore-restart 验证两端独立拒绝，单方重开后观察 500 ms，另一端拒绝令牌不变。双方分别重开才可继续。 |
| T09、T11 NoResurrection、Handoff | SaveLANReview、verifyAutomaticPath。restore-wake、restore-peer 验证证明重试、授权换代，实际 LAN 单路径收发和唯一历史，再撤销拒收。 |

Windows 双 Engine 不能证明手机生命周期或原生点击。原生 reauthorize 需隔离配置和双方实际操作，预期稳定同网 30 秒内分别出现一行，刷新三次不重复。原生验收和独立复核需单独记录。

## 双 Engine 统一验收

| 操作与禁止结果 | 角色与输入 | 入口 | 基线与相邻场景 | 证据 |
|---|---|---|---|---|
| T01–T11 复用[矩阵](../../formal/lan-invite/matrix.yaml)中的邀请子集，禁止重复审批和重复交付 | E3，同机两端，合成数据，获准使用私有 LAN 和多播 | EXTEND [engine dual-lan](../../e2e/README.md#dual-lan) | 保留双端授权、文件、附近设备父测试和 invite-engines 原有 8 项，用例超时和断言沿用 Go 测试 | 检查当前提交的组回执、子回执和清理结果，未执行的真机项单独交接 |

## 7.5 开发与批量验证

F3，T01–T11，REUSE。按[门禁流程](../../formal/README.md#pr-ci)执行完整套件。
用原有 invite-protocol 验证协商、存储和进程边界，用 invite-engines 在同一主机启动双 Engine 验证交付、重试和单边撤销恢复。沿用原 Runner、驱动、限时和清理断言，不新增设备操作。

修改共享 Recovery.tla 应识别 recovery 与 lifecycle。开发时按 F3 验证受影响的性质，完整批次运行所有模型。双 Engine 在完整验收中单独执行。对每份 TRACE 重新执行 TLC 并比较目标及状态轨迹，缺失回归、失效快照或跨提交收据必须阻断。原生 lan-invite 的 NOT_RUN 逐项保留，继续按上方真机验收表交接。

## 7.7 通用门禁等价性

F3，T01–T11，REUSE。以同一 Git 提交为起点，在独立工作树运行旧编排，在当前树运行 [Go 门禁](../../formal/README.md#pr-ci)。保留既有 7 组模型、所有故障、探针和 Go 选择项。`invite-protocol`、`invite-engines` 继续交给已有 E2E Runner，设备角色、临时目录清理和超时沿用原用例。真实原生 `lan-invite` 观察仍需独立授权。

逐项比较状态数量、目标和所有轨迹，核对重放结果与矩阵的声明、调用、缺口和各套件计数。允许耗时、工具摘要及证据路径变化。拒绝无效注册、未知业务域、过期事件和没有实际运行的 Go 测试。用独立小模型核对新增域的选择、变异及重放，不把接入测试计作产品验收。

## Interrupted add after both local approvals

F3, EXTEND T01–T05, T08 and T10. The reapproval model refines the single initial invitation in the distributed model. The first admission consumes the durable prompt marker as before. Only one replacement can use the same pending binding. No votes or eligibility survive a restart. The model abstracts a current mutually capable Tailcat session, the original deadline and unchanged authority. Progress assumes delivery of both notices, a surviving session and sufficient time for one successful LAN challenge. Stop includes refusal, expiry and invalidation. No automatic retries after a second cut.

Run `UNIC_LAN_E2E=1 python3 -B e2e/run.py run invite-engines reapprove cut-again cancel-retry late-vote --lab-ready`. Two isolated Engines on private sockets cut the echo after both votes. Require a new request ID on each host after at least 15 seconds, unchanged expiry, no stale decisions, no grant after one new vote and LAN-only delivery after both. Cut the second exchange and observe no third request across another delay. Keep the original Tailcat path. Physical Mac and Windows approval, mixed versions and independent protocol review remain separate observations.

## Parallel Nearby interfaces

F3, EXTEND T02 and the existing Nearby selection and Desktop pairing suites. The NearbyLinks model checks one review, exact interface scope, current admission, label ambiguity, scan ownership and publication after a network notification. Progress assumes delivery and a usable second interface when the first fails. The model abstracts the existing bilateral decision and does not model packet delivery. The Engine fixture uses actual local listeners and a controlled browser to remove and reintroduce a link, reject a stale handle and keep the original deadline. Replay the [multi-interface case](../../e2e/CASES.md) and the [Desktop sheets](../../app/desktop/e2e/README.md). The physical lab requires a Mac and a Windows host with a shared LAN behind a non-shared eligible adapter. In both directions require one matching peer on each sheet, matching fingerprints, no grant after one approval, and verified delivery in both directions with every non-LAN path paused. Run on disposable profiles only.
