---
paths:
  - app/android/src/main/java/Pairing.kt
  - app/android/src/main/java/PairingNearby.kt
  - app/android/src/main/java/GuidePairing.kt
  - app/android/src/main/java/DevicesPage.kt
  - app/harmonyos/shared/fingerprintCat.ts
  - app/ios/Unic/Devices.swift
  - app/ios/Host/DeviceConnection.swift
  - app/desktop/internal/desktopmodel/devices/connection.go
  - app/ios/Unic/DeviceReview.swift
  - app/ios/Unic/PairMethods.swift
  - engine/internal/devices/invite.go
  - engine/internal/devices/invite_runtime.go
  - engine/internal/devices/invite_reapproval.go
  - internal/landirect/identity.go
  - internal/landirect/pairing_link.go
  - engine/internal/transport/lan/discovery/window.go
  - engine/internal/transport/lan/discovery/presence.go
  - internal/store/lan_invite.go
  - internal/wire/invite.go
  - engine/api/transfers.go
  - engine/api/devices.go
  - engine/internal/devices/types.go
  - engine/internal/devices/handshake.go
  - engine/internal/devices/record.go
  - engine/internal/devices/session.go
  - engine/internal/devices/pairing.go
  - engine/internal/devices/service.go
  - engine/internal/delivery/reconnect_catchup.go
  - engine/internal/delivery/relay_send.go
  - engine/internal/transport/relay/manager.go
  - engine/internal/delivery/peer_backend.go
  - engine/internal/delivery/backend_status.go
  - engine/internal/policy/service.go
  - engine/devices.go
  - engine/engine.go
  - engine/plugins.go
  - engine/api/plugins.go
  - internal/store/backend_instances.go
  - app/service/internal/host/bindings.go
  - internal/localapi/bindings.go
  - internal/localapi/peers.go
  - internal/identity
  - internal/rendezvous
  - internal/store/devices.go
  - internal/store/lan_binding.go
  - internal/store/history.go
  - internal/store/store.go
  - internal/store/candidates.go
  - app/service/internal/host/node.go
  - internal/localapi/api.go
  - app/service/internal/server
  - app/service/cmd/unic/cli.go
  - app/service/cmd/unic/pairing.go
  - app/service/internal/host/sync_backends.go
  - internal/localapi/sync_backends.go
  - internal/localconfig
  - app/desktop/internal/desktopui/internal/plugins
  - app/desktop/cmd/unic-desktop/gui.go
  - app/desktop/internal/desktopui/live.go
  - app/desktop/internal/desktopui/internal/browse/history_metadata.go
  - app/desktop/internal/desktopapp/refresh
  - app/desktop/internal/desktopapp/devices
  - app/desktop/internal/desktopapp/plugins
  - app/desktop/internal/desktopmodel/devices.go
  - app/desktop/internal/desktopui/live_devices.go
  - app/desktop/internal/desktopui/internal/devices/devices.go
  - app/desktop/internal/desktopui/internal/devices/fingerprint_cat.go
  - app/desktop/internal/desktopui/internal/devices/pairing_qr.go
  - internal/session/engine.go
  - internal/session/catchup.go
  - internal/store/reconnect_catchup.go
  - internal/session/probe.go
  - internal/wire/wire.go
  - internal/plugins/tailcat
  - plugin/rpc/identity.go
  - plugin/serve_peer.go
---
# 设备身份、信任与配对

Engine 统一管理“对端是谁、是否被信任、经哪条后端路径可以收发”：设备身份、配对（6 位码 / 完整票据）、按后端实例的设备关联（binding）和设备介绍。

## 现状

The device service projects private records into [public device contracts](../contracts/engine-contract.md#public-data-contracts).
The SDK returns fresh projections directly. It clones retained subscription
snapshots on each read. The store and the sync policy evaluator use the same
`api.BindingSyncPolicy` methods for validation and defaults. Store records keep
private addresses and authorization revisions out of public projections.

- **身份**：每台设备一把 Ed25519 密钥，首次启动由 Engine 生成，存 `<DataDir>/identity/device.key`（0600，目录 0700）；公钥登记在库的 `meta.identity.public`。DeviceID 由公钥导出（26 字符 base32）。密钥缺失、损坏或与登记不符时启动失败，不会重新生成。与任何传输密钥（如 tailcat 节点密钥）无关。
- **握手**：插件后端只搬运字节，Hello/转录/签名/验证都在 Engine（`engine/internal/devices/handshake.go`：`IdentityHello`→`IdentityProve`→`CheckPeer`）。证明绑定后端提供的连接上下文与双方新鲜 nonce；nonce 记忆防重放，握手 60 秒过期、单次使用。同一 ID 配不同公钥、或同一公钥配不同 ID 为 `ErrIdentityConflict`，不覆盖记录。
- **设备与关联**：`devices` 一行一台设备（`pending`/`trusted`/`revoked` 墓碑）；`device_bindings` 一行一条“设备×后端实例”路径（`pending`/`authorized` + 独立 `sync_enabled` 总开关 + 按 `text`/`images`/`files` 分方向的自动化同步/接收策略 `policy`，默认全 `bidirectional`）。握手通过（`recordPeer`）只会建立 `pending` 设备与 `pending` 关联；待批准设备上限 64（`tailcat_host.go`，仅限新设备与回流的墓碑；超限 `CheckPeer` 返回 reject，此时配对码/票据已被消耗）。有效权限 = 设备 `trusted` ∧ 关联 `authorized`（`allowedPeerOn`、`trustRevision`）。单路径 `policy` 仅在后端实例策略范围内收紧自动同步发送与接收，用户显式手动发送忽略该自动化策略；修改 `policy` 只递增 `revision`（CAS）不递增 `auth_revision`，不断开既有会话也不取消在途传输，仅影响之后新开始的传输。
- **Approval**: `TrustDevice` requires the user-checked fingerprint and returns `identity_mismatch` on mismatch. It does not authorize a binding. The service host's `Node.Approve` calls `ApproveDevice` with the fingerprint, device revision and complete pending binding ID/revision set. One SQLite transaction checks that set before trusting the device and authorizing all bindings. Added, removed, revised or changed bindings invalidate the whole approval. An already trusted device still requires a fingerprint check for new bindings.
- **Signed Relay profile**. Engine signs the origin, mailbox and delivery token for a specific trusted peer when both sessions negotiate multi-origin support. The receiving Engine verifies the profile using the paired device key and checks that the mailbox derives from that key and origin. The [Relay profile contract](../contracts/hybrid-relay-contract.md#31-信箱标识与路由交换relay_profile) defines the signature.
- **撤销**：`RemoveBinding` 只撤一条路径；`UnpairDevice` 一个事务内置 `revoked` 并删除全部关联，事务提交后另行丢弃该设备的担保（`DropIntroducer`，非原子，错误被忽略）。桌面 reject 等价于 unpair（留墓碑），被拒设备再拨入会以 `pending` 回来并占用名额。已有会话在 `PeerEvent`/状态屏障（`pruneSessions`）里按信任修订失效。被撤销设备再次出现只回到 `pending`，需重新批准。`store.AddBinding` 在 `remote_context` 变化时会把关联重置为 `pending`，但当前唯一调用路径（`recordPeer`）总是传空上下文，此路径不会触发。
- **指纹**：`identity.Fingerprint(a, b)`，两端公钥按字节排序，对 `"unic/fingerprint/v1\x00"‖a‖b` 做 SHA-256 取前 16 字节，显示为 8 组 4 位大写十六进制，双方各自计算；比对时忽略空白与大小写。DeviceID 为 `SHA-256("unic/device-id/v1\x00"‖公钥)` 前 16 字节的小写 base32（26 字符）。
- **Pairing code**: `CreatePairingCode` registers a ticket through rendezvous `/v1/web-pairings` and returns a one-use `NNN-NNN` code valid for at most 300 seconds. `rendezvous_url` selects the endpoint; `app/service/internal/host/node.go` applies `UNIC_RENDEZVOUS_URL` only when the saved setting is empty. Only one ticket is active; a new ticket replaces and consumes the previous code. `JoinByCode` resolves a `unic-pair` ticket containing the issuer public key, backend descriptor and 128-bit token. It connects through the issuing backend instance and requires the expected DeviceID. The token is not sent; PairProof uses `HMAC(token, transcript)`. Successful `pairUsedBy` verification consumes the ticket and records its `ticket` provenance without granting trust. An unsupported backend returns `unsupported` without a tailcat fallback.
- **Ticket kinds in rendezvous**: the same code service holds `unic-pair` tickets (device pairing) and `uc-web-try` tickets (temporary transfer with the browser page, 0022). `unic recv` refuses a `unic-pair` code with `pairing_code`; `unic device add` refuses a `uc-web-try` code as not a unic pairing code. A temporary transfer peer has no device identity: it is never written to `devices`, has no fingerprint and gains no trust. Its address, token, code and link are secrets and follow the pairing ticket rules.
- **完整票据**：`ExportPairingTicket` / `JoinByTicket`，文本形式 `unic-pair:…`，不经 rendezvous。内置 `builtin.tailcat` 会话层在初次异步传输启动失败后，`PairingAddress` 与 `Connect` 会在活跃运行期间按需重试 `Transport.Start()` 并重新拉起入站监听，不会因 0 已配对设备时的单次启动失败永久停留在 `unavailable`。桌面入口：`unic device add|addr|list|remove|approve|reject|suggestions|suggest-*`；HTTP `/v1/code`、`/v1/join`、`/v1/pairing-ticket`、`/v1/peers`（含 `PATCH /v1/peers/{id}` 改名与 `DELETE /v1/peers/{id}[?revision=N]` 解绑）、`/v1/pending[/{id}/approve|reject]`、`/v1/candidates[/{id}/pair|ignore]`。
- **介绍**：全局 `sync.introductions`（默认开）经同步状态下发给后端；Engine 只把设备 `trusted`、关联 `authorized` 且有地址（≤8192 字节）的设备作为 peers 交给后端；`builtin.tailcat` 的 `internal/session` 读取 `SyncState.Introduce`，在认证会话建立、状态变化及每 24 小时把当前担保列表分批发送（每批 ≤64）；接收方使用本机会话 ID/token 调用 `PeerAuthority.Introduce`（外部后端对应 `sync_host.introduce`）。消息与内容共用串行写锁，发送失败关闭会话；关闭介绍开关后停止发送与接收。收到的 `Introduce` 须来自已连接、令牌与信任修订都匹配的会话；ID 须合法、非自身、非介绍方、有地址，名称非法则丢弃名称（仅格式校验）；每次 `introduce` 调用最多 64 个候选；已有设备记录的 ID 跳过。候选保留 7 天（未被重复担保即过期），每介绍方最多 128、总计最多 256。`PairCandidate` 发起一次普通拨号（无 token），之后对方不在线则在 24 小时内按 1→15 分钟退避重试；`IgnoreCandidate` 可忽略/恢复。介绍方被 Unpair 时丢它的担保（`RemoveBinding` 不丢），已建立的设备不受影响。

Renaming a trusted device or clearing its alias increments the device revision.
Because live sessions include that revision, the device service stops the old
LAN session, publishes the current peer state and wakes LAN recovery. Reconnection
uses the existing grants and sync policy. A manual reconnect advances
the same revision without changing the alias or any grants. Both operations use
the same session refresh. An offline peer starts a new dial cycle when its
trust revision changes. If state publication fails, the existing refresh worker
tries once more using current grants without repeating the device mutation.
See `TestReconnectDeviceOnlyReplacesSelectedSession` and `TestSendAfterPeerRename`.

### Independent LAN binding storage

Engine reserves `engine:lan` outside the plugin ID grammar. After identity verification, `StageLANBinding` stages the device and pending path in one SQLite transaction. No schema migration or startup grant is required. Pending LAN rows contain no endpoint, ticket or certificate. Staging does not schedule a transfer. A cross-network approval alone cannot authorize LAN. Desktop and Mobile
share [explicit pairing scope](../contracts/device-contract.md#unified-device-pairing).
A reviewed ticket can include a separate LAN grant. Nearby review can propose
a missing built-in path without persisting it before bilateral consent.
After both devices confirm both paths, they exchange private dial hints
over the authenticated pairing socket before committing a new peer binding.
The built-in backend can issue the hint without Internet access. Each
approval transaction stores the hint with the grant before LAN readiness.
Closing the LAN connection immediately after pairing or restarting offline
does not discard the hint. On network recovery the ordinary peer handshake
establishes the session and records the resolved address. See the
[offline rendezvous rules](../contracts/sync-backend-contract.md#lan-direct-control-and-data).

Android setup uses the same Nearby window and fingerprint review as the
Devices tab. Switching to cross-network setup closes the window. Choosing
a temporary label only selects a peer. Neither the onboarding screen nor
its completion flag grants trust.

After approval, the [network worker](../../engine/nearby.go) can recognize an authorized peer outside the pairing window. One [foreground window](../../engine/internal/transport/lan/discovery/window.go) owns all eligible interfaces. Each first-contact socket retains its local scan lifetime and deadline so a replacement cannot accept a delayed handshake. The window merges observations by full temporary instance across interfaces and refuses ambiguous labels. Only the selected interface can carry the proof. Its retirement is serialized with the local approval transaction. A learned address never supplies trust. Queued transfers and receipt recovery require the original LAN binding ID and revision on the replacement session.

## 不变量

- Devices matches a retained `PairCandidate` request before looking up the current candidate. A matching replay returns the original operation even after pairing removes the candidate. Changed parameters return `conflict`.
- Devices checks capacity before saving a new pairing request. Clearing the ignored flag and saving the retry request share one transaction. A failed write leaves the request ID free and publishes no operation. Pairing still requires explicit approval.
- Hiding a candidate and withdrawing its retry share one transaction. A failed hide preserves the previous choice. Restoring visibility does not restart pairing.
- 配对码/票据只用于找到地址并证明“持有本次票据”，不授信：出码方的设备记录只能经 `recordPeer` 以 `pending` 入库，只有 `TrustDevice` + `AuthorizeBinding` 能改（`engine/internal/devices/record.go`、`internal/store/devices.go`）。`ticket` 标记不影响授权。
- 授权必须双方各自批准：本机 Engine 只在本机一侧批准（设备 `trusted` ∧ 关联 `authorized`）后才发放会话；对端是否批准由对端 Engine 决定，后端经 verdict 互换转告（`internal/session/engine.go`），本机 Engine 不独立验证（`remote_accepted` 仅作字段校验），`AwaitingRemoteApproval` 来自后端 `Connect` 结果。
- **Fingerprint approval**: `TrustDevice` and `ApproveDevice` compare `ExpectedFingerprint` to the locally computed value. An HTTP approval carries `fingerprint`, `revision` and `bindings:[{id,revision}]`. Missing data, invalid JSON and stale revisions fail approval. GUI approval and interactive CLI approval submit the exact snapshot reviewed by the user. The manual `unic device approve <id> '<verified fingerprint>'` command requires the user-supplied fingerprint and reads the pending revisions from the service.
- `AuthorizeBinding` 要求设备已 `trusted`；`trusted` 设备被 `UnpairDevice` 后不可经发现复活，只能作为新 `pending` 重来。
- The receive transaction rechecks device trust, binding authorization, the sync switch, and receive policy before publishing history and the receipt. Device revocation, binding pauses, and binding policy updates use the same state lock as receive commit. A revocation that commits first prevents a successful receipt.
- 身份只由 Engine 验证：后端报告的“已验证”不被采信；私钥不出 Engine，后端没有任意载荷签名接口；插件只能得到 Engine 在握手中产生的 Hello/Proof 字节。
- 配对/介绍产生的新拨号只能由 Engine 创建 attempt（固定地址、期望 DeviceID、token，一次连接即作废，最多 16 个并发）；对已授权设备的常规重连由后端按下发的 peers 自行拨号，无 attempt，但除非 `CheckPeer` 返回 allow 否则没有会话。握手拒绝自己的公钥，PairProof 错误则整个握手失败。
- 票据 token 与地址（`attempt.address`、`bd.Endpoint`、票据文本、候选地址）是秘密：不进设备列表 DTO、状态、事件、错误信息（错误经 `mapNetErr` 脱敏为稳定码）。`Node.Status` / `GET /v1/status` 不签发或返回票据。桌面通过显式 `POST /v1/pairing-ticket`（`Cache-Control: no-store`）、`unic device addr` 或 GUI「生成票据」导出，最长 300 秒有效且一次性。
- 票据只能在签发它的后端实例上兑现（`pairUsedBy` 比较 `backend`），且同一票据只能兑现一次。
- 介绍只是建议：`Introduce` 只写 `candidates` 表，不创建设备、不授信；候选里的名称未经认证；介绍方的会话须仍被批准且信任修订匹配。
- 设备用户名与自报名分开存储（`name` / `reported_name`），发现与握手只更新自报名。

## 代码地图

| 路径 | 职责 |
|---|---|
| `internal/identity` | 密钥文件、DeviceID、指纹、Hello/转录/Proof、PairProof；向量见 identity-v1.json |
| `engine/internal/devices/` | 身份打开、握手状态机（`handshake.go`/`session.go`）、待批准记录与权限（`record.go`/`authority.go`）、配对码/票据/候选人/渠道配对（`offers.go`/`pairing.go`/`service.go`） |
| `engine/api/devices.go` | Device, binding, pairing and channel contracts |
| `engine/devices.go` | 公开 SDK 的设备、关联、候选人、渠道与配对入口 |
| `engine/internal/delivery/peer_backend.go`, `backend_status.go` | 向后端实例下发 peers（仅已授权）、`Introduce` 开关与同步后端状态 |
| `internal/store/devices.go`, `candidates.go` | 设备/关联/候选表与 CAS、墓碑、上限 |
| `internal/rendezvous` | 配对码服务客户端、票据编码 |
| `internal/session/engine.go` | tailcat 会话层：握手搬运、介绍收发（`introduceLoop`） |
| `app/service/internal/host/node.go`, `app/service/internal/server/server.go`, `app/service/cmd/unic/cli.go`, `app/desktop/cmd/unic-desktop/gui.go` | Service approval policy and routes; CLI and desktop clients |

## Service and desktop boundary

The service owns Engine identity, trust transactions and the local pairing API.
CLI and desktop clients submit approval snapshots through the same service route.
In a terminal, `unic pair`, `unic device add` (code issuer, code joiner, or ticket joiner), and 0–1 argument `unic device approve` run an inline interactive review flow. Issuing a code in a terminal prints the 6-digit code and an optional local terminal QR code (`--no-qr` disables it), waits for the joining device, and transitions inline to fingerprint review. Each side displays the pending request and full 8-group fingerprint; the user compares both devices independently and enters `y` to approve the displayed snapshot, `r` to reject, or `n`/Enter to decide later. A revision conflict requires a fresh review and confirmation.
For noninteractive joins or `--json` mode, the CLI prints manual approval instructions where each side's command uses that side's pending request ID.
The desktop process owns no second Engine or identity store.
The normal desktop uses the approved mygo composition and opens history directly.
The [device session](../../app/desktop/internal/desktopapp/devices/session.go) refreshes peers and pending requests from service status. A history-only refresh leaves them alone. The session retains a private snapshot of the reviewed fingerprint, device revision and binding revisions. An unchanged request keeps its review version. A changed or reappearing request requires fresh confirmation.
The [Devices page](../../app/desktop/internal/desktopui/internal/devices/page.go)
keeps fingerprint verification progress only for the displayed review version.
Changing the invitation, opening inline approval or leaving the workspace
discards the invitation bitmap and its payload.
The [approval workflow](../../app/desktop/internal/desktopapp/devices/approval.go) checks the displayed identity, revision and review version before building an approval from the private snapshot. The view submits the user's choice. A pending request never admits itself. Service replacement invalidates outstanding device results.
While an invitation or a join-wait task is open and a request is pending, the desktop shows the approval (name, fingerprint, Accept and Reject) inside that task panel. The user does not return to the device sheet. A successful `Approve` closes the task and selects the new device. Reject closes the task. The device sheet still lists pending requests as a fallback.
Android opens [Nearby](../../app/android/src/main/java/PairingNearby.kt) from Devices → Add device on API 34 and later. Each selection belongs to a live observation in the current window. Changing the reviewed request or binding revisions resets the approval controls. A recommendation can start a pairing request only after confirmation.

The Desktop, Android and iOS add-device screens open on Nearby. A four-digit label identifies a choice within a two-minute display window. It grants no trust and cannot replace a pairing code or ticket. Desktop uses the local service and the mobile hosts use the in-process binding to open the same [Engine window](../contracts/engine-contract.md#nearby-pairing). These hosts can initiate first contact or review a proven incoming peer. Approval uses the live request, fingerprint and revisions. Only mutual readiness admits the selected socket. Code and ticket entry remain independent.

Inside the desktop invitation panel (`desktopui/internal/devices/devices.go`, `desktopui/internal/devices/pairing_qr.go`), desktop renders a local, integer-scaled QR code for mobile scanning alongside both the 6-digit pairing code (`NNN-NNN`) and the explicit full pairing ticket (`unic-pair:…`). Generating the QR code never performs network I/O or logs the secret, and closing, cancelling, switching channels, or entering inline approval clears the cached QR bitmap and secret payload immediately.
When a visible six-digit code expires, `desktopapp/devices` clears the code and its wake deadline. The Devices page clears the QR image before requesting a replacement. If renewal fails, the user can refresh, change pairing channels or reopen the invitation. Ordinary UI updates cannot retry the expired code.
The host applies the global file-sync switch when projecting backend policy; this restriction does not grant or revoke device trust.
A newly trusted device emits the categorical `pairing_completed` product event after the trust transaction succeeds.
The event contains no device identity, fingerprint, binding context or pairing material. See [observability](observability.md).

## 验证

- 桌面三节点回环集成测试 `TestBuiltinSessionIntroducesTrustedDevices` 使用真实 Engine 与 builtin.tailcat 会话层，验证 A–B、B–C 配对后双向收到候选且不会自动授信；不代表真实 tailcat 隧道或多进程真机验收。
- Engine 覆盖设备/关联修订、上下文变化、缺少关联及已信任设备的指纹校验；存储触发器故障验证事务中途失败时回滚全部信任/授权。

## 规格与背景

- 契约：[device-contract](../contracts/device-contract.md)（设备/关联/撤销）、[identity-protocol](../contracts/identity-protocol.md)（密码学协议与向量）、[engine-contract](../contracts/engine-contract.md)、[sync-backend-contract](../contracts/sync-backend-contract.md)（后端侧握手/介绍 RPC）、[plugin-rpc-contract](../contracts/plugin-rpc-contract.md)。

## 缺口

- The SwiftUI client under `app/mac` is retired. The desktop uses the existing mygo and UI Kit demo composition with live service data. Native visual acceptance remains separate.
- 对象存储路径（仓库成员身份、`object_store` 票据兑现、成员排除）未实现；`object_store` 票据当前只被解析，不能使用。
- 密钥轮换、备份恢复、多设备共享身份未定义。
- 待批准设备数达上限时新握手直接被拒绝（`reject`），尚无面向用户的清理提示。

## Backend callback state refresh

A handshake that revives a revoked device records it as pending and queues a coalesced state refresh. It never waits for `ApplyState` from a backend callback. A single Engine-owned refresh worker drains these requests; Engine stop prevents new work and drains the worker before closing the store. Explicit unpairing, rejection and other revocations retain the synchronous state barrier. The pending handshake grants no session token or trust.

## Device connection refresh

A device binding reports its current connection state. When the peer-session backend has the data, it also reports a finite transport category, the last measured round-trip time and the last check time. Route and timing fields contain no endpoints or credentials.

The device lists on Desktop, iOS, Android and HarmonyOS count each trusted remote device ID once. They exclude the
local device, external channels and pending approvals. Only authorized bindings
contribute. No authorized binding means no path. If global sync, transport
policy or per-binding switches exclude every authorized binding, the device
is paused. Among enabled paths, a connected session wins, followed by a
connecting session. Only explicit disconnection on every enabled path counts
as offline. Missing connection data otherwise means unknown. A ready Relay
route alone never counts as a connected session. These rules govern display
only. The [shared cases](../../app/ios/Tests/device-status.json) exercise both
binding orders in Swift and Go.

Remote device rows place a dot at the bottom right of the avatar. Green means
online, blue means connecting and orange marks a request awaiting review.
Offline, paused, no path and unknown share a neutral dot. A short label below
the name distinguishes these states without relying on color. The local
identity has no connection dot. Device details retain the longer descriptions.
On Desktop and HarmonyOS the category icon sits on the opposite side of the
list avatar. The overview counts devices independently of the number of paths.
These display rules leave pairing and delivery eligibility unchanged.

`Engine.RefreshConnections` checks one device or all devices. A capable backend probes existing sessions, closes half-open connections and resets reconnect backoff. Backends without a probe fall back to the existing network-change signal. Connection checks do not grant trust or change binding authorization. See the [service routes](../contracts/local-service-plugins-contract.md#device-connection-refresh).

## Peer device information

After mutual approval, built-in peer sessions exchange the host-reported device category and operating system. The peer-session capability selects the optional exchange on wire version 1. A connection to an older peer remains usable. When both peers support the capability, an existing pair can fill its device records on reconnect.

Engine commits reports against the active session grant and the authorized binding. The paired record keeps the last accepted report across disconnect and restart. Whole-device revocation clears the report. Changes publish `EventDevices` and preserve approval revisions. SDK, local service, CLI and mobile expose the values for trusted devices. Desktop uses the pairing fingerprint for a remote pixel-cat avatar and uses a local identity-derived avatar for its own device. The avatar badge and the operating-system label use only the device information. Pending approval shows the pairing cat without the category badge. See the [device contract](../contracts/device-contract.md#peer-device-information).

The device report can include the running Engine's sync compatibility version.
The device record stores the optional version and the local acceptance time.
On each device query, Engine compares known versions. A valid report with no
version triggers a peer update reminder. A device with no accepted report has
unknown compatibility. Engine marks an observation as cached when no current
authorized session supplied it, including after reconnect while awaiting a
valid report. Desktop, CLI and mobile render this guidance independently of
connection and transfer state. See the
[compatibility contract](../contracts/device-contract.md#peer-sync-compatibility).

The [Devices renderer](../../app/desktop/internal/desktopui/internal/devices/fingerprint_cat.go)
uses [fingerprint display functions](../../internal/identity/fingerprint/fingerprint_cat.go)
for the pairing cat, local avatar and verification QR. These functions
accept a fingerprint or device ID. The renderer does not import the
[device key store](../../internal/identity/identity.go).

In Desktop, trusted-device details and approval requests show the pairing cat by default. Select Verification QR to display a code with the full pairing fingerprint. Select Full fingerprint to compare all eight groups and mark each group as checked. Both views offer a copy action. The cat has a localized accessibility label that describes all six traits.

The mobile device list and details use the same pixel-cat mapping. Known pairing fingerprints select the remote avatars. The local avatar uses a separate derivation from the local device ID. Trusted devices with a known category show the category as an avatar badge. Discovery suggestions and records without a usable fingerprint use a generic device icon. The existing approval flow still checks the complete pairing fingerprint.

### Pairing cat traits

Desktop and mobile derive six traits from a pairing fingerprint: ears, eyes, mouth, tail, accessory, and coat. The first ten digest bits select the five shape and accessory traits. Bits 11 and 12 retain the low two bits of the coat index. Bit 13 supplies the high bit. The eight coats in order are solid black, orange tabby, black and white, calico, silver tabby, cream, tortoiseshell, and colorpoint. Pairing fingerprint panels show the coat name and include it in the accessible image description. The same mapping also selects the coat for device avatars. The local device avatar derives its traits from a separate digest of its DeviceID.

The cat can help spot differences when both clients use the same presentation. Clients with the four-coat mapping display the coat selected by bits 11 and 12. Earlier clients use a fixed orange coat. Compare all eight groups of the complete fingerprint before approving, including when the cats look the same or client versions differ. The six visual traits yield 8,192 combinations and can collide.

## Automatic peer reconnection

On macOS each backend run admits up to two automatic outbound attempts
while disconnected. Once a session is active, new background attempts
run one at a time. Publishing an authenticated incoming session cancels
a pending automatic transport dial to the same peer. Connections that
already reached the handshake still use the session tie-break rules.
Waiting peers receive their full dial timeout after admission.
An offline peer can delay the next attempt. The backend skips a queued dial
if an incoming session has already connected. Pairing, the first attempt of a
manual connection check and incoming connections bypass this queue.
Established sessions continue to transfer concurrently.

Engine allocates a durable runtime generation before starting built-in peer sessions. A new Engine instance or an Engine resume advances it. An interface change within an active runtime preserves it.

The built-in backend uses a [verified newer generation](../contracts/identity-protocol.md#authenticated-runtime-generation) to replace the same device's older session without waiting for a probe. Engine still checks the binding and discards the old session grant. Peers with equal or unavailable generations retain the [probe fallback](pipeline.md#current-behavior).

A compatible session can start the [clipboard catch-up exchange](../contracts/sync-backend-contract.md#clipboard-catch-up-on-reconnect) after the binding has recorded a previous authenticated session. Engine binds a response to the authorized request and checks that both the session and the original candidate authorization remain current before sending.

The selected authenticated session owns Relay profile announcements and withdrawals for its peer. A withdrawal removes that peer's cached Relay route and any pending profile update. The existing device binding continues to authorize P2P delivery. See the [Relay profile contract](../contracts/hybrid-relay-contract.md#31-信箱标识与路由交换relay_profile).

## External backend host workflow

The host explicitly assembles enabled backends. Setting `plugins.instances."builtin.tailcat".enabled=false` takes effect after service restart and leaves local history and Actions available. It does not select another backend implicitly.

`GET /v1/sync-backends` lists assembled backend IDs, implementation IDs, transport kinds, external-channel classification and device-pairing support. This reports assembly, capability and local process/lifecycle availability, not remote network health. It contains no addresses or credentials. `unic device backends` exposes the same projection. `POST /v1/code` and `POST /v1/pairing-ticket` accept an optional `backend_id`; `unic device addr --backend ID` exports a ticket for that selection. Omission retains the default Tailcat behavior; an unsupported selection fails without fallback.

Desktop's invitation task selects only device-pairing backends. Plugins exposes Engine-owned text, image, file and automatic-file-threshold policies for installed Go sync backends. Schema settings keep their existing secret redaction and restart behavior. Lua plugins cannot acquire sync capability through configuration. A disabled backend stays assembled until the reported restart boundary; policy and global-sync changes still apply to the running backend set.

Implementation IDs and runtime instance IDs are distinct. The user-approved contract resolution is implemented: each external Go sync alias has independent configuration, process, data, policies and bindings; incoming pairing requests select a compatible local alias. See the [workflow receipt](../exec/sync-plugin-workflow.md). Non-P2P configuration disclosure does not establish a third-party login or object-store protocol. Real CLI/service/Go child-process acceptance covers two instances of one implementation, cross-instance pairing, per-path approval/CAS, deduplication, partial failure, child restart and configuration-context revocation. The canonical native Desktop case covers instance creation, enablement/restart, policy, pairing approval and bidirectional text. OS clipboard and user visual approval remain separate.

### Runtime instance enforcement

`engine/internal/plugins/manager.go` preserves handshake `Spec.ID` while using `api.PluginInstance.ID` for backend runtime authority and private directories. `engine/internal/delivery/backend_status.go` builds the public `api.SyncBackendInfo` snapshot for each assembled instance. `internal/store/backend_instances.go` atomically fixes implementation ownership and invalidates old instance authorizations when a changed Go configuration loads. The receiver selects a local instance through `JoinRequest.BackendID`; the ticket `be` names its implementation. Issuer redemption still checks the actual issuing instance. Protocol version remains 1.

`app/service/internal/host/plugin_settings.go` resolves immutable installations separately from per-instance Schema settings. Desktop exposes these in Plugins, selects a running compatible instance in invite/connect tasks, and displays per-instance history outcomes. `app/service/internal/host/bindings.go` maps per-path pause/remove to the existing Engine CAS/barrier operations. Device details use the same service routes and show one device with multiple paths.


## External provider pairing

An installed external-channel plugin can expose provider pairing. The local
service accepts an explicit pairing code or a resume request. Both require an
active run even when sync is disabled. Stop waits for the provider call.
Suspension cancels the call. Registration checks the original run and provider
under the commit and plugin change locks. Engine keeps the
provider group context private and creates a channel after confirmation. An
external backend resolves its private group to the local channel before
transferring clipboard content. See the [sync backend contract](../contracts/sync-backend-contract.md#provider-pairing-and-group-resolution).

### Reconnecting a selected LAN peer

The [device service](../../engine/internal/devices/lan.go) authenticates each listener port with the current grant, role and signed connection transcript. The transport uses only the IP observed on that socket. Both roles can later initiate a reconnect. Each attempt checks local trust, sync permission, binding ID and authorization revision, performs paired recognition, then checks the same grant after bilateral readiness. A revoked grant cannot authorize a dial. No pairing prompt or persistent endpoint is created.

### Private LAN recognition

The [recognition exchange](../../internal/landirect/recognition.go) accepts a bounded snapshot of trusted, enabled LAN relationships. The sender pads one offer to 64 tags. The matching tag selects an expected key for the signed proof. [Bilateral readiness](../contracts/identity-protocol.md#paired-only-recognition-v2) checks that the stored authorization context still matches. A failed match cannot initiate pairing.

### LAN session lifetime

Only the approved LAN binding owns the local session. A plugin binding update or disconnect cannot retire it. Removing the LAN binding cancels pending setup and active and retiring sessions for that peer. Removing the entire device invalidates both paths. The independent transports share a committed device sequence to prevent a reconnect from publishing an already received automatic copy again.

A scoped vote belongs to the active device and binding snapshot. On receipt of both selections, the device service stores only the mutually selected paths. The independent LAN path uses the authorization transcript as its private remote context. A reconnect verifies the peer key and readiness on a new TLS connection. Each approved clip stream rechecks the binding ID and combined trust revision. Pausing, removing or replacing the path invalidates the previous grant. Removing the independent LAN path does not tear down Relay. The [nearby runtime](../../engine/nearby.go) reconnects authorized peers outside the pairing window. It tries a verified listener on the current link and uses discovery for unresolved peers. Either peer can send over the admitted session.

### LAN review in hosts

For an existing trusted Tailcat peer, [the invitation coordinator](../../engine/internal/devices/invite_runtime.go) uses a negotiated session to find one local candidate. Only a new expected-key handshake can start a LAN-only request. Both hosts must opt in and both users must agree. [Review storage](../../internal/store/lan_invite.go) separates the durable suppression marker from proof of a final decision. After interruption only an exact current grant on the other device can complete a sealed decision. See [automatic requests](../contracts/device-contract.md#automatic-requests-for-existing-peers).

The [reapproval coordinator](../../engine/internal/devices/invite_reapproval.go) keeps one interrupted automatic add in memory only. Matching retry notices on the original negotiated session permit one fresh LAN handshake after both local votes. The new request replaces the old one under the LAN lock, retains the original deadline and requires two new approvals. The suppression marker stays in place. Restarting the app cannot revive a failed request.

Before binding sockets, each [invitation endpoint](../../internal/landirect/identity.go) tries one address per interface and subnet in discovery order. It then tries additional addresses on those subnets and single-host prefixes in their original order. A single-host prefix cannot match a different peer. This keeps IPv6 aliases from displacing a reachable IPv4 address while preserving distinct subnets on the same interface. The endpoint opens up to six listeners and the responder advertises the first four successful binds.

For manual review, the service, CLI, Desktop and Mobile binding forward a displayed request ID and path revisions to the same Engine decision. The host shows one peer with independent transport choices. An existing connection on another path cannot complete a LAN review. During approval the reader observes cancellation even after a vote. An authenticated expiry notice ends review on the other device without waiting for its local deadline. Neither the notice nor a disconnect can authorize a binding. Both sides echo the intersection before committing. If either local write fails, matching readiness still prevents a usable session. Restart requires fresh proof. The explicit endpoint fixture exercises the service without automatic discovery.

A fresh bilateral pairing window can expose a volatile proposal for a revoked key. Until mutual approval the database keeps the tombstone and no LAN path. Removing the device during review cancels the socket. The unchanged plugin handshake may independently reintroduce a pending path when a verified peer reconnects.

A live LAN grant checks the device, binding, enabled state and authorization revisions in one SQLite snapshot at each trust boundary. On a query error the session cannot transfer. No authorization cache outlives a pause or removal.

At Android startup, [Delivery](../../engine/internal/delivery/peer_backend.go)
retains device IDs and binding revisions only to restrict which authenticated
primaries can wake the first automatic copy. The snapshot cannot authorize
a connection or a send. Replacing the binding invalidates the wait even if
the device ID stays the same.

### 单端删除后的 LAN 恢复

移除端通过已有 Tailcat 会话自动确认对方仍有授权，验证局域网连接后双方各显示一条待批准记录。中断后保留记录，重新验证并重新投票。拒绝者在设备详情可重新开启邀请，不能清除另一端的拒绝。仅双方明确批准才能换代，原有 Tailcat 授权与历史不变。见[恢复约束](../contracts/device-contract.md#one-sided-lan-restore)。

[邀请协调器](../../engine/internal/devices/invite_runtime.go)按设备 ID 选择拨号端，按删除方向选择封存端。两者可以不同。[本地事务](../../internal/store/lan_invite.go)把保留端授权换代和回执一起提交，移除端须验证当前连接的证明才能补写。重启只恢复有效的持久化决定。
