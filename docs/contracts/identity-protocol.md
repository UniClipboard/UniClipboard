# 统一设备身份与配对协议 v1

- 状态：已批准（2026-11-08）；`internal/identity` 已按本文实现并通过向量。本文只定义密码学协议、编码与向量，不改变插件 RPC 帧格式。
- 日期：2026-11-08。
- 依据：[身份与信任](../architecture/identity-and-trust.md)、[设备契约](device-contract.md) §2–3。
- 向量：[`vectors/identity-v1.json`](vectors/identity-v1.json)，由独立脚本按本文规则生成；实现必须逐字节复现。

The built-in peer-session backend also supports the [authenticated runtime generation extension](#authenticated-runtime-generation). The v1 encoding and vector remain valid.

## 1. 目标与非目标

目标：(1) 设备身份独立于任何传输；(2) 远端必须证明持有登记的身份私钥，并把证明绑定到本次连接/仓库；(3) 重放、跨连接复用、降级、同 ID 异钥都被拒绝；(4) 用户可以靠一个与传输无关的指纹核对对端。

非目标：不提供密钥轮换、备份恢复、多设备共享身份（另定显式协议）；不提供内容机密性（P2P 由传输层承担，对象存储由对象协议承担）；不防御同用户权限下的恶意本机进程。

## 2. 原语与编码

- 签名：Ed25519（RFC 8032，纯 Ed25519，无上下文/预哈希）；哈希：SHA-256；MAC：HMAC-SHA256。仅使用标准库实现，不自造原语。
- `field(x)` = `u16_be(len(x)) || x`，`len(x) ≤ 65535`。所有整数大端。所有被签名/哈希的字节串都以带 NUL 结尾的 ASCII 域前缀开头，不同用途的域前缀互不相同，避免跨用途签名复用。
- 比较密钥、MAC、摘要一律常量时间。

## 3. 身份

- 本机身份是一个 Ed25519 密钥对，由 Engine 首次初始化时用 CSPRNG 生成，**与任何传输密钥（如 tailcat 节点密钥）无关**。
- `DeviceID(pk)` = `lower(base32_nopad(SHA256("unic/device-id/v1\0" || pk)[:16]))`，26 个字符。ID 由公钥导出，因此同一 ID 不可能对应两把不同公钥；若收到 ID 与公钥不匹配，或已登记 ID 的公钥不同，按“身份冲突”拒绝且不覆盖记录。
- 私钥存放：`DataDir/identity/device.key`，内容为 `UNIC-ID1\n` + base64(32 字节种子) + `\n`，权限 0600（目录 0700）。写入走临时文件 + fsync + 原子 rename + 目录 fsync。读取时重新导出公钥，格式不符、权限过宽、符号链接越界或与 `unic.db` 登记的公钥不一致时失败并报稳定错误，**不重新生成**。
- 私钥不离开 Engine，不通过 RPC 暴露；插件只能请求 Engine 对“本次握手转录”签名（§4.3），没有任意载荷签名接口。

## 4. P2P 身份证明（peer_sessions）

### 4.1 前提：传输上下文绑定

后端必须提供 `context_binding`：一个 ≤ 256 字节、**双方独立算出同一值**、且对本条传输连接唯一的字节串。例如 tailcat 使用“字典序排序的两端节点公钥 + 连接标识”。它的作用是把身份证明钉在这条连接上，防止中继/跨连接复用。实现注记（tailcat）：当前 tailcat 的 context_binding 由两端各自新鲜的 Hello nonce 保证每条连接唯一，而不是节点公钥加连接标识；传输层的对端密钥认证仍是前提。这与上例的构成不同，但满足“双方算出同一值且每条连接唯一”的要求，其他后端按同一要求自行取值。

传输本身必须已完成对端密钥认证（tailcat/WireGuard 满足）；后端若提供不了绑定值，不得声明 `peer_sessions`。

### 4.2 Hello

`Hello` = `u8(n) || versions[n] || pk(32) || nonce(32)`，`versions` 为支持的协议版本（本文为 `1`），`nonce` 为 32 字节 CSPRNG 随机数。发起方（dialer，记 I）与响应方（R）各发一个。选定版本为双方列表的最大公共值，无公共值则拒绝（`unsupported_version`）。Hello 整体进入转录，因此对版本列表的任何篡改（降级）都会使后续签名失效。

### 4.3 转录与证明

```
T = SHA256("unic/transcript/v1\0" || u8(kind) || field(context_binding) || field(Hello_I) || field(Hello_R))
Proof_I = Ed25519(sk_I, "unic/proof/v1\0" || 0x49 || T)      // 'I'
Proof_R = Ed25519(sk_R, "unic/proof/v1\0" || 0x52 || T)      // 'R'
```

`kind` = `1` 表示 peer_sessions。角色字节使 `Proof_I` 不能被当作 `Proof_R` 反射回去。双方在收到对方 Hello 后各自计算 T，收到对方 Proof 后用对方 Hello 中的 `pk` 验证。验证由 Engine 完成；后端只搬运 Hello/Proof 字节，其“已验证”之类的断言一律不被接受。

接受条件（全部满足）：版本选定成功；`pk` 长度正确，`DeviceID(pk)` 与已登记设备（若有）一致；签名验证通过；`nonce` 在本次尝试中未用过；从发出 Hello 起不超过 60 秒。任一失败：关闭连接，不留下可复用状态。

重放防护来自：双方新鲜 nonce + 连接绑定。Engine 对每次握手尝试保存 nonce，完成/失败/超时后丢弃；旧 Proof 在新连接上因 T 不同而无效。

### 4.4 配对令牌证明（仅配对码路径）

票据携带 128 位一次性 `tok`。入码方（I）不在线路上发送 `tok`，而发送：

```
PairProof = HMAC-SHA256(tok, "unic/pair-token/v1\0" || T)
```

出码方用本地保存的 `tok` 验证后立即作废该码（并通知 rendezvous consume）。这样窃听或恶意传输中继拿不到可重用的令牌，且证明绑定了本次转录。`PairProof` 只证明对方拿到过这张票，**不授信**：通过配对码进入的设备始终等待出码方用户批准（配对码与统一身份的原则不变）。

<a id="authenticated-runtime-generation"></a>

### 4.5 Authenticated runtime generation

The built-in backend can advertise identity versions `[1, 2]`. Identity version 2 keeps the existing Hello layout, 32-byte nonce size, and transcript construction. The nonce contains 24 fresh CSPRNG bytes followed by the nonzero runtime generation as an unsigned 64-bit big-endian integer. Both identity signatures and the pairing token proof cover these bytes through the existing transcript.

Peers use the generation only after they negotiate identity version 2 and Engine verifies the peer signature. A version 1 implementation parses the same Hello layout and treats the entire nonce as opaque. The peer-session wire version remains 1. The extension uses the in-process authority path and leaves external plugin RPC messages unchanged.

Engine advances the generation before each active runtime, under the exclusive data-directory lock. The counter survives Engine and process restart. It starts at one and uses an eight-byte big-endian value in profile metadata. Engine commits the counter with SQLite FULL synchronous mode or stronger before advertising it. Suspension followed by activation advances it. A network change within one active runtime preserves it. If Engine cannot allocate a durable generation, it advertises version 1 and uses the existing liveness probe.

For one authenticated device and authorized backend binding, a higher verified generation supersedes a lower active generation. Engine remembers the highest published generation for the binding while the local Engine instance runs. A lower verified generation cannot revive an older connection. The watermark advances only when Engine accepts an authenticated, authorized connection as connected. Equal or unavailable generations use the existing session election and liveness probe. Generation values stay out of public APIs and logs.

## 5. 指纹（人工核对）

```
FP = SHA256("unic/fingerprint/v1\0" || min(pk_A,pk_B) || max(pk_A,pk_B))[:16]
```

显示为 32 个大写十六进制字符，每 4 个一组共 8 组（128 位）。两端独立计算，与传输、配对路径无关，所以同一对设备经不同路径看到相同指纹，可记住“已核对”。

长度取 128 位是有意的：不使用提交-揭示的短 SAS 时，中间人可以对双方各自选择公钥来碰撞指纹，64 位只需约 2^32 次尝试，不够安全。界面可以分段展示、允许扫码/复制比对，但不得截短后宣称已核对。

## 6. 配对票据与入口

任何声明了配对能力的同步插件（不限 tailcat，P2P 或对象存储均可）都可以用同一套入口添加设备，由 Engine 统一处理，插件只提供自己的接入描述 `acc`：

1. **6 位配对码**：Engine 把票据登记到 rendezvous（`/v1/web-pairings`，沿用既有约束：`NNN-NNN`、5 分钟、一次性、限速），入码方输入后 resolve 得到票据。
2. **完整票据**：票据编码成一段文本（`unic-pair:` + base64url 的 JSON），可复制/粘贴、命令行传递或二维码；不经过 rendezvous，用于配对码服务不可用或不想经过第三方时。

两种入口得到的票据完全相同，之后的流程也相同；短码只负责“找到票据”，不授信。是否使用 rendezvous 是 Engine 的全局设置，插件不直接访问 rendezvous，也不自带配对码机制，所以新插件无需实现码服务即可获得短码配对。

The ticket kind is `unic-pair`, version 1. Removed ticket shapes are rejected without compatibility branches:

```json
{"v":1,"kind":"unic-pair","tp":"peer_sessions","be":"<plugin implementation id>","dev":"<base64url pk>","acc":"<base64url opaque>","tok":"<base64url 16B>"}
```

- `tp`：传输种类，取 `peer_sessions` 或 `object_store`。入码方本地必须有声明相同种类且能处理该 `acc` 的兼容实例，否则返回“无兼容后端”，不回退到 tailcat。多个兼容实例时由用户选择。
- `be`: the plugin implementation ID that defines the access descriptor. The joining host explicitly selects a compatible local instance. Omission selects only the instance whose ID equals `be`; it never guesses another alias or falls back to Tailcat. The issuer retains its selected local instance outside the ticket. PairProof redemption checks that exact issuer instance and the live one-use token. Remote and local instance IDs need not match. A compatible local selection does not grant trust.
- `dev`：出码方身份公钥。P2P 路径在 §4.3 中**必须**要求响应方 `pk` 与之相等；对象存储路径要求之后读到的该作者对象由此公钥签名。rendezvous 能替换整张票，所以仍须展示指纹。
- `acc`：插件定义的接入描述（tailcat 地址、仓库定位与加入材料等），对核心不透明，≤ 1 KiB，视为秘密，不进日志/事件/错误；其内容格式由对应插件的契约定义。
- `tok`：一次性令牌。P2P 经 §4.4 的 PairProof 证明；对象存储路径中，加入方在仓库里写入的“加入请求”对象须携带同样的 PairProof（转录换成该请求对象的 `repo_binding` 与 `seq`），出码方据此确认请求来自持票者。
- 完整票据 ≤ 2 KiB，因此二维码/短链场景可用；有效期、一次性、限速和“出码方必须批准”与配对码一致。完整票据没有第三方服务参与，但同样等同密码，界面默认折叠打码。

## 7. 对象存储来源证明（object_store）

对象存储没有在线握手，每个对象携带作者签名：

```
sig = Ed25519(sk_author, "unic/object/v1\0" || field(repo_binding) || field(author_device_id) || u64(seq) || u64(created_ms) || content_sha256)
```

- `repo_binding`：后端据仓库标识与仓库级根上下文导出的 ≤ 256 字节值（同一仓库恒定，不同仓库/账号不同）。签名因此不能搬到别的仓库。
- `seq`：作者在该 (repo_binding, 作者) 下严格递增的序号。Engine 保存每作者的最高序号，`seq ≤` 水位的对象视为重放并丢弃；序号空洞允许（离线/丢弃），水位不回退。
- 接收方先按 `author_device_id` 找到已登记公钥再验签；未登记作者的对象只产生“候选”，不产生内容。共享仓库凭据只证明能访问仓库，不代替本签名。
- 内容机密性、成员增删与密钥更新属于对象协议，不在本文；缺少它们的对象后端不得宣称已完成远端成员撤销（见设备契约 §5）。

## 8. 错误与限额

稳定错误码：`unsupported_version`、`bad_proof`、`identity_conflict`、`replay`、`expired`、`binding_mismatch`、`bad_pair_proof`。错误信息不含公钥以外的任何身份材料，不含 `acc`、`tok`、私钥或路径。

限额：Hello ≤ 128 字节；`context_binding`、`repo_binding` ≤ 256 字节；票据 ≤ 2 KiB；每个后端实例并发未完成握手 ≤ 8，同一来源单位时间超限则丢弃。

## 9. 向量与验收

`vectors/identity-v1.json` 提供：两把固定种子密钥及其 DeviceID、指纹、P2P 的 Hello/转录/双方 Proof/PairProof、一个对象签名。实现的验收测试：

- 逐字节复现向量中的全部派生值；
- 改动任一输入（`context_binding`、任一 Hello 字节、角色字节、`kind`）使验证失败；
- 把 `Proof_I` 当作 `Proof_R` 提交失败；把连接 1 的 Proof 用于连接 2 失败；
- 版本列表被篡改（降级）失败；同 ID 不同公钥返回 `identity_conflict`；
- 对象：改 `repo_binding`/`seq`/`content_sha256` 失败；`seq` 不大于水位判重放；
- 坏/越权/符号链接的身份文件拒绝启动且不重新生成。

## 10. 未决事项

- 密钥轮换/备份恢复：另行立项，本版本没有隐式路径。
- 如需更短的核对码（例如 6 位 SAS），须引入提交-揭示流程并另出版本，不在 v1 中降低指纹长度。
- RPC 侧方法已定义：`sync_host.identity_hello`/`identity_prove`/`check_peer`（[同步后端业务契约](sync-backend-contract.md) §3；Go DTO 在 `plugin/rpc/identity.go`，Schema 与向量见 `protocol/`）；Engine 一侧的实现尚未落地。对象存储路径的方法（作者签名、水位）另定。

## Independent LAN identity v1

### Known-peer invitation

Use a dedicated `unic-lan-invite/1` TLS ALPN with one expected trusted key, no first contact and no recognition fallback. Use the identity procedure below with exporter context ASCII `unic-lan-invite/1:<purpose>:<id>`. Use a fresh authenticated transcript for every connection. A is the initiator defined by [endpoint exchange](sync-backend-contract.md#endpoint-exchange-and-authentication).

For automatically initiated `restore`, use A for the requesting device missing LAN and B for the retaining device in the control exchange below, independently of socket direction. After a verified handshake B claims the request durably and sends `shown` using the same four fields as vote. A verifies it before persisting its pending card. Each new stream requires fresh decisions. A durable card alone never authorizes a vote. Apply the same vote, echo, seal, final, receipt and proof order as add. A always seals. B replaces only the current reviewed LAN grant. On both initial and recovery streams the proof port is the actual TCP listener port, including when A listens. The readiness roles always follow the socket direction.

Each ordered control frame starts with a four-byte big-endian length followed by at most 1024 bytes of compact UTF-8 JSON. Require exactly the canonical field order `{"v":1,"t":"vote","id":"…","scope":"lan"}` with the current probe ID. On add, A sends `vote` after local consent. B sends `echo` after both inputs. A persists a seal using the original transcript digest before sending `final`. B commits the matching receipt and grant together only after final. An expired or interrupted review cannot be replayed. A negotiated [reapproval](device-contract.md#automatic-requests-for-existing-peers) uses a new probe ID, expected-key handshake, transcript and request on each host. Only fresh votes can enter the seal and receipt exchange. Never restart an add from a seal.

Continue on the same stream or reconnect with purpose `recover`. Append `review_id` (original add or restore ID) and `attempt` (1 for the first exchange on each stream) after scope. A sends `resume`, B returns `proof` with a final field `proof` containing standard padded Base64 of HMAC-SHA256 keyed by the original grant digest. Input is ASCII `unic/lan/invite/proof/1`, a zero byte, ASCII `R`, the current 32-byte transcript, the listener's two-byte big-endian port and the ASCII review ID. B must have the current matching enabled grant. A verifies before atomically consuming its seal and writing that grant. A sends `confirm` and B sends `done`. Both must still perform [LAN readiness](#lan-readiness). A failed stream cannot supply a proof or readiness to a new stream. Never send the original digest.

Test vector with 32 bytes of 0x01 for the key, 32 bytes of 0x02 for the current transcript, port 1234 and `review_id=AAAAAAAAAAAAAAAAAAAAAA==` yields `pbYOdyWo5VIihjBXPG138WB1Nnqdv8OSMAFZJIZ8lc4=`.

On a response timeout with no bytes read, retry resume or confirm once with `attempt=2`. Use one LAN dial timeout per attempt. Echo the request attempt in the response. Drain any late first response before completing the second. A partial or malformed frame ends the stream. Repeat the proof or done for a second request only after rechecking the receipt. The responder distinguishes a repeated confirm (zero high length word) from readiness (nonzero port) and preserves those two port bytes for readiness validation.

### Base identity procedure

Invitations override the ALPN and exporter context below. The independent endpoint requires TLS 1.3, one current ephemeral certificate per side and ALPN `unic-lan-identity/1`. It does not accept the released control protocol. TLS alone does not authorize the peer. Reuse the control setup confirmation, socket bounds and subnet checks. Limit the proof exchange to the LAN setup timeout.

The initiator sends a 67-byte hello. The responder replies in the same mode. Encode version 1, capability 1 (scoped authorization), and first-contact flag (0 or 1) as single bytes, followed by a fresh 32-byte random challenge and a 32-byte public key field. Reject any other values. First contact requires an open pairing window at both ends. Known mode sends all-zero key fields. The initiator knows the expected key. The responder checks at most 64 locally trusted keys and signs only after verifying the initiator.

Compute SHA-256 over the concatenation of `unic/lan/identity/v1` followed by NUL, then for each role in initiator/responder order its ASCII role byte, exact hello, actual Ed25519 public key and SHA-256 of the DER leaf. Append 32 TLS exporter bytes with label `EXPORTER-unic-lan-identity-v1` and empty context before finalizing the hash. Exchange the §4.3 role proofs over this digest, initiator first. Reject self, expiry, altered proof or wrong key. Identity alone permits no body.

Canonical encoding vector (synthetic bytes, independent of key validity). In known mode use 32 repetitions of each byte 01 and 02 for the challenges, 03 and 04 for the keys, 05 and 06 for the certificate digests and 07 for the exporter. The transcript digest is `3aac7e630b8305d91962dcb1e344a1856511f436f986a3cb3478aa07b6113644`.

### Nearby pairing endpoint exchange

After both authenticated selection confirmations equal 7, each participant
writes one private frame and reads its peer's frame on the same TLS socket.
Complete this step before committing the grants and exchanging readiness.
The first two bytes are the unsigned big-endian address length (1 to
`rpc.MaxPeerAddress`). The third byte is the reported name length (0 to 64).
The UTF-8 address and UTF-8 name follow in that order. Omit oversized names.
Limit I/O to five seconds and the remaining approval lifetime. Reject an
invalid length, invalid UTF-8, truncation or failed local export. Never log
these frames. A LAN-only vote or a failed confirmation sends no address.

Persist the dial hint only for the proposed binding, along with the initial
reported name for a new device. This prevents the first peer hello from
invalidating concurrent readiness by changing the device revision. Both
peers still check the current LAN grant and the normal peer identity proof.

### Ticket-based LAN recognition

A first built-in peer approval with explicit LAN consent uses the verified
Ed25519 identity pair. Derive the X25519 shared secret with the same key
conversion as relay encryption. Reject invalid keys or failed agreement.
Use HKDF-SHA256 with no salt and 32 bytes of output. The info string is
`unic/lan/paired/v1`, NUL, the lexicographically smaller device ID, NUL,
then the larger device ID. Store the result as the LAN grant. Only a local
approval writes this grant. Require the ordinary recognition proof and
readiness exchange before admitting a session.

### LAN readiness

On mutual LAN selection, store the 32-byte authorization transcript digest in the LAN binding's private remote context. After signed identity verification, each side sends a 34-byte readiness frame inside TLS. Encode the active TCP listener port on the socket's local IP as two unsigned big-endian bytes. Append HMAC-SHA256 keyed by the grant identifier over `unic/lan/ready/v2`, NUL, the sender's ASCII role (`I` or `R`), the current transcript digest and those two port bytes. Reject a missing listener, zero port, invalid tag or responder port different from the dialed destination. Recheck the local grant and pause state before admission. No legacy readiness fallback. A single durable approval cannot complete readiness alone.

### Independent file control v1

After bilateral readiness either peer can open a new smux stream for one file exchange. Stream initiator and responder refer to the sender and receiver of the offer or query. The TLS connection initiator can take either role. The existing identity hello, recognition version, compatibility version and clipboard framing do not change.

1. The initiator sends `lan_file_hello` with `v` equal to 1 and a fresh 32-byte `nonce`.
2. The responder sends `lan_file_challenge` with `v` equal to 1, a fresh 32-byte `nonce` and its 64-byte `proof`.
3. The initiator verifies the responder proof against the public key authenticated on this session. It sends `lan_file_proof` with `v` equal to 1 and its own 64-byte `proof`. The responder must verify that proof before accepting any file frame.

These length-prefixed JSON messages use `t` for the type and padded standard base64 for binary fields. Hash the concatenation of ASCII `unic/lan/file-control/1`, a NUL byte, the 32-byte signed identity transcript digest, the initiator nonce and the responder nonce with SHA-256. Use the Engine identity proof operation with the corresponding stream role and this digest. The existing transcript covers the particular TLS connection and both identities. Each exchange requires new challenges. No file name, address, transfer ID, token or content is part of the probe.

Reject an unsupported version, incorrect length, stale grant, invalid proof, wrong role or failed exchange. Use the three-second control deadline. Close only that stream on failure. An older peer may close the unknown stream and keep ordinary synchronization. A successful exchange enables the [file frames](sync-backend-contract.md#file-control) for one transfer and grants no body access by itself.

### Isolated LAN discovery v1


For a foreground window and the isolated desktop path, browse PTR for `_uniclip._tcp.local.` on each eligible interface using IPv4 or IPv6 link-local multicast. Use the listener family for advertisement and the selected local family for browsing. Publish a complete PTR response with SRV, TXT and address records. Use separate random 128-bit hex labels for instance and host. Include only `v=1` and `p=1` (open pairing window) or `p=0` (paired-only). The endpoint and IP metadata remain visible. Never include a device name, stable identity, ticket or credential. Limit the lifetime of each observation to 120 seconds. Withdraw the records on stop. Replace both random labels on rotation or window close. Without an authorized binding or pairing window, stop discovery.

Browsing and advertising use independent lifetimes. In the portable Go adapter, a requested browser sends an immediate PTR query and repeats at intervals of 1, 2, 4, 8, 16 and 32 seconds, then every 60 seconds while requested. A browser needs no advertised endpoint. It neither answers queries nor sends goodbyes. A responder sends no browse query and creates no peer observations. It announces immediately, refreshes every 60 seconds with a 120-second TTL, rate-limits query responses to one per second and rotates labels after 15 minutes. Stopping the responder sends a best-effort zero-TTL goodbye. Cancel both on permission loss or interface retirement. Pairing without authorization ends at its deadline. Replace the authorization snapshot when grants change. OS-managed Bonjour and NSD use their native schedules.

On macOS and iOS, publish through Bonjour on each eligible interface.
Register the private A or AAAA record for the random host and use that
exact target in the service registration. Disable automatic renaming.
Cancel the shared registration to withdraw both records on rotation,
window close or network retirement. Preserve the 15-minute label rotation
and the pairing deadline. Never fall back to raw multicast after an Apple
permission denial or registration failure.

macOS uses Bonjour for browsing, service resolution and the local address
query. The iOS host keeps its registered Bonjour browser. Both accept only
matching local service data for the selected link and address family.
A persistent native query may report only changes. Requery the address
at half its bounded lifetime. Only a fresh answer extends an observation.
Withdrawals cancel pending renewals. Android retains NSD
browsing where supported and the Go publisher. Windows and Linux keep the
portable Go adapter. All share the same service type and trust checks.

A response is an untrusted local hint. Accept complete matching bundles only. A browser can assemble split records from a single multicast sender on the same interface and family within a single run. Match the PTR instance, SRV and TXT owner, SRV target and address owner. Bound the cache to 256 components. Honor the earliest component expiry, cap each at 120 seconds and withdraw on a zero TTL. Discard the cache on stop. Never resolve through external DNS. Never grant trust from a record, instance label or matching IP address. The deployed pairing and routing defaults remain unchanged.

Opening Nearby explicitly permits first contact on all eligible LAN interfaces in parallel for up to 120 seconds. Apply the existing LAN filter without requiring a default route. Choose one eligible local address per interface, preferring IPv4. Use one random pairing instance for the window and a separate random host per link. This lets both devices display one short label when they share multiple links. The temporary pairing instance can be correlated across those links only during the window. Retain independent rotation for paired-only announcements. A registered host browser replaces raw browsing. The responder holds its announcement through review because sending a signature does not prove the initiator has finished its post-proof observation check. Stop taking new contacts once a socket has been selected. Cancellation, rejection, expiry and successful admission withdraw the announcement. Discovery shutdown never authorizes traffic or cancels an admitted session.

During first contact, display the first eight hexadecimal instance characters interpreted as an unsigned integer modulo 10000, padded to four digits. Select the live scoped observation, never the digits. Collapse the same full instance on different interfaces into one selectable row. Reject a short label shared by different instances or by different endpoints on the same interface, including collisions on another interface. Recheck after proof. Pin the handle to the scan generation, local link and observation. A rescan invalidates old handles and incoming callbacks without extending the deadline. Only one verified socket can enter review. Retiring its link blocks a later approval commit. Window closure, rotation and withdrawal invalidate old selections. Do not pass these digits to the six-digit pairing service.

### Paired-only recognition v2

The isolated endpoint uses a distinct hello version inside the existing identity TLS channel. Set version 2, capability 1, first-contact flag 0 and an all-zero key field. Both parties must support recognition. Reject an empty or overflowing snapshot, mismatched version, missing match or multiple matches. Never retry as first contact. Use only trusted devices with enabled authorized LAN bindings and 32-byte shared authorization contexts.

Derive a relationship secret using HMAC-SHA256 keyed by that context over ASCII `unic/lan/recognition/key/v2` and NUL. With that secret as the HMAC-SHA256 key, authenticate ASCII `unic/lan/recognition/v2`, NUL, the ASCII role byte, the two exact hellos (initiator first), then the same 32 TLS exporter bytes as identity v1. The context is private because its original signed transcript includes the pairing session's TLS exporter. Do not broadcast or log the context, derived key, tags or device keys.

The initiator sends 64 fixed 32-byte slots with one I tag per relationship at randomized distinct positions and fresh random padding elsewhere. The responder compares against at most 64 relationships and returns one R tag for the unique match. The initiator verifies that response. This bounds the responder to 4096 tag comparisons and hides list length in the offer size. Timing and the fact of a successful match remain observable to an active participant. Then perform both v1 role signatures over the actual v2 hellos and matching keys. Recheck the recognized context against the current binding before bilateral readiness. Recognition alone never authorizes a body.

After session admission, each side may remember the authenticated port with only the remote IP observed on that socket. Never accept an advertised IP or infer a listener from an incoming source port. Use one private entry per peer on the accepting or dialing interface generation. External TTLs do not apply. Select only that peer using paired recognition v2 with one relationship and normal padding. Require a fresh proof and the same binding ID and authorization revision before dialing and after readiness. A disabled or changed grant invalidates the entry on use. Remove a failed identity or readiness proof without deleting a newer admission. An unavailable TCP listener may be tried again on a later request. No timer, pairing fallback or disk persistence. Retiring the network generation invalidates all entries.

In the isolated Tailcat scenario, the existing negotiated endpoint callback supplies addresses for one expected peer. Accept only current, authorized announcements. The frame's runtime certificate digest cannot grant permission. Require the expected device proof even when the same address is also observed through mDNS. Stop the source when disabled or unbound. Ordinary session loss can retain a hint until its bounded expiry. Do not replace the deployed endpoint handler outside the isolated fixture.

#### Isolated mobile browser

The host installs an inert factory with `RegisterLANBrowser`. A permitted
`discovery.Native` run passes one interface name and a fresh sink to
`Browse`. The sink identifies the network generation. An unavailable browser
returns no operation or reports `Unavailable`. Native failures may report
`Failed(code, denied)` instead. The first terminal callback retires the sink.
The adapter does not request permission, restart itself or change stored
authorizations.

`Found` carries a random 32-hex instance, a literal address, a port, a pairing
flag and a positive lifetime in seconds. The link limits lifetime to 120 seconds
and validates the address against the interface prefix. Android NSD does not
provide record TTL in this adapter and supplies 120 seconds. Bonjour supplies the
address record TTL. A service loss withdraws that instance within this run only.
Cancellation invalidates the sink before `Stop` releases the native browse and
resolution callbacks. A retired callback cannot populate a new generation.
The host owns permission decisions and must cancel the network generation on
loss of local unicast permission. Discovery loss alone has no such authority.
