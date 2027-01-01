# 混合中转同步与分块接力契约（Direct-to-S3）

- 状态：Phase 0、Phase 1、Phase 2 与 0040 核心实现已完成（`internal/relaycrypto`、确定性向量、`internal/relayserver`、`cmd/unic-relay`、`internal/relayclient`、`wire.RelayProfile`/`RelayHandoffOffer`/`Ack`/`RelayChunkData`/`RelayChunkAck`、`engine` 混合路由/共享 `TransferAssembly`/Level 3 P2P 探测验证与接力续传/先回执后清理/断线反向回落/接收放弃/吊销、配置与桌面/移动端适配）；普通路径中转数据面采用 **Direct-to-S3 预签名对象存储直传**（对齐 `UniClipboard/relay` Hyper Relay API v2），符合条件的在线或离线短文本场景适用 [Online Short-Text E2EE Inline Fast Path](#online-short-text-e2ee-inline-fast-path-single-chunk-text)；Phase 3（官方托管上线与移动端后台真机实测）及 0040 真机对比测时待实施. The official Relay local-admission and asynchronous quota-settlement path (zero `uc-cloud` calls on the foreground transfer request chain) is implemented and verified in isolated local dual-Worker acceptance (`Gate 3 r4 PASS`), while production cutover, live COS/R2 validation, and physical-device E2E remain `NOT_RUN` (see [the local-admission acceptance receipt](../exec/0036-relay-local-admission-acceptance.md)).
- 日期：2026-12-04
- 依据：[身份与信任](../architecture/identity-and-trust.md)、[流水线与本机历史](../architecture/pipeline.md)、[统一身份协议](identity-protocol.md)、[设备契约](device-contract.md)、[流水线提交契约](pipeline-contract.md)、[同步后端业务契约](sync-backend-contract.md)、[Engine 公共契约](engine-contract.md)、[0034 同步发送进度与接收回执](../decisions/proposed/0034-sync-transfer-progress-and-receipt-ack.md)、[0040 混合接力验证与回执延迟](../decisions/proposed/0040-hybrid-handoff-and-receipt-latency.md)、[0042 有界 P2P 与 Relay 接力对冲](../decisions/proposed/0042-bounded-p2p-relay-hedging.md)

本文定义 `unic` 混合同步传输（P2P 在线直连优先 + E2EE 临时中转 0 等待回退——默认路径走 Direct-to-S3；协商支持且符合限制的单块载荷可走 Direct；符合条件的在线或离线短文本走 [Online Short-Text E2EE Inline Fast Path](#online-short-text-e2ee-inline-fast-path-single-chunk-text) + 大载荷统一分块 P2P 接力续传）的密码学格式、Hyper Relay 控制/数据面 API、P2P 接力控制帧、Engine 调度与资源边界。

---

## 1. 角色与职责边界

> **两类独立中继程序边界**：本文定义的**混合传输 HTTP 中转服务（`UniClipboard/relay` / `hyper-relay`）**是应用层 E2EE 短 TTL 零知识控制面（配合 S3/COS/R2/MinIO 预签名直传），与 **`builtin.tailcat` 所使用的底层 P2P/DERP 隧道中继节点（如 `derper`）**是两个职责正交、进程与部署完全独立的程序。用户可独立自部署任意其一或同时自部署两者，互不耦合。

| 组件 | 职责 | 明确禁止 |
|---|---|---|
| **Engine（含 `internal/relaycrypto`）** | 持有设备身份私钥与信任表；决定每目标路由（P2P 直连 vs 中转回退）；生成 `TransferID`、加密/解密/签验分块与信封；维护共享接收暂存组装器（`TransferAssembly`）、跨通道去重、配额、撤销屏障与单路径策略执行 | 不直接硬编码官方云厂商 SDK；不向日志/事件/错误泄露密钥、令牌、接入密钥、预签名 URL、自定义 URL 或正文 |
| **内置 P2P 传输（`builtin.tailcat`）** | 维持既有 `peer_sessions` 长连接（经直连或独立 DERP 中继）；在认证会话上交换 `relay_profile`；在 Phase 2 承载 `relay_handoff_*` 与 `relay_chunk_data` 控制/数据帧；响应非阻塞重连提示 `WakePeer` | 不持有设备私钥；不自行绕过 Engine 授信或决定中转回退 |
| **内置中转客户端（`internal/relayclient`）** | 默认按 Direct-to-S3 Relay API 执行信封公告、预签名直传 `PUT` + `commit`、预签名直下 `GET`；协商支持且符合大小限制的单块载荷可通过 Direct 创建请求提交密文，成功后不再执行发送端 `PUT`/`commit`；单块短文本在服务端及接收方能力满足时走 [Online Short-Text E2EE Inline Fast Path](#online-short-text-e2ee-inline-fast-path-single-chunk-text)（支持离线 Inline 的服务端可依据最后一次已认证 `inline=1` 订阅记录投递，无须活跃订阅；未知或旧版接收方仍走对象存储）；同时负责 WebSocket 事件订阅（`ping`/`pong` 保活）、消费确认（ACK/DELETE）与投递令牌吊销，并对预签名对象存储 URL 严格执行凭据剥离、SSRF/私网 IP 阻断与脱敏 | 不接触明文剪贴板内容；不依赖 `tailcat`/`tcnet`；不向对象存储发送中转鉴权头；不记录预签名 URL；不自行放宽 SSRF/大小/超时限制 |
| **混合 HTTP 中转服务端（官方托管 / 自部署 `UniClipboard/relay`）** | 零知识控制面：普通路径验证请求签名、投递令牌、可选自部署实例准入控制与配额，签发短时效 AWS SigV4 预签名 PUT/GET URL，在 `commit` 时经 S3 `HeadObject` 校验对象存在性与字节上限并经 WebSocket 推送事件，并在消费确认、取消或 TTL 到期后经 `DeleteObject` 立即清理密文对象。**Online Short-Text Inline**（[Online Short-Text E2EE Inline Fast Path](#online-short-text-e2ee-inline-fast-path-single-chunk-text)）：当活跃 Owner-Auth WebSocket 订阅全部支持 `inline=1`，或支持离线 Inline 的服务端在无活跃订阅时保有最后一次已认证 `inline=1` 能力记录时，在 `POST /transfers` 接收有界单块 `EncodeSingleFrame` 密文（固定上限 `<= 64 KiB`），校验长度与 `envelope.chunk_hashes[0]` SHA-256，在 `inline_chunks` 保存单份短期副本（单信箱固定上限 `1 MiB`），在活跃 `inline=1` WebSocket 瞬态推送或通过 `GET /chunks/0`（`Accept: application/octet-stream`）补领，并在 ACK/DELETE/TTL 时以零 S3 调用删除。**Direct**：协商支持且符合大小限制的单块载荷可在创建请求中接收密文并提交受保护对象存储；不符合条件或多块载荷仍使用预签名流程 | **不代理超出协商 Direct/Inline 限制或多块载荷的密文上传；此类载荷使用预签名直传**；不持有任何设备私钥或解密密钥；无法查看明文、文件名、MIME 或来源应用；不在 `events` 表持久化密文；不作为设备信任权威；不耦合 DERP 隧道转发 |
| **宿主（桌面 `unicd` / iOS `app/ios` / Android `app/android`）** | 显式装配内置中转客户端并提供中转开关、自部署 URL 与可选接入密钥配置；向用户区分展示直连与中转状态；管理移动端前后台网络与上传保活 | 不在 iOS Share Extension 中启动第二个 Engine 实例 |

---

### Self-hosted retention

Go Hyper and standalone Cloudflare Workers advertise `X-Unic-Relay-TTL` on mailbox responses (including WebSocket upgrades) and `GET` or `HEAD /healthz`. The value is the smaller of the effective default and maximum in whole seconds. Go Hyper reads `HYPER_DEFAULT_TTL` and `HYPER_MAX_TTL`. Workers read `HYPER_DEFAULT_TTL_SEC` and `HYPER_MAX_TTL_SEC` (defaults 600 and 1800). The official Worker origin, managed nodes and Workers configured for Cloud verification omit this header.

Self-hosted senders cache this value per origin and sign the advertised lifetime without imposing a separate retention limit. The value must be a positive decimal number of whole seconds that fits in a Go `time.Duration`. A sender without a capability response may probe `HEAD /healthz` once. A missing, invalid or zero value or a failed probe selects 600 seconds. Official senders always use 600 seconds. Self-hosted receivers verify the signed expiry independently of the current server setting. A configuration change does not rewrite an existing envelope.

Upgrade every device before setting retention above 30 minutes. Older receivers reject longer envelopes. Keep the object storage lifecycle longer than retention. Expiry and consumption cleanup still apply. Automatic catch-up selects the latest eligible item. Use manual refresh to retrieve the remaining items before expiry.

## 2. 密码学协议与信封格式 v1

所有整数大端编码；所有二进制字段在 JSON 中采用无填充 base64url（RFC 4648 §5）；`field(x) = u16_be(len(x)) || x`（沿用 [identity-protocol.md](identity-protocol.md#2-原语与编码)）。

### 2.1 原语与依赖

- 身份签名：Ed25519（RFC 8032，沿用 `internal/identity`）
- 密钥协商：X25519（`crypto/ecdh`，RFC 7748）
- Ed25519 → X25519 映射：
  - 私钥：由 32 字节 Ed25519 seed 计算 `h = SHA512(seed)`，取 `h[:32]` 按 RFC 8032 clamp 得到 X25519 标量私钥；
  - 公钥：通过标准 Edwards→Montgomery 双有理映射（`filippo.io/edwards25519` `Point.SetBytes(pk).BytesMontgomery()`）得到 32 字节 X25519 公钥；拒绝非法编码、低阶点及产生全零共享密钥的输入。
- 密钥派生：HKDF-SHA256（RFC 5869）
- 对称认证加密：AES-256-GCM（12 字节 nonce，16 字节 tag）
- 摘要：SHA-256

### 2.2 统一逻辑载荷流（Plaintext Stream）

一次发送视图（经后端/单路径策略过滤后的最终 `sendSet`）按确定性字节流打包：

```text
PlaintextStream = u32_be(len(header_json)) || header_json || part[0].bytes || part[1].bytes || ...
```

- `header_json` 为 UTF-8 编码的 `wire.Clip` JSON（含 `t="clip"`、`id=transfer_id`、`origin=sender_device_id`、`ts`、`hash`、`source_application`、`parts[{kind,name,size}]`），最大 `wire.MaxControl`（1 MiB）。
- The encrypted `header_json` can include `send_seq` as a nonzero unsigned 64-bit number and `send_intent` as `automatic`, `explicit` or `share`. Direct, hedged and handoff routes of one dispatch share these values. An omitted sequence means the sender uses arrival order. These fields are authenticated by the encrypted payload and stay inside it. The signed outer envelope and its version remain unchanged.
- Concatenate part bodies in order. Their encoded lengths are
  `parts[k].zstd_bytes` for compressed TIFF or `parts[k].size` otherwise.
  Original images use the [peer image framing](sync-backend-contract.md#original-image-parts).
  The sender compresses before chunk encryption. Relay admission and quota
  use the encoded body and ciphertext. The receiving Engine admits and stages
  the restored body under its original-size limits. The outer envelope is unchanged.
- Relay-first and small online Relay sends use the following layout for `PlaintextStream`. [P2P-to-Relay continuation](#54-p2p-to-relay-continuation) uses its own chunk sizes.
  - 总长度 ≤ `SINGLE_CHUNK_THRESHOLD`（默认 **2 MiB**）：`N = 1`，`chunk_size = len(PlaintextStream)`；
  - 总长度 > `SINGLE_CHUNK_THRESHOLD`：`chunk_size = 1048576`（1 MiB），`N = ceil(len(PlaintextStream) / chunk_size)`，上限 `MAX_CHUNKS = 4096`。

### 2.3 分块 AEAD 加密

每次传输由 CSPRNG 生成独立的 32 字节 `CEK`（Content Encryption Key）：

```text
chunk_key    = HKDF-SHA256(ikm=CEK, salt=SHA256("unic/relay-chunk-salt/v1\0" || field(transfer_id)), info="unic/relay-chunk-key/v1\0", len=32)
nonce_prefix = HKDF-SHA256(ikm=CEK, salt=SHA256("unic/relay-chunk-salt/v1\0" || field(transfer_id)), info="unic/relay-chunk-nonce/v1\0", len=8)
nonce(i)     = nonce_prefix || u32_be(i)
aad(i)       = "unic/relay-chunk-aad/v1\0" || field(transfer_id) || field(sender_id) || field(recipient_id) || u32_be(i) || u32_be(N) || u8(is_final)
C[i]         = AES-256-GCM.Seal(key=chunk_key, nonce=nonce(i), plaintext=P[i], aad=aad(i))
chunk_hash[i]= SHA256(C[i])
```

安全性质：
- 任意修改块序号、调换顺序、截断末块、替换到另一笔传输或转投其他设备均导致 AEAD 认证失败。
- 每个 `C[i]` 独立对应 `chunk_hash[i]`，接收端无论从 HTTP 还是 P2P 收到第 `i` 块，均可**立即单块校验并解密**，不依赖全量收齐。

### 2.4 目标密钥封装（Wrapped CEK）

针对单个接收设备 `R`（已认证 Ed25519 公钥 `pk_R`，映射为 `x_R`），发送方生成一次性临时 X25519 密钥对 `(eph_sk, eph_pk)`：

```text
shared     = X25519(eph_sk, x_R)
wrap_salt  = SHA256("unic/relay-wrap-salt/v1\0" || field(relay_origin) || field(sender_id) || field(recipient_id) || field(transfer_id))
wrap_key   = HKDF-SHA256(ikm=shared, salt=wrap_salt, info="unic/relay-wrap-key/v1\0" || eph_pk || x_R, len=32)
wrap_nonce = HKDF-SHA256(ikm=shared, salt=wrap_salt, info="unic/relay-wrap-nonce/v1\0" || eph_pk || x_R, len=12)
wrapped_cek= AES-256-GCM.Seal(key=wrap_key, nonce=wrap_nonce, plaintext=CEK, aad=envelope_aad)
```

`relay_origin` 为规范化后的中转源标识（如 `https://relay.uniclipboard.app`，小写 scheme/host、去除尾斜杠与默认端口），防止跨中转站点搬运信封。

### 2.5 外层签名信封（Outer Envelope）

```json
{
  "v": 1,
  "transfer_id": "<32-hex>",
  "sender_id": "<26-char-device-id>",
  "recipient_id": "<26-char-device-id>",
  "created_ms": 1764124800000,
  "expires_ms": 1764125400000,
  "chunk_size": 1048576,
  "total_chunks": 12,
  "total_ciphertext_bytes": 12103456,
  "eph_pub": "<base64url-32B>",
  "wrapped_cek": "<base64url-48B>",
  "chunk_hashes": ["<base64url-32B>", "..."],
  "sig": "<base64url-64B>"
}
```

- `envelope_aad` 与签名原文共用规范化二进制拼接（不依赖 JSON 键顺序或空白）：

```text
envelope_body = "unic/relay-envelope/v1\0"
  || field(relay_origin)
  || u8(v)
  || field(transfer_id)
  || field(sender_id)
  || field(recipient_id)
  || u64_be(created_ms)
  || u64_be(expires_ms)
  || u32_be(chunk_size)
  || u32_be(total_chunks)
  || u64_be(total_ciphertext_bytes)
  || eph_pub(32)
  || SHA256(chunk_hashes[0] || ... || chunk_hashes[N-1])

envelope_aad = SHA256("unic/relay-envelope-aad/v1\0" || envelope_body)
sig          = Ed25519.Sign(sk_sender, "unic/relay-envelope-sig/v1\0" || envelope_body || wrapped_cek)
```

接收端强制验证顺序（任一失败直接丢弃且不进入解密/写盘）：
1. `v == 1`，`recipient_id == self_device_id`，`sender_id != self_device_id`；
2. Require `0 < created_ms < expires_ms`, `expires_ms > now` and `created_ms <= now + 5min`. Only official Relay also requires `expires_ms - created_ms <= 30min`.
3. 查本机 `devices` / `device_bindings`：`sender_id` 必须为 `trusted`、关联已授权且 `sync_enabled=true`；
4. 用本机已登记的 `sender_pk` 验证 `sig`（绝不信任信封自报公钥）；
5. 检查 `total_chunks`、`chunk_size`、`total_ciphertext_bytes` 在全局与本机 `Limits` 内，且跨通道去重表未命中相同 `(sender_id, transfer_id)`；
6. 仅在上述全部通过后，解封 `wrapped_cek` 并进入分块拉取/接收组装。

---

## 3. 信箱路由、投递令牌与服务端 HTTP API v1

### 3.1 信箱标识与路由交换（`relay_profile`）

- 接收方在选定的 `relay_origin` 上派生不透明信箱 ID：
  ```text
  mailbox_id = lower(base32_nopad(SHA256("unic/relay-mailbox/v1\0" || field(relay_origin) || recipient_pk)[:20])) // 32 chars
  ```
- **投递令牌（Delivery Token）**：
  - 接收方为每个已授权对端设备生成独立的 256-bit 随机 `delivery_token`（可按对端独立吊销）；接收方将 `SHA256(delivery_token)`（而非明文令牌）注册到中转服务端的该信箱白名单（每信箱上限 64 条）。
  - 在 `builtin.tailcat` 认证会话建立（且双方在 `wire.Hello.Caps` 中协商了 `CapRelayProfile = "relay_profile"`）或配置更新时，双方通过有界异步控制写队列交换：
    ```json
    {
      "t": "relay_profile",
      "v": 1,
      "relay_origin": "https://relay.uniclipboard.app",
      "mailbox_id": "<32-char>",
      "delivery_token": "<base64url-32B>",
      "max_bytes": 26214400,
      "epoch": 1
    }
    ```
  - `delivery_token` 与 `mailbox_id` 属于秘密字段，存入本机受保护数据库，**绝不出现在状态 DTO、事件、日志或错误信息中**。
  - **Peer origin validation**. The sender accepts a profile from a trusted device. An explicit `sync.relay.url` or `UNIC_RELAY_URL` requires the peer's normalized origin to equal the local origin. Explicit origins can use HTTP or HTTPS. Official mode requires a canonical HTTPS origin in the current Cloud directory. A peer without multi-origin support uses the global mailbox at `https://relay.uniclipboard.app`. A client can receive from both its regional mailbox and its global mailbox. The independent presigned object-storage URL policy still applies.
  - **Multi-origin profiles**. Both devices advertise `relay_multi_origin` in the authenticated session. A negotiated profile adds `signature`, an unpadded base64url Ed25519 signature over `"unic/relay-profile/v1\0" || field(recipient_device_id) || field(relay_origin) || field(mailbox_id) || field(delivery_token) || u64be(max_bytes) || u64be(epoch)`. Each `field` contains a two-byte big-endian length followed by the UTF-8 bytes. The recipient verifies the signature using the paired device key. The receiver registers the token on the selected node before publishing its profile.
  - **撤销联动**：执行 `UnpairDevice` 或 `RemoveBinding` 时，本机立即删除该对端已保存的 `relay_profile`，并向自身中转服务提交 `DELETE /v1/relay/mailboxes/{mailbox_id}/senders/{token_hash}` 吊销其投递令牌（尽力而为；即便网络离线，本机接收验证第 3 步仍会彻底拒绝该设备信封）。

The Engine stores the last authenticated `original_images` negotiation
with the peer's relay route. The sender rejects original-image delivery to
a route without this capability. A newly received profile without the
capability clears its recorded support. Version changes are unknown while
the target stays offline.

**Profile withdrawal.** Peers that negotiate both `relay_profile` and
`relay_profile_withdraw` can send
`{"t":"relay_profile_withdraw","v":1}` on the authenticated session. A device
queues the frame when its local Relay configuration is disabled and on each
new session in that state. Cloud sign-out without a Relay credential fallback
disables that configuration. A temporary credential hold preserves the
configuration and its advertised route. The frame identifies its sender
through the current authorized session and carries no mailbox or credential.
The recipient deletes the saved route and any pending profile for that device.
A later valid profile can restore the route. Older peers retain the existing
profile exchange.

### 3.2 接收方请求鉴权（Owner Auth）

所有读/管信箱请求必须携带以下 HTTP Header：
- `X-Unic-PubKey`: 接收方 32 字节 Ed25519 公钥（base64url）
- `X-Unic-Timestamp`: Unix 秒级时间戳（允许与服务端偏差 ±60s）
- `X-Unic-Nonce`: 16 字节随机值（base64url，服务端在 120s 窗口内防重放）
- `X-Unic-Sig`: Ed25519 签名，签名为：
  ```text
  "unic/relay-auth/v1\0" || field(relay_origin) || field(METHOD) || field(PATH_AND_QUERY) || field(timestamp) || field(nonce) || body_sha256(32)
  ```

服务端校验 `DeriveMailboxID(relay_origin, PubKey) == path.mailbox_id` 且签名有效。

### 3.2a 实例准入控制（官方 Cloud API Key 与自部署防白嫖）

官方托管实例与自部署 `hyper-relay` 实例均支持以下准入控制（不影响零知识 E2EE 属性）：

1. **公钥白名单（`RELAY_ALLOWED_PUBKEYS`）**：服务端仅允许白名单内的 `X-Unic-PubKey` 执行 Owner Auth（注册/吊销投递令牌、订阅 WebSocket 事件、拉取与确认消费）；
2. **Admission credentials (`X-Unic-Relay-Key`) & source isolation**:
   - **Official hosted relay (`https://relay.uniclipboard.app` or Cloud-advertised HTTPS origins) — Managed device credentials (`uc_dc_...`)**: When `sync.relay.url` and `UNIC_RELAY_URL` are unset (official mode), signed-in clients obtain short/medium-lived scoped device credentials (`scopes: ["relay"]`, prefix `uc_dc_`) bound to the OAuth session family via `POST /api/v1/device-credentials/relay` and store them exclusively in owner-only `cloud-session.json` (`0600`), never writing managed credentials or advertised URLs into `config.toml` or Engine settings files. In the legacy flow, an empty credential `relay_url` resolves to `https://relay.uniclipboard.app`. In the fleet flow, the credential response must match the canonical HTTPS origin requested from the authenticated Cloud issuer. Each issued `uc_dc_` credential is bound strictly to that advertised HTTPS origin, and HTTP control requests and WebSocket upgrade requests verify the target origin, admission state, and selected credential at the actual send site (`relayclient.Client` + `Options.RelayAuth`), rotating proactively at or after `rotate_after_ms` (and before expiry under normal conditions) under a cross-process profile lock (`cloud-session.lock`, persisting rotated single-use `refresh_token` before issuing a new credential), handling relay HTTP `401` with lock-protected reuse and a 30s per-key cooldown, suppressing new protected official requests atomically both at the request admission boundary (`AccessKey(origin) -> ("", false)`) and via in-memory Engine relay hold (`applyRelayGuard`) whenever an active signed-in session without manual/env fallback lacks an unexpired credential (preserving `state = "active"` and `sync.relay.enabled = true` across transient Cloud outages and resuming with the newly issued credential at its bound HTTPS origin upon recovery), and transitioning to `state = "reauth_required"` (wiping local secrets while retaining non-secret account metadata) only on authoritative Cloud `401` `invalid_grant` / `session_revoked`, disabling `sync.relay.enabled` only when running official mode without a manual or env fallback key. Note that explicit self-hosted `sync.relay.url` / `UNIC_RELAY_URL` values use `NormalizeRelayOrigin` (accepting `https://` or `http://`, e.g. loopback HTTP in local simulator tests; public deployments should use HTTPS) and remain distinct from both Cloud-advertised URLs and untrusted peer-advertised addresses.
   - **Manual Cloud API Keys (`uc_ak_...`) & self-hosted deployments**: Headless servers, scripts, or signed-out users may explicitly configure a scoped manual Cloud API key (`uc_ak_...` via `POST /api/v1/api-keys`) or a self-hosted static `RELAY_ACCESS_KEY` in `sync.relay.access_key` or `UNIC_RELAY_ACCESS_KEY`. Static fallback credentials may **only** be sent to an explicitly configured `sync.relay.url` / `UNIC_RELAY_URL` origin, or to the fixed official entry (`https://relay.uniclipboard.app`) when no custom URL is configured — **never** to a Cloud-advertised non-default origin (including when a prior managed credential expires during a Cloud outage or during a `401` retry).
   - **Strict source isolation**: Managed Cloud device credentials apply only when running against their bound official HTTPS relay origin without an explicit custom `sync.relay.url` (or mismatching `UNIC_RELAY_URL`); explicit TOML `sync.relay.url` takes precedence over `UNIC_RELAY_URL` and Cloud advertisement, `UNIC_RELAY_URL` takes precedence over Cloud advertisement, and switching `sync.relay.url` via service-backed `PUT /v1/config` (`localconfig.Manager.Replace`, used by Desktop UI, `unic config set`, and `unic config apply`) without an explicit `access_key` clears any previously saved `access_key` (whereas passing an old `access_key` line in `unic config apply <file>` supplies it as explicit input, and direct on-disk `config.toml` edits reloaded via `Reload()` retain any existing `access_key` line unless cleared or replaced in the same edit). When signed in on the official origin, valid managed credentials take precedence over manual/env keys without deleting them; all credentials (`access_key`, `credential`, `access_token`, `refresh_token`) are secrets: never written to logs, events, state DTOs, config exports, backups, or plain errors, and strictly stripped from presigned object-storage requests.
   - **Cloud `scopes` enforcement, credential lifecycle, and legacy key incompatibility (`uc-cloud`)**: `uc-cloud` issues scoped manual API keys (`uc_ak_...`, default `scopes: ["relay"]`, no expiry, max 20 active per user, unaffected by device revocations) via `/api/v1/api-keys` and `/account/api-keys`, and managed device credentials (`uc_dc_...`, excluded from manual key quota, `scopes: ["relay"]`, default 7-day TTL / 70% `rotate_after_ms`, 5-minute overlap window on rotation, max 2 active credentials per session family and origin, and atomic cascade revocation in D1 on `/account/devices` revocation, logout, or refresh-token replay) via `/api/v1/device-credentials/relay`. Legacy unscoped keys (including pre-migration `uc_rk_` rows or `NULL` `scopes`) are incompatible and fail closed; deprecated `/api/relay/v2/api-keys` routes remain removed. When an active session exists, client logout first attempts best-effort remote revocation under a bounded request context (updating Cloud D1 only when Cloud processes the request) and then attempts local `cloud-session.json` removal even if remote revocation fails, clearing the in-memory snapshot only after file removal succeeds (local lock or file operations can still fail).
   - **Single-authority compatibility mode**. The following local admission rules describe the single-Relay projection mode. Official nodes registered for leases use the Cloud ledger and the rules in [Official Relay fleet](#official-relay-fleet).
     - **Zero `uc-cloud` calls on the transfer request chain**: Once migrated, the official hosted Relay (`UniClipboard/relay`) MUST perform **zero runtime calls to `uc-cloud`** across the entire transfer request chain: transfer creation (`POST /v1/relay/mailboxes/{mailbox_id}/transfers` or `reserved-transfers`), upload-URL issuance/refresh (`POST .../chunks/{index}/upload-url`), chunk commit (`POST .../chunks/{index}/commit`), WebSocket upgrade (`GET .../events`), transfer listing (`GET .../transfers`), chunk download grant (`GET .../chunks/{index}`), direct COS/R2 object `PUT`/`GET`, and consumption cleanup/abort (`POST .../ack`, `DELETE .../transfers/{id}`). Auth-state propagation and account background jobs remain outside the transfer request chain. The quota authority migration itself does not change client-facing endpoints, opaque `X-Unic-Relay-Key` credentials (`uc_dc_...`, `uc_ak_...`), HTTP status codes, or COS/R2 direct upload/download + `commit` flows. Mailbox event transport compatibility is described separately under [legacy SSE compatibility](#legacy-sse-compatibility).
     - **Local admission, strict scope matching, authoritative billing month, and atomic balance deduction on ordinary transfer creation**: Official Relay persists projected credential records (keyed by `key_hash = SHA-256(key)`) and shared per-account (`subject`) monthly quota state across all devices and mailboxes of the same account. On transfer creation (`POST .../transfers`), Relay validates the presented key locally—failing closed with `401`/`403` on unknown `key_hash`, `revoked == true`, an explicit `expires_at_ms != null` with `expires_at_ms <= now` (while preserving compatibility for manual `uc_ak_...` keys whose `expires_at_ms` is `null`/omitted so non-expiring manual keys remain admissible until revoked), or a scope set that does not strictly admit the exact `"relay"` scope (wildcard `"*"` and prefix/foreign scopes such as `"relay:*"` or `"relay:other"` MUST be rejected)—enforces per-transfer `max_transfer_bytes` and server limits (`413`), rejects malformed or hash/length-mismatched inline `EncodeSingleFrame` payloads (`400`/`413`) **before** any quota deduction, and **atomically deducts** the transfer byte charge from the shared per-account balance (`quota_bytes - used_bytes - held_bytes`) for the authoritative UTC month (`month_start_ms`), persisting a durable `reservation_id` (UUID) bound to the transfer. Inline and presigned transfer creations share the exact same `transfer_reservations` ledger and `payload_hash = SHA256(JSON.stringify(envelope))`, so retrying or downgrading the same `transfer_id` never double-charges.
       - **Authoritative billing month and UUID replay**: The mailbox records an unconfirmed `reservation_id` UUID and pending month sentinel before deduction; the **first authority that actually executes the debit** (either the Account DO locally using its own authoritative UTC clock/month while ignoring differing caller timestamps, or Cloud D1 under the legacy/fallback reserve path) binds the authoritative `month_start_ms` to that `reservation_id`. Every subsequent replay of the identical transfer or `reservation_id` (across lost HTTP responses, handoff/rollback transitions, UTC month rollovers, or full quota in a newer month) **preserves and returns that same `reservation_id` UUID and original billed `month_start_ms`**, never charging the newer month or re-evaluating past debits against new-month quota; modified envelope payloads or byte sizes for an existing transfer MUST return `409`. Transfer-ID deduplication state remains preserved across `POST .../ack` and `DELETE .../transfers/{id}` for the permitted replay lifetime so delayed retries cannot trigger a second debit. Insufficient remaining monthly quota rejects new transfer creations with HTTP `429` (`resource_exhausted` in Engine/client mapping). For ordinary creates, subsequent `upload-url`, `commit`, `GET`, `ack`, and `DELETE` requests perform no additional quota deduction. The reserved path in [§4.4](#44-small-online-deliveries-with-releasable-relay-quota) settles on terminal accounting.
     - **Synchronous credential write-through & Cloud → Relay projection (`POST /_internal/projection`)**: When `uc-cloud` issues a new credential (`uc_dc_...` or `uc_ak_...`), `uc-cloud` MUST synchronously push the projection—including usable account quota state—to official Relay via `POST /_internal/projection` before returning the credential to the caller. Failed credential issuance (e.g., `503` when projection write-through fails) MUST compensate or retry cleanly without leaking/consuming an active key slot. `POST /_internal/projection` is authenticated over an independent Worker service binding restricted to trusted internal callers and accepts:
       - Credential event: `{kind: "credential", key_hash, subject, scope, expires_at_ms, max_transfer_bytes, revoked, revision}` — where `scope` represents verified relay admission (exact `"relay"` or an explicit denied/unscoped representation for legacy `NULL`-scope rows so a batch containing legacy unscoped credentials marks those keys denied rather than failing the whole batch with HTTP `400`), `expires_at_ms` is nullable (`null`/omitted for non-expiring manual `uc_ak_...` keys), and the record preserves the projection source of session-family revocation (so `/account/devices` revocation, logout, and refresh-token replay project `revoked: true` for affected `uc_dc_` keys while leaving `uc_ak_` keys unaffected).
       - Account event: `{kind: "account", subject, quota_bytes, revision}` — updates `quota_bytes` on plan changes without overwriting already-deducted `used_bytes`.
       - Explicit quota-authority handoff & migration/reactivation snapshot: carries `epoch`-scoped authority state across initial cutover, same-month rollback, and same-month reactivation. Forward activation (Cloud → Relay) imports the **frozen absolute monthly `used_bytes`** (for `month_start_ms`) read after pausing the previous ledger; rollback (Relay → Cloud) settles pending Relay `reservation_id` entries onto Cloud's existing ledger rather than re-adding Relay's cumulative total `used_bytes` as an increment. Ordinary plan updates MUST NOT reset or overwrite online `used_bytes`, and stale or lower-`epoch` updates MUST NOT resurrect dual-write.
       - Monotonic revisions & no resurrection: Each record enforces monotonic `revision`; revocations may be redelivered or backfilled, and stale revisions MUST NOT resurrect a revoked credential or overwrite newer state.
     - **Relay → Cloud asynchronous ledger settlement (`POST /api/relay/v2/quota/settle`)**: Official Relay settles persisted transfer deductions asynchronously outside the transfer request chain over the existing service binding and internal authentication (`POST /api/relay/v2/quota/settle`):
       - Request: `{entries: [{reservation_id, subject, month_start_ms, bytes}]}`
       - Response: `{results: [{reservation_id, status: "settled" | "conflict"}]}`
       - `subject` reuses the account identifier established at verification/projection; `month_start_ms` is the UTC month start in milliseconds; `reservation_id` is persisted at transfer creation and reused across every retry. Replaying an entry with identical `(subject, month_start_ms, bytes)` is idempotent and returns `status: "settled"` (mismatched billing period or `bytes` returns `status: "conflict"`). Retention/cleanup MUST preserve confirmed accounting and `reservation_id` idempotency across the permitted retry window so a cleaned-up reservation cannot accept mutated bytes as `"settled"`.
       - `uc-cloud` settlement MUST NOT re-authorize credentials or reject previously admitted usage based on current plan/quota, and MUST NOT drop late authorized usage (across retries, Cloud outages, or UTC month boundaries).
     - **Revocation/plan effective point, expiry, prolonged `uc-cloud` outage, and administrative handoff pause**:
       - Revocations and plan/quota adjustments take effect at the moment official Relay applies the corresponding `POST /_internal/projection` update. Relay enforces `expires_at_ms` locally only when `expires_at_ms != null` (manual keys without `expires_at_ms` do not expire on time alone).
       - During prolonged `uc-cloud` outages (including Relay cold starts and restarts), official Relay **MUST continue admitting transfers** whenever the synced credential on Relay is valid (`!revoked && (expires_at_ms == null || expires_at_ms > now) && scope == "relay"`) and the shared local account balance is sufficient. There is **no 30-minute outage cutoff** and **no data-plane fallback to `uc-cloud`**; durable `reservation_id` entries remain queued locally and settle asynchronously when Cloud recovers.
       - **Administrative cutover / rollback brief pause (`503` + `Retry-After: 5`) and crash-recovery invariant**: Only during an explicit administrator-initiated authority cutover or rollback transition (`draining_to_relay` or `draining_to_cloud`), new official transfer creations (`POST .../transfers`) and new official credential issuances may pause briefly, returning HTTP `503` (e.g., `quota_handoff_in_progress`) with `Retry-After: 5` (a retry hint, not a downtime SLA). All already-created transfers MUST continue uninterrupted through `upload-url`, COS/R2 `PUT`/`GET`, `commit`, `events` (WebSocket), `transfers` listing, chunk `GET`, `ack`, and `DELETE`. Durable handoff state MUST survive restarts (`SIGKILL`) and **MUST NEVER allow dual-write at any stage**:
         - Before new-authority activation, writes remain stopped on both sides until `handoff` is retried and completes activation.
         - After new-authority activation (even if the prior authority or caller has not yet completed confirmation/routing cleanup), **only the activated new authority may write**: in forward cutover, once Relay is activated while Cloud has not yet confirmed, Relay MAY continue admitting new transfer creations while Cloud remains closed; in rollback, once Cloud has become the deducting authority while Relay routing is still paused, only Cloud admits new deductions while Relay remains closed, and retrying `handoff` idempotently completes routing recovery without dual-write.
     - **Pre-cutover / post-cutover compatibility, migration, rollback, and non-official path**:
       - Before cutover, legacy `UniClipboard/relay` (`d51e721`) consults `POST /api/relay/v2/keys/verify` (`200 { allowed: false, reason }` fail-closed without updating `last_used_at` on unknown/revoked/expired/insufficient-scope/revoked-family keys) with a configurable cache (60s positive / 10s negative). Both pre-cutover and post-cutover official Relay preserve identical client-facing HTTP v1 interfaces, status codes, and COS/R2 upload/download + `commit` behavior.
       - Migration, same-month rollback, and same-month reactivation preserve active `uc_dc_...` and `uc_ak_...` credentials under a single active quota authority per `epoch`: forward activation imports the frozen absolute monthly `used_bytes` from the paused source ledger, whereas rollback settles Relay's pending reservation entries onto Cloud's ledger without re-adding the cumulative total as an increment, ensuring monthly totals neither exceed quota nor drop usage.
       - At any instant, each transfer's usage has only one deducting party (either legacy Cloud verify/reserve or Relay local ledger—never double-charging the same transfer). Before rolling back to the legacy synchronous path, unsettled settlement backlog on Relay MUST be reconciled/drained to `uc-cloud`; compatibility/rollback switches default to safe values and are not toggled blindly in production.
       - The non-official (self-hosted / compatible) path (`sync.relay.url` or `UNIC_RELAY_URL` with optional static `RELAY_ACCESS_KEY` / `RELAY_ALLOWED_PUBKEYS` or unauthenticated mode) remains completely independent of `uc-cloud` projection, `AUTHORITY_DO`, and quota settlement.
       - Internal projection and settlement endpoints reject untrusted callers; logs, metrics, traces, and errors MUST never record secrets, raw keys, `key_hash`, presigned URLs, or clipboard payloads.
   - **Mobile target-bound persistence, startup recovery, and verification boundary**: `bindings/mobile` keeps settings in `mobile-settings.json` (clearing plaintext `access_key` and projecting only redacted `has_access_key`) while storing manual self-hosted keys separately in owner-only `mobile-relay-secret` (`0600`) as target-bound JSON `{"target": "<canonical-url>", "access_key": "..."}`. Each file is replaced independently via temp-file write/sync/rename (`saveRelaySecretAtomic` and `saveSettingsAtomic`); if saving fails, `UpdateSettings` attempts best-effort restoration of the prior secret file and in-memory Engine settings state (ignoring restore errors if recovery writes fail) rather than providing cross-file atomic rollback. On startup, `loadRelaySecretForTarget` admits a persisted key only when its recorded canonical target matches the loaded `sync.relay.url` (or explicit empty target); unattributed legacy records, target mismatches (including preset interrupted dual-write states), or malformed/empty files are rejected and attempted to be removed (healing `has_access_key` to `false` when not proven) before Engine starts. Isolated Go probes and emulator/simulator cold-start flows exercised pre-seeded disk recovery states and runtime URL/key isolation, whereas live mid-write `SIGKILL` process termination, arbitrary filesystem error exhaustive recovery, browser-to-native PKCE callback return, signed App Group / iOS Keyboard Extension handoff, Android background credential renewal, and physical-device two-peer sync remain `NOT_RUN`.

#### Cloud session recovery

The shared session manager serializes refresh under `cloud-session.lock`. Before
`POST /api/auth/refresh` it persists the current `refresh_token` and a new
`refresh_request_id` in the same private session file. The ID is 32 random bytes
encoded as canonical unpadded base64url. It is secret and must stay out of
status, logs, events, diagnostic exports and errors. An already cancelled
caller cannot start a refresh. Once started, only the refresh can outlive
caller cancellation, until the earlier of the original deadline and eight
seconds. The manager atomically replaces the token and removes the ID before
using the result. On an ambiguous failure, including a truncated response or
failed write, the next attempt reads the same pair from disk.

Cloud accepts the ID as an optional JSON field. A malformed ID fails with
HTTP 400 before rotation. A retry with the same token and ID may recover the
same immediate successor only while it is current, unexpired and unrevoked
in the same live sign-in. Recovery issues an access token without extending
the refresh lifetime or creating a second successor. Cleanup retains the
immediate predecessor of a live token for recovery and logout. Presenting
a rotated token without the matching operation remains subject to the
single-use replay rule above. Existing clients can omit the field.

Logout attempts family revocation first, including an unacknowledged rotation,
then best-effort device cleanup using the existing access token. It never
starts a new refresh. A definitive `401 invalid_grant` or `401 session_revoked`
clears pending state with all other secrets. See the
[recovery model and tests](../../formal/cloud-refresh/README.md).

#### Official Relay fleet

Cloud issues the directory over the authenticated session. Token exchange, token refresh and `GET /api/v1/device-credentials/relay/discovery` return `relay_url`, `trusted_relay_origins`, and `trusted_relay_origins_expires_at_ms`. The directory remains valid for at most five minutes. The client refreshes an expired directory before new delivery. A deployed legacy Cloud without a directory retains single-origin behavior. An enabled regional node can be selected using the Cloud ingress country. After repeated event connection failures, the receiver selects the global mailbox if the current Cloud directory includes it. Previously advertised mailboxes can continue receiving until their transfers expire. A disabled or draining origin leaves fresh directories.

`POST /api/v1/device-credentials/relay` accepts `relay_origin` for an enabled official origin. The client verifies the origin in the response and caches the credential by origin under the session lock. Each Relay client sends only its own origin's credential. Existing delivery clients retain their mailbox and origin through upload, download and acknowledgment. For a draining origin, `drain: true` renews access for an active session family that already had a non-revoked credential for that origin. The renewal lasts at most 30 minutes. Relay allows reads, upload completion and acknowledgments for existing transfers. Relay rejects new transfers and sender registrations during drain. A disabled origin rejects credential renewal.

Cloud retains the authoritative quota ledger in `mode = "cloud"`. An administrator registers a public HTTPS Relay API with its management key. The registration gives the Relay a stable node ID, Cloud origin and node credential. The node uses its ID and credential to verify client credentials and to use `POST /api/relay/v2/leases/acquire`, `POST /api/relay/v2/leases/settle`, `POST /api/relay/v2/reservations/acquire`, and `POST /api/relay/v2/reservations/settle`. A node caches verification for at most five minutes and respects individual credential expiry. Registering a node requires no historical projection.

Cloud reserves a lease grant from available quota in the original UTC month. The grant is the smaller of 100 MiB and 20% of the available bytes. The lease expires after ten minutes or at the end of the month, whichever comes first. The node durably records a transfer against an active lease before accepting it. At 70% of the grant, the node schedules settlement and starts renewal. A full-size synchronous hold covers a transfer that cannot fit a lease. A durable reservation ID pins the accounting path through retry. A quota rejection returns HTTP 429. If local admission cannot proceed and Cloud is unavailable, the node returns HTTP 503.

Cloud counts settled usage and outstanding holds in one admission balance. Settlement is cumulative and applies to the original month. On final settlement, Cloud releases unused quota only after the Relay closes the lease and resolves its releasable reservations. An expired or unreachable node's unverified balance stays held until reconciliation. A new UTC month has a separate balance. The existing single-origin deployment can continue with synchronous Cloud accounting until it is registered and enabled for leases.

### 3.3 HTTP API（普通路径 Direct-to-S3 控制面 + 在线短文本内联快路径）

Control-plane requests use the receiver's mailbox origin for the lifetime of the transfer. A self-hosted instance uses its configured origin. Official instances use the trusted receiver origin selected through the profile exchange. On the ordinary path, clients send ciphertext to object storage using short-lived AWS SigV4 presigned URLs. Official instances can route mainland China uploads to Tencent COS and other uploads to Cloudflare R2. Each transfer retains its storage profile for download, acknowledgment and expiry cleanup. Self-hosted storage supports S3, COS, R2, OSS and MinIO. The [short-text inline path](#online-short-text-e2ee-inline-fast-path-single-chunk-text) applies to eligible single-chunk ciphertext.

| 方法与路径 | 鉴权 | 作用 |
|---|---|---|
| `GET /healthz` | 无 | 健康检查，返回 JSON（含 `status`、`service`、`runtime`、`storage`、`storage_profiles`）；支持在线短文本内联的服务端在响应头附带 `X-Unic-Relay-Inline-Max-Bytes: 65536` |
| `PUT /v1/relay/mailboxes/{mailbox_id}/senders/{token_hash}` | Owner Auth | 登记/更新一个允许向本信箱投递的令牌哈希（支持带 `max_bytes`） |
| `DELETE /v1/relay/mailboxes/{mailbox_id}/senders/{token_hash}` | Owner Auth | 吊销指定对端投递令牌 |
| `POST /v1/relay/mailboxes/{mailbox_id}/transfers` | `Authorization: Bearer <delivery_token>` | **统一创建传输（单块与多分块统一入口）**：普通路径提交外层签名 `envelope` JSON，立即推送 WebSocket `transfer_announced` 事件，返回 `{transfer_id, expires_at_ms, max_chunk_bytes, upload_mode: "presigned", upload_urls: [{index, method, url, headers?, expires_at_ms}, ...]}`（最多内联前 16 块的预签名 `PUT` 授权）；[Short-text frames](#online-short-text-e2ee-inline-fast-path-single-chunk-text) can return `inline`, negotiated `direct` or `presigned` in the same response. |
| `POST /v1/relay/mailboxes/{mailbox_id}/transfers/{transfer_id}/chunks/{index}/upload-url` | `Authorization: Bearer <delivery_token>` | 普通路径下为超出内联数量（`index >= 16`）或预签名已过期的分块签发/刷新短时效预签名 `PUT` URL，返回 `{method: "PUT", url, headers?, expires_at_ms}` |
| *直连对象存储 `PUT <presigned_url>`* | URL 预签名 | 普通路径下发送端直传第 `index` 块密文 `C[index]` 至 S3 兼容对象存储（严禁携带任何中转鉴权头） |
| `POST /v1/relay/mailboxes/{mailbox_id}/transfers/{transfer_id}/chunks/{index}/commit` | `Authorization: Bearer <delivery_token>` | 确认第 `index` 块直传完成：服务端执行 S3 `HeadObject` 校验对象存在且大小合法（超限则立即删除对象并返回 `413`），置位可用位图并推送 WebSocket `chunk_ready` 事件，返回 `204` |
| `GET /v1/relay/mailboxes/{mailbox_id}/events` | Owner Auth | **WebSocket 升级长连接**（`http://` → `ws://`，`https://` → `wss://`；非 WebSocket 升级请求含旧版 SSE 一律返回 `426 Upgrade Required` 与 `Upgrade: websocket`）。握手携带 Owner Auth 请求头、`X-Unic-Relay-Key` 与可选 `Last-Event-ID`；升级后的接收端附带 `?inline=1` 以协商 [Online Short-Text E2EE Inline Fast Path](#online-short-text-e2ee-inline-fast-path-single-chunk-text)，服务端在 `101` 握手响应头返回 `X-Unic-Relay-Inline-Max-Bytes` 与随机 128-bit `X-Unic-Relay-Subscription-ID`。**心跳保活**：客户端每 25–30s 发送纯文本帧 `"ping"`，服务端回复纯文本帧 `"pong"`（配合 Cloudflare DO Hibernation Auto-Response 零唤醒回复），客户端收到 `"pong"` 更新心跳时间并忽略，超时未收到响应则主动断开重连。**事件帧**：服务端推送 JSON 文本帧 `{"id":"<event_id>","event":"transfer_announced"\|"chunk_ready","data":{...}}`（`data` 内继续支持可选 `download_grant` 与瞬态 `inline_chunk_b64`）。**优雅断开**：客户端在上下文取消时发送 WebSocket Normal Closure（`1000`）帧，并在持有 `X-Unic-Relay-Subscription-ID` 时调用 `DELETE .../events` |
| `DELETE /v1/relay/mailboxes/{mailbox_id}/events` | Owner Auth（签名覆盖路径与请求体） | 优雅停机/挂起时按请求体 `{"subscription_id":"<id>"}` 精确注销单个事件订阅连接并关闭（未知或已关闭 ID 幂等返回 `204`；非法体 `400`；未认证拒绝；不影响同信箱其余活跃连接） |
| `GET /v1/relay/mailboxes/{mailbox_id}/transfers` | Owner Auth | 列举当前未过期的待领取传输摘要及可用分块位图（用于冷启动/前台恢复补拉；仅返回元数据，不内联密文） |
| `GET /v1/relay/mailboxes/{mailbox_id}/transfers/{transfer_id}/chunks/{index}` | Owner Auth | 普通路径下为已提交分块 `index` 签发短时效预签名 `GET` URL，返回 `{method: "GET", url, expires_at_ms, size}`；内联传输的 `index = 0` 按 [Online Short-Text E2EE Inline Fast Path](#online-short-text-e2ee-inline-fast-path-single-chunk-text) 处理（仅显式请求 `Accept: application/octet-stream` 时返回原始密文流） |
| *直连对象存储 `GET <presigned_url>`* | URL 预签名 | 普通路径下接收端直连下载第 `index` 块密文 `C[index]`（严禁携带任何中转鉴权头；下载后强制校验 `SHA256(C[index]) == chunk_hashes[index]` 与 AEAD） |
| `POST /v1/relay/mailboxes/{mailbox_id}/transfers/{transfer_id}/ack` | Owner Auth | The receiver confirms consumption after a durable local history commit. The Relay removes the transfer metadata and all stored chunks. For an inline transfer, it deletes the mailbox ciphertext without an object storage call. |
| `DELETE /v1/relay/mailboxes/{mailbox_id}/transfers/{transfer_id}` | Owner Auth 或对应 `delivery_token` | 发送方取消未完成上传或接收方主动拒绝/清理，普通路径立即 `DeleteObject` 清理全部对象，纯内联传输仅删除信箱短期密文（零 S3 删除调用） |

**Optional live download authorization.** For a committed single-chunk transfer, an owner-authenticated live `chunk_ready` event with `chunk_index: 0` can carry `download_grant`. It has the same `method`, `url`, `expires_at_ms`, `size`, and optional `headers` fields as the chunk download endpoint. The method is `GET`, the expiry is required, and the size equals the signed envelope's total ciphertext length. A Relay that supplies this field issues it only on the live owner stream and excludes it from stored or replayed events. Relay support is required to activate the optimization.

The client accepts at most 8 KiB of grant JSON and retains one grant in memory for a verified single-chunk assembly. It consumes the grant once and uses the existing object-storage restrictions and ciphertext verification. A missing, malformed, expired, rejected, or unusable grant falls back to the authenticated chunk download endpoint. A failed inline attempt can retry through that endpoint while the assembly remains active. Mailbox catch-up and multi-chunk transfers use the authenticated endpoint. The grant is omitted from Engine events, logs, status, and history.

#### Legacy SSE compatibility

Clients released before the WebSocket migration may subscribe using Server-Sent Events (SSE). A WebSocket-only Relay rejects those subscriptions with HTTP `426 Upgrade Required`. The older client then receives neither live mailbox events nor the catch-up query triggered by a successful subscription, but its startup mailbox listing is a separate HTTP request. The current WebSocket client does not fall back to SSE. This transport requirement does not apply to P2P delivery.

#### Online Short-Text E2EE Inline Fast Path (Single-Chunk `text/*`)

To eliminate object-storage round-trips (`PUT`/`HEAD`/`COPY`/`GET`/`DELETE`) for eligible small text transfers while preserving zero-knowledge E2EE, P2P priority, quota accounting, and backward compatibility:

1. **Server Capability Advertisement & Client Cache**:
   - Capable relay servers advertise the fixed header `X-Unic-Relay-Inline-Max-Bytes: 65536` on `/v1/relay/mailboxes/*` and `/healthz` responses (absent on legacy servers). Self-hosted Go `hyper-relay` remains `presigned`-compatible without inline storage.
   - `relayclient.Client` tracks a 3-state per-origin capability (`unknown` -> `enabled(max)` or `disabled`), converged from HTTP control responses and WebSocket handshake responses. When capability is `unknown` or `disabled`, the client uses standard `Envelope` JSON (`upload_mode: "presigned"`).
   - If cached `enabled` capability becomes stale during a server rollback/mixed deploy and `POST .../transfers` with `application/vnd.unic.relay-inline-v1` receives an explicit legacy format rejection (`400 invalid_json` or `415`) **without** `X-Unic-Relay-Inline-Max-Bytes`, the client marks capability `disabled` and retries **once** idempotently with plain `Envelope` JSON (`presigned`). Auth (`401`/`403`), quota (`429`), conflict (`409`), `5xx`, and ambiguous outcomes MUST NOT resend a create request.
2. **Receiver Capability Negotiation (`GET .../events?inline=1`) & Graceful Unsubscribe (`DELETE .../events`)**:
   - Upgraded receivers subscribe with Owner-Auth-signed WebSocket upgrade `GET /v1/relay/mailboxes/{mailbox_id}/events?inline=1` (`ws://` / `wss://`). Non-WebSocket requests (including legacy SSE) are rejected with `426 Upgrade Required`.
   - For authenticated `inline=1` WebSocket streams, capable servers generate a per-connection random 128-bit hex ID and return it in the `101` handshake response header `X-Unic-Relay-Subscription-ID`. Legacy servers omit this header.
   - When an established WebSocket stream's lifecycle context is canceled by graceful suspend/shutdown (`SetRuntimeState(RuntimeSuspended)` / `Stop`), the client sends a WebSocket Normal Closure (`1000`) frame and (only when `X-Unic-Relay-Subscription-ID` was returned) issues a single Owner-Auth-signed `DELETE /v1/relay/mailboxes/{mailbox_id}/events` with JSON body `{"subscription_id":"<id>"}` under a detached fixed `500 ms` deadline (`+0` sending RTT); `Engine` stop waits via its existing `wg` barrier before returning. The server removes only the exact matching subscription in that mailbox, clears its timer, closes its WebSocket, and returns `204` (idempotent `204` for unknown or already-closed IDs; `400` for malformed JSON or invalid `subscription_id`; `401`/`403` when unauthenticated or mismatched owner). Concurrent reconnects receive fresh IDs and are never closed by an older connection's `DELETE`.
   - With live subscribers, all must support `inline=1`. With no live subscribers, the Worker may store inline only if the last authenticated owner subscription advertised `inline=1`. A legacy subscription clears that capability. Disconnect and unsubscribe remove live delivery, while the capability remains available for offline catch-up. Unknown receivers use object storage. Servers without offline support still require a live inline subscriber.
3. **Client Eligibility & Wire Frame (`POST .../transfers`)**:
   - Client-side eligibility is strictly restricted to non-file `text/*` payloads (`PartRepresentation` only, every MIME `text/*`), `total_chunks == 1`, and `total_ciphertext_bytes <= min(serverInlineMax, 65536)` (fixed `64 KiB` cap). Images (`image/*`), files (`PartFile`) and directories never use Inline. A single-chunk payload may use negotiated Direct when within the advertised Direct size limit; otherwise it uses `presigned`. Multi-chunk payloads use `presigned`. All modes retain the existing authorization and size limits.
   - Eligible transfers send `Content-Type: application/vnd.unic.relay-inline-v1` with `EncodeSingleFrame(envelope, ct0)` (`u32_be(len(env_json)) || env_json || ct0`). Outer `Envelope` schema, signatures, and `payload_hash` are unchanged. A sender that can consume a completed Direct response sets `X-Unic-Relay-Accept-Direct: 1` on this request. The Worker never returns `direct` for an inline request without this opt-in.
4. **Server Validation, Commit-Point Decision & Same-RTT Downgrade**:
   - Before any quota check or deduction, the server validates `env.total_chunks == 1`, `0 < len(ct0) <= 65536` (`413` if over fixed `64 KiB`), `len(ct0) == env.total_ciphertext_bytes && len(ct0) <= env.chunk_size + 16` (`400 size_mismatch`), and `SHA-256(ct0) == env.chunk_hashes[0]` (`400 chunk_hash_mismatch`).
   - After quota admission, check receiver capability and the mailbox ciphertext budget (1 MiB, 1048576 bytes) synchronously with the inline commit. The same limits and expiry apply online and offline.
   - If all hold, the server atomically stores `transfers_v2` (`available_bitmap = "AQ"`), a single ciphertext row in `inline_chunks`, metadata-only `events` (`transfer_announced` without ciphertext), and optional `notifications` (metadata-only), and returns `200 { transfer_id, expires_at_ms, max_chunk_bytes, upload_mode: "inline" }` with **zero S3 calls**.
   - If receiver capability or mailbox capacity prevents inline storage, the Worker may commit the verified frame directly to protected object storage for an opted-in sender. A successful `upload_mode: "direct"` must match the requested transfer ID. No sender PUT or chunk commit follows. Keep the original reservation, storage profile and expiry. Without opt-in or upload capacity, or on a transient storage failure, return `presigned` with grants in the same response. Permanent storage failures do not report delivery. A matching retry may resume a pending write without charging quota twice.
5. **Live Delivery, Disconnected Catch-Up & Cleanup**:
   - Live `transfer_announced` WebSocket JSON frames carry transient `inline_chunk_b64` (unpadded base64url) inside `data` only to live `inline=1` subscribers; `events` rows and `Last-Event-ID` replays never store or emit ciphertext. On receipt, Engine verifies `SHA-256` and AEAD via `OpenChunk`; if inline decryption fails, `runAssembly` falls back to `GET .../chunks/0`.
   - If an eligible receiver was offline at commit or disconnects *after* an inline commit succeeds — or when a network drop or graceful suspend has not yet been observed by the Relay Durable Object at commit time (because network failure not yet observed by the Relay is unavailable information, and idle WebSocket sockets only observe remote close asynchronously after write/ping-pong or runtime signal propagation) — that committed inline transfer MUST still be recoverable on reconnect via `GET .../transfers` (`available_bitmap: "AQ"` without inlining ciphertext in the list) followed by Owner-Auth `GET .../transfers/{id}/chunks/0` with explicit `Accept: application/octet-stream` (client sends `Accept: application/octet-stream, application/json`), returning `200 application/octet-stream` (`Cache-Control: no-store`) directly from `inline_chunks` with zero S3 calls. Regular S3 chunks still return JSON `PresignedDownload`; requesting an inline chunk without `Accept: application/octet-stream` returns `406 not_acceptable` (no lazy S3 write).
   - `POST .../ack`, `DELETE .../transfers/{id}`, and TTL expiration remove the `inline_chunks` row with zero S3 `DeleteObject` calls for pure-inline transfers. `PUT .../upload`, `POST .../upload-url`, and `POST .../commit` return `409 conflict` on inline transfers.
6. **Rollback Expectations**:
   - Legacy clients do not produce inline transfers and do not connect with `?inline=1`. If a participant rolls back to a legacy binary after an inline transfer was already committed, that pending item waits for an upgraded client or TTL expiration. Rolling back the server binary requires draining active inline transfers first; no extra configuration layer is added for rollback.

#### Direct-to-S3 客户端强制安全约束

1. **严格剥离中转凭据**：请求预签名对象存储 URL 时，绝不发送 `Authorization`、`X-Unic-Relay-Key` 或任何 `X-Unic-*` Header；重定向目标同样剥离敏感 Header。
2. **预签名 URL 的 SSRF 防护**：默认强制 `https://`（仅在客户端配置为回环测试地址或显式测试模式时允许回环 `http://`），且在拨号阶段验证解析出的实际 IP，拒绝拨号私网、环回、链路本地（含云元数据 `169.254.169.254`）、CGNAT、组播与未指定地址（防范 DNS Rebinding）；当双栈 DNS 解析同时包含允许与被拒地址（例如本机代理同时返回 IPv4 与 IPv6 ULA Fake-IP）时，过滤被拒地址并仅尝试允许地址，若无任何允许地址则以 `address_blocked` 失败。
3. **预签名 URL 脱敏**：预签名 URL 携带临时签名凭据，视为秘密，绝不写入日志、事件、状态 DTO 或错误文本。
4. **端到端完整性与大小硬边界**：下载前校验服务端申报的 `size <= maxBytes`，读取响应体时仍使用 `LimitReader(maxBytes+1)` 截断保护；解密前强制校验 `SHA256(C[i]) == envelope.chunk_hashes[i]` 与 AES-256-GCM 认证。

标准错误状态码：`400`（格式/大小越界）、`401`/`403`（签名或令牌无效）、`404`/`410`（不存在或已过期消费）、`409`（重复或冲突）、`413`（超单次/单块上限）、`426`（事件端点非 WebSocket 升级请求）、`429`（限流/信箱满）、`5xx`（服务端或对象存储暂不可用）。客户端一律映射为 Engine 稳定错误码，不透传服务端自由文本或预签名 URL。For the official hosted Relay local-admission path, HTTP `429` also covers exhausted monthly per-account quota (mapped by `relayclient` and Engine to `resource_exhausted`), and during explicit administrator authority cutover or rollback transitions (`draining_to_relay` / `draining_to_cloud`) new official transfer creations and new official credential issuances may return HTTP `503` (e.g., `quota_handoff_in_progress`, mapped by `relayclient` to `unavailable`) with `Retry-After: 5` (retry hint, not a downtime guarantee) while in-flight transfers continue uninterrupted. All external client endpoints, status codes, and direct COS/R2 upload/download + `commit` flows remain backward-compatible across the cutover.

---

## 4. 混合调度与回退语义（Engine 契约）

### 4.1 逐目标路由判定

Explicit oversized file or directory sends select named devices and enter the [LAN Direct file path](engine-clipboard-contract.md#lan-direct-transfers) before ordinary Relay routing. The file path requires an independent LAN grant and uses only authenticated LAN streams and LAN data connections.

For ordinary content, the Engine registers each authorized target once and selects the route when that target's queued job starts. It checks the current binding and applies the following order.

1. Use the current [approved LAN session](sync-backend-contract.md#endpoint-exchange-and-authentication) when eligible. An unavailable session can lead to an independently authorized alternative before transmission. Once the LAN send starts, a missing receipt can trigger result lookup for the same transfer ID and content view. It does not trigger a second body on another route.
2. Prefer a current, authorized P2P session with fresh `direct` evidence. Before choosing an eligible Relay route for a stale path, allow one [active check](sync-backend-contract.md#peer-session-liveness-probes-and-link-inspection) of that connection. It shares a 100 ms deadline with any competing LAN check. A confirmed direct result can win immediately. Eligible [small deliveries](#44-small-online-deliveries-with-releasable-relay-quota) and [chunk continuation](#54-p2p-to-relay-continuation) can start Relay when direct progress stalls or transport recovery requires it. Chunk continuation can also use measured sustained slow progress as defined in section 5.4.
3. Start eligible Relay delivery without waiting for P2P reconnect. When outbound P2P is disabled, skip peer handoff probes, chunk writes and peer recovery on HTTP failure. Relay requires enabled policy, a valid `relay_profile`, and available quota. A received profile withdrawal makes that target ineligible for new Relay uploads until it advertises a valid profile again. The sender checks that the planned mailbox and token still match the saved route before creating a Relay transfer, including a queued send, hedge, or chunk continuation. The encrypted clipboard header, encoded body and authentication tags must fit within `effective_relay_max_bytes`. Compress TIFF before this size check. Original images use an ordinary stream for P2P and remain outside online chunk continuation.
4. Use a remaining authorized Tailcat session as the compatibility path if Relay is ineligible or the Relay attempt establishes that switching is safe. A passive `derp`, `peer_relay` or `unknown` observation does not qualify as confirmed direct evidence. A link display snapshot does not supply routing evidence.

The [send-time check](sync-backend-contract.md#peer-session-liveness-probes-and-link-inspection) can close an idle session before writing a body. Engine can start eligible Relay while P2P reconnects. A target with no route reports the applicable unavailability, policy or size result. `relay_stored` confirms Relay storage. `remote_received` requires a receiver result.

### Shared uploads for offline recipients

The built-in peer backend advertises `relay_shared_v1` in the authenticated
peer hello. The client records that capability against the saved Relay
profile revision in existing Store metadata. A fresh older-client profile
clears it. A successful `GET /healthz` with the header
`X-Unic-Relay-Shared-Version: 1` confirms support at that Relay origin.

Within one dispatch, the sender can group two to eight offline targets with
the same canonical Relay origin and the same final ordered parts after
per-device filtering. Each group acquires its members' idle send queues
together. Online targets, busy queues, different content views, and peers
without the capability use existing routing. The sender rechecks current
bindings, route capabilities, LAN and P2P availability, content policy and
the exact ciphertext length before creating a group. After Relay admits the group,
delivery is through Relay. An authenticated target can claim the copy when
it comes online.

The sender generates a fresh CEK for the group. Each recipient receives its
own signed version-2 envelope with a CEK wrapped to that recipient's key.
All envelopes share the sender, transfer ID, timestamps, size, layout, and
chunk hashes. The version-2 envelope body uses
`unic/relay-envelope/v2\0` and version byte 2. The existing envelope
signature, wrapping and envelope-AAD domains apply over that versioned body.
The chunk salt, key, nonce and AAD domains use `v2\0`. Chunk AAD uses the
canonical Relay origin in the field that carries the recipient ID in v1.
All other fields and encodings follow §§2.3–2.5. Version-2 shared ciphertext
is accepted through the Relay receive path.

- `POST /v1/relay/mailboxes/{anchor}/shared-transfers` accepts
  `{deliveries: [{mailbox_id, delivery_token, envelope}, ...]}`. The first
  item identifies the anchor and its token matches the Bearer token.
  Relay checks each mailbox's token and size limits. It keeps a durable
  identity for the common manifest and, on official Relay, charges the
  sender's account for the total ciphertext length once at creation.
  The response uses the ordinary presigned create fields.
- Each `POST .../shared-transfers/{id}/chunks/{index}/upload-url` obtains
  a PUT grant. Each `POST .../shared-transfers/{id}/chunks/{index}/commit`
  marks one immutable stored chunk. The sender uploads each chunk once for
  the group. The control calls use the sender's Relay account credential and the
  anchor mailbox's delivery token bound to the admitted batch.
- `POST .../shared-transfers/{id}/publish` accepts `{exclude: [recipient_id, ...]}`
  for targets canceled or invalidated since creation. Relay rechecks each
  recipient's authorization. The first publication freezes the exclusion set.
  The response lists confirmed mailbox entries in `delivered` and can include
  a `rejected` map from recipient ID to reason (`forbidden`, `payload_too_large`,
  `mailbox_full`, `already_exists`, `expired`, or `excluded`). A
  `503 shared_publish_pending` response can include outcomes confirmed so far.
  Relay resumes pending publication until it completes or expires. The sender
  reports `relay_stored` separately for each confirmed mailbox.
- On an uncertain outcome, the client can retry the same create, commit,
  or publish request. It does not restart the attempt as ordinary per-device
  delivery. Replay preserves the original quota debit and mailbox outcomes.
  When publication cannot be confirmed after retrying, the sender preserves
  any confirmed outcomes and reports the remaining outcomes as unconfirmed.
  An absent feature header leaves the ordinary per-device route available.

Each recipient lists, downloads and acknowledges its own mailbox entry.
The entry points to the same immutable ciphertext as the rest of the group.
A recipient's ACK, discard or token revocation removes its own reference.
Relay retries reference release until it succeeds or expires. An authenticated
sender DELETE with `X-Unic-Relay-Shared-Cancel: 1` can also prevent a pending
shared receipt for that recipient. The echoed header on a successful DELETE
confirms that Relay supports and accepted the shared cancellation.
Relay cleans the stored payload when the last reference is released or the
transfer expires. Each receiver keeps its existing automatic latest-item
and manual catch-up behavior. Older clients keep their ordinary path.
A previously admitted shared entry needs a compatible receiver until it
is consumed or expires.

### 4.2 Operation、TargetStatus、进度与入站放弃（对齐 0034）

直接复用 [0034](../decisions/proposed/0034-sync-transfer-progress-and-receipt-ack.md) 落地到 `engine` 与 `/v1/operations` 的进度与回执数据结构，不重复引入平行的进度或阶段字段：

- **复用 `TargetStatus.Progress`（`TransferProgress`）**：上报中转分块上传及 Phase 2 接力续传的单调字节/分块进度，沿用 `EventOperations` 200 ms 合并节流、`Operation.HistoryID` 与 `ListOperations`；绝不写入 SQLite，不含文件名或路径。
- **扩展 `ReceiptStage` 枚举**：在现有 `"local_written"` / `"remote_received"` / `"remote_discarded"` 基础上新增 **`"relay_stored"`**（中转服务端已接受完整密文分块，等待目标设备领取）。
- **`TargetStatus.TransportRoute`** records the delivery route independently of the receipt stage. Its values are `""` when undetermined, `p2p`, `relay`, `hybrid` for a combined P2P and Relay delivery, and `lan_direct`.
- **发送端终态语义**：
  - 纯中转且所有分块上传成功获服务端确认后，目标进入 `TargetSent` 且 `ReceiptStage="relay_stored"`、`TransportRoute="relay"`；宿主 UI **不得**将 `relay_stored` 渲染为“对方设备已收到或已写入剪贴板”。
  - Phase 2 经 P2P 接力续传完成且双方已协商 `clip_ack` 时，接收端在 `TransferAssembly` 提交或丢弃后经 P2P 回传 `clip_ack`，将发送端目标推进为 `TargetSent` + `ReceiptStage="remote_received"`、`TargetDiscarded` + `ReceiptStage="remote_discarded"` 或 `TargetFailed`（`TransportRoute="hybrid"`）。
- **入站 `OperationReceive` 与中途 `DiscardReceive`**：
  - 经 HTTP 中转下载及 `TransferAssembly` 跨通道拼装的入站传输，统一登记为内存态 `OperationReceive`（`PhaseReceiving` → `PhaseCompleted`）并上报单调 `ReceiveProgress`，直接复用桌面与移动端的接收进度 Toast；
  - 当用户在接收中途调用 `Engine.DiscardReceive(ctx, opID)`（`POST /v1/operations/{id}/discard`）时，Engine 立即中止 HTTP 分块下载与写盘、删除 `TransferAssembly` 暂存、释放配额预留，尽力发送短超时 `DELETE .../transfers/{id}` 清理中转分块，且若存在活跃 P2P 接力会话则同步通过异步控制队列回报 `clip_ack{status:"discarded"}`（或拒绝待确认的 `relay_handoff_offer`），让发送端及时停止续传并转为 `TargetDiscarded`（`ReceiptStage="remote_discarded"`）。

### 4.3 取消、挂起与撤销屏障

- `sync.enabled=false`、`SetRuntimeState(suspended)`、暂停关联、移除关联或 `UnpairDevice` 均立即取消所有在途中转上传/下载 HTTP context，关闭活动 WebSocket 事件连接，等待活跃 I/O 退出后确认撤销屏障。
- 取消在途中转上传时，发送方尽力发起一次短超时（≤ 2s）`DELETE .../transfers/{id}` 清理未完成分块；不阻塞关闭预算。
- 重启进程后不自动重放未完成的中转上传；中转未消费对象随 TTL 自动过期清理。

### 4.4 Small online deliveries with releasable Relay quota

**Eligibility and launch.** The built-in peer session must negotiate `relay_hedge_v1` and `clip_ack` in both directions. The Engine requires an active authorized target, enabled Relay, an eligible Relay route and an available work slot. The delivery must contain a single nonempty `text/plain` representation up to 4 KiB or a single nonempty `image/png` representation up to 32 KiB. Other online deliveries can use [P2P-to-Relay continuation](#54-p2p-to-relay-continuation) when eligible. Otherwise, they use ordinary P2P.

P2P starts first. A recoverable transport failure or 450 ms without receiver progress can start one Relay attempt. Each advancing PNG consumption report restarts the silence interval. Text uses the commit receipt. The Engine caps concurrent hedged sends at four per Engine and caps active hedged receives at 64 logical deliveries. The send job uses a 12 s delivery deadline, subject to its parent deadline. The Relay attempt ends one second before that deadline to leave time for P2P to finish. A Relay timeout or rejection leaves eligible P2P running. These implementation defaults still require physical-device tuning.

**Relay reservation.** Use `POST /v1/relay/mailboxes/{mailbox_id}/reserved-transfers` with the existing Bearer delivery token, an authorized account credential and a signed JSON envelope. Registered lease nodes and legacy nodes with active local quota authority support this path. The Worker requires an unexpired envelope within its lifetime limit and a single chunk of at most 2 MiB plus its 16-byte GCM tag. Existing sender, mailbox and account limits also apply. An unsupported legacy Worker returns HTTP 404. A paused authority or draining lease node returns HTTP 503 with `Retry-After: 5`. A successful response uses the existing presigned create schema and includes a length-bound grant for chunk zero. Upload authorization, PUT, commit, download, ACK and DELETE use the existing transfer routes. The online hedge uses P2P if Relay rejects the reservation.

The account immediately reserves the full ciphertext length in the original UTC quota month. A staging PUT leaves the reservation in place. When the mailbox records a commit, it settles the committed ciphertext with the account ledger. The account can retain the hold while settlement is pending. Cancel, ACK or expiry release unused capacity. The mailbox's durable terminal decision determines commit and cancellation ordering. A commit that wins retains its charge. The same reservation ID and UTC month identify all retries. Legacy projection queues positive finalized usage. Fleet nodes can settle zero bytes to release a confirmed unused hold. Quota authority rollback waits for outstanding reservations and pending settlements. The normal full-charge create keeps its existing semantics.

**Cancellation.** A verified peer result can stop local Relay work. A detached sender DELETE uses the existing delivery token and account credential, and sends `X-Unic-Relay-Reservation-Cancel: 1`. The detached cleanup has its own 2 s deadline after the sender outcome. The Worker echoes that header when it recognizes the operation.

- HTTP 202 with the echo records a bounded pre-cancellation for an unknown transfer. No quota release occurred. A later reserved create for that mailbox, sender and transfer ID receives HTTP 409 with `reservation_cancelled`.
- HTTP 204 with the echo confirms terminal accounting for an existing reservation. Ciphertext already committed remains charged.
- A missing echo, failed request, or deadline expiry leaves cancellation unconfirmed. The Engine does not infer the balance from a cleanup response. Durable Worker retries and expiry handle remaining holds and objects. A canceled upload can schedule a second staging cleanup for expiry plus 60 s to catch a late PUT.

A recorded pre-cancel expires after the maximum transfer lifetime. It applies to the authenticated sender. The Worker allows at most 128 active pre-cancels per sender and 4,096 per mailbox. A new record above either limit returns HTTP 429 with `reservation_cancel_limit`. A duplicate does not extend the deadline. Ordinary sender and owner DELETE retain their existing semantics.

**Shared result.** Both routes carry the same delivery ID and immutable view. The receiver allows one claim per route and resolves one content commit. A verified matching replay reuses that outcome. The receiver rejects a Relay copy with a conflicting view and attempts owner DELETE. A verified receiver commit confirms `remote_received`. Relay storage without a receiver result can retain `relay_stored` and leave the copy available until consumption or expiry. Receiver progress and authenticated result recovery follow the [sync backend contract](sync-backend-contract.md#small-online-delivery-controls).

### 4.5 Relay receive buffer and consumption

- Each Engine reserves one receive slot for a Relay transfer before downloading its payload. The slot covers assembly, validation, and local commit. The same transfer can still receive chunks through Relay and P2P handoff. Live notifications and mailbox queries feed the same slot.
- The receiver may download during startup. It waits for the Engine to become active and running before admitting the assembled content to the receive pipeline. The slot stays occupied until the attempt finishes.
- The receiver queries its active mailboxes during startup and after each successful WebSocket event connection. The second query covers transfers that arrived before the event subscription became active. The Engine uses mailbox listings for disconnect recovery. Failed queries retry with backoff even while the WebSocket stream is connected.
- The Engine adds jitter to exponential retry delays. After each scan finishes, the retry timer waits at most half the default transfer lifetime (five minutes). A failed subscription uses the same ceiling while listings work. When both fail, the subscription delay can reach 30 minutes. A successful listing after failure interrupts that wait. A slow failed handshake cannot reset subscription backoff. A connection must stay open for more than ten seconds to count as stable.
- Credential refusal and HTTP 401, 403 and 429 start with a scheduled delay of at least 30 seconds. HTTP 426 starts at the five-minute interval with jitter. A shared listing retry uses the longest starting interval among the failures. A fresh scan or credential change can interrupt the timer. The existing single retry with a refreshed credential after HTTP 401 happens inside an attempt. These delays apply to background recovery and sender registration cooldowns. They do not schedule new transfer attempts.
- Automatic catch-up selects one eligible transfer across the available mailbox listings. It sorts by the signed envelope creation time and breaks ties by sender ID, transfer ID, and signature. Every chunk of the selected transfer must be available. Older pending transfers in the listing remain on Relay and are skipped by subsequent automatic scans, including after restart. A later manual refresh can claim them until their original expiry.
- An explicit `Engine.RefreshRelay` request queues a query that can claim all eligible, complete pending transfers and ends any current event-stream reconnect backoff. An established WebSocket stream stays open. The request can coalesce with a pending mailbox query. The call returns without waiting for the query, subscription, or transfer completion. An inactive Relay receiver queues no network work.
- Live events and P2P offers can start an assembly before upload finishes. Mailbox queries can update an existing assembly. Releasing the receive slot wakes deferred live deliveries, the selected automatic transfer, or a pending manual refresh as applicable.
- The path that first admits an assembly sets its delivery mode. A pending-mailbox query sets `catchup`. A live event or a P2P handoff sets `live`. Later signals for the same assembly preserve the mode.
- An ordinary HTTP assembly that is waiting for more uploaded chunks yields the slot after five seconds without chunk progress if another transfer is waiting. It leaves the incomplete payload unacknowledged on Relay. The receiver can discover that payload again when the upload finishes.
- Successful submission to the receive pipeline, payload validation, and temporary receipt creation leave Relay consumption pending. After the history transaction commits the payload and its durable deduplication record, the receiver releases the slot and attempts the consumption `POST .../ack`. On rediscovery, the receiver verifies the transfer and can repeat the ACK using a durable record of its history commit. The receiver adds no duplicate history item. Older deduplication records without history commit proof retain their deduplication behavior. Those records do not authorize a consumption ACK.
- Startup, a failed local commit, and interruption before a local commit do not confirm consumption. On stop or suspend, the receiver clears the slot and its temporary files. A later active receiver can fetch the unacknowledged payload again until its TTL expires.
- A processor may set `persist=false`. The receiver can publish a temporary local receipt and record deduplication. A deduplication record for a temporary receipt or an in-flight receive does not authorize consumption ACK. The Relay payload expires by TTL unless a separate cancellation removes it. A verified shared delivery can still trigger the sender reservation cancellation described in [§4.4](#44-small-online-deliveries-with-releasable-relay-quota).
- `DiscardReceive` still uses `DELETE` to explicitly reject and clean up a transfer. Receiving a WebSocket mailbox event or a P2P chunk acknowledgment does not authorize Relay consumption.

---

## 5. Level 3 分块结算与 P2P 接力续传协议（Phase 2）

本节定义大载荷（`total_chunks > 1`）在 HTTP 上传中途、目标 P2P 会话变为 `connected` 时的无缝接力流程。

### 5.1 切换触发条件与 P2P 探测验证（0040）

当目标处于健康推进中的 `relay_uploading` 状态时，建立或恢复 P2P 会话仅使该会话具备**评估资格**，**不得**在未获得接收端送达实证前直接中断在途 HTTP 上传批次。

**主动接力（Elective Handoff）准入与探测门控**：
1. 满足基础前置条件：
   - 目标当前处于 `relay_uploading` 状态且未取消；
   - 目标 `D` 存在经认证且授权有效的 P2P 会话（`trustRevision` 匹配），且双方在 `wire.Hello.Caps` 中同时协商了 `CapRelayHandoff = "relay_handoff"` 与 `CapRelayChunkAck = "relay_chunk_ack"`；
   - 尚未向中转上传完成的剩余字节数 ≥ `HANDOFF_MIN_REMAINING_BYTES`（默认 **2 MiB**）且剩余块数 ≥ 2；
   - 尚未对同一笔 `(transfer_id, peer_id)` 超过单次传输最大接力切换次数（默认上限 **3 次**，防止抖动网络下反复横跳）。
2. **保持 Relay 并执行单块有界探测**：
   - 每笔 `(transfer_id, peer_id)` 传输最多发起 **1 次**探测，重复传输开销硬上限为 **1 个分块**，并受 `HANDOFF_PROBE_TIMEOUT`（默认 **3s**）有界截止时间约束。
   - 探测期间**保持当前 HTTP 上传批次继续运行**；复用原 `transfer_id`、`envelope`、接收端配额预留与共享 `TransferAssembly`。
   - 发送端经 P2P 发送 `relay_handoff_offer` 获取接收端当前状态，从未送达分块（`want_p2p_bitmap`，优先选择尚未完成 HTTP 上传的分块）中选取 **1 块**现有加密分块 `C[index]` 经 `relay_chunk_data` 推送，并等待对应 `relay_chunk_ack`。
   - **唯一有效送达实证**：仅当接收端在探测超时内返回 `relay_chunk_ack{index, status: "recorded"}`（证明该分块由 P2P 率先送达、通过 `SHA256` 与 AEAD 校验并成功落盘）时，才计为探测有效；仅收到 `relay_handoff_ack(accept=true)` 或本机 socket 写入成功均**不构成**有效送达证据。
   - 若返回 `status: "duplicate"`（Relay 已先送达）、`status: "completed"`（传输已完成）、`status: "discarded"` / `"rejected"`、探测超时或 P2P 中断，则立即放弃探测并继续保持 Relay。
3. **预计完成时间比较与切换决策（Engine 独占）**：
   - 仅当经接收端验证的进度与探测耗时支持 P2P 在剩余工作量上拥有更短的预计完成时间（综合考量接收端最新 `have_bitmap`、在途分块与切换开销）时，Engine 才中断未开始的 HTTP 分块并将剩余分块切换至 P2P 续传。
   - 若证据缺失、过期或不足以证明 P2P 更快，或对端未协商 `CapRelayChunkAck`，发送端**不执行主动切换**，继续经 Relay 完成传输。
4. **Relay 终态失败恢复与切换后反向回落**：
   - 若 Relay 上传发生终态失败（不可恢复错误），只要存在已授权且协商了 `CapRelayHandoff` 的 P2P 会话，Engine 仍可按既有有界恢复规则转由 P2P 补齐剩余分块（不要求主动探测通过）。
   - An active P2P probe retains its own deadline after an HTTP upload fails. P2P recovery can use the same session and any chunks the receiver confirms during the probe.
   - 若切换至 P2P 后连接中断或推送失败，发送端依据已验证的 `have_bitmap`（含 `relay_handoff_ack` 与 `relay_chunk_ack` 回报的进度）恢复经 HTTP 上传剩余未确认分块，保留所有已落盘分块。

### 5.2 `wire v1` 能力协商与可选控制帧

保持 `wire.Version == 1`，沿用 [0034](../decisions/proposed/0034-sync-transfer-progress-and-receipt-ack.md) 的 `wire.Hello.Caps` 机制定义混合传输可选能力：
- `CapRelayProfile = "relay_profile"`（Phase 1）：启用会话上的 `relay_profile` 路由与投递令牌交换；
- `CapRelayHandoff = "relay_handoff"`（Phase 2）：启用 `relay_handoff_offer`、`relay_handoff_ack` 与 `relay_chunk_data` 分块接力帧；
- `CapRelayChunkAck = "relay_chunk_ack"`（0040）：启用接收端单块校验落盘回执帧 `relay_chunk_ack`，为发送端提供 P2P 探测与接力进度实证。
- `CapRelayChunkProgress = "relay_chunk_progress"` requires both peers to negotiate `relay_handoff` and `relay_chunk_ack`. It enables the optional `progress` status of `relay_chunk_ack`.

对端未声明对应能力时，发送端与接收端均不得发出对应控制帧：未协商 `relay_handoff` 时保持纯 HTTP 或普通 P2P 平滑降级；已协商 `relay_handoff` 但未协商 `relay_chunk_ack` 时，发送端不得因 P2P 建连而主动中断健康运行中的 Relay 传输（仅可在 Relay 终态失败时走恢复路径）。`relay_profile`、`relay_handoff_offer`、`relay_handoff_ack` 与 `relay_chunk_ack` 均经 `internal/session` 的有界异步控制写队列发送，严禁在 `recvLoop` 内持锁阻塞写连接。

在已认证且已协商 `relay_handoff` 的 `builtin.tailcat` 会话上定义以下四类消息（其中第 4 类需同时协商 `relay_chunk_ack`）：

1. **发送端 → 接收端：`relay_handoff_offer`**
   ```json
   {
     "t": "relay_handoff_offer",
     "v": 1,
     "transfer_id": "<32-hex>",
     "envelope": { "...": "完整的外层签名信封（含 chunk_hashes 与 sig）" },
     "relay_uploaded_bitmap": "<base64url-bitset>"
   }
   ```
   位图按小端字节序、每字节 LSB 优先编码：`chunk i` 位于字节 `i/8` 的 bit `i%8`。

2. **接收端 → 发送端：`relay_handoff_ack`**
   ```json
   {
     "t": "relay_handoff_ack",
     "v": 1,
     "transfer_id": "<32-hex>",
     "accept": true,
     "reason": "",
     "have_bitmap": "<base64url-bitset>",
     "want_p2p_bitmap": "<base64url-bitset>"
   }
   ```
   - 接收端收到 `offer` 后，先按 §2.5 完整校验 `envelope` 签名、信任与策略，并查找/创建本机共享 `TransferAssembly(sender_id, transfer_id)`：
     - 若该 `(sender_id, transfer_id)` 已完成提交（命中去重）→ `accept=true`、`have_bitmap` 全 1、`want_p2p_bitmap` 全 0（发送端立即结束并释放中转）；
     - 若拒绝（配额不足、策略禁止、已撤销）→ `accept=false`、`reason` 为稳定码；
     - 若接受：
       - `have_bitmap` = 本机暂存中已通过 `chunk_hashes[i]` 校验并落盘的分块集合（反映探测/接力**之前**的状态）；
       - 对于 `¬have_bitmap` 的缺失块：
         - 未在 `relay_uploaded_bitmap` 中的块 **必须** 加入 `want_p2p_bitmap`；
         - 已在 `relay_uploaded_bitmap` 中且接收端尚未开始下载的块，接收端可选择一并加入 `want_p2p_bitmap`（避免公网下行中转）或保留由本机 HTTP 并发拉取。

3. **发送端 → 接收端：`relay_chunk_data`**
   - 先发长度前缀 JSON 控制帧：
     ```json
     {
       "t": "relay_chunk_data",
       "v": 1,
       "transfer_id": "<32-hex>",
       "index": 5,
       "size": 1048592
     }
     ```
   - 紧随其后在同一流上写出恰好 `size` 字节的加密分块 `C[5]`（与中转格式逐字节一致）。
   - 沿用现有 [30 秒单次正文 I/O 不活跃截止时间](sync-backend-contract.md#built-in-peer-session-body-lifetime)。

4. **接收端 → 发送端：`relay_chunk_ack`（需协商 `CapRelayChunkAck`）**
   ```json
   {
     "t": "relay_chunk_ack",
     "v": 1,
     "transfer_id": "<32-hex>",
     "index": 5,
     "status": "recorded",
     "have_bitmap": "<base64url-bitset>"
   }
   ```
   - `status` 为有限稳定枚举（不携带自由文本、文件名、路径或底层错误详情）：
     - `"recorded"`：本块**首次**经由 P2P 通道通过 `SHA256(C[index])` 与 AEAD 校验并成功写入 `TransferAssembly`（唯一可视为 P2P 探测有效送达的状态）；
     - `"duplicate"`：本块在本次 P2P 写入前已存在于 `have_bitmap`（如已被 Relay HTTP 先行送达落盘），本次 P2P 副本幂等忽略；
     - `"completed"`：该 `(sender_id, transfer_id)` 已完整提交或命中去重，无需继续推送；
     - `"discarded"`：接收端已主动放弃该接收（`DiscardReceive`）；
     - `"rejected"`：索引越界、大小/哈希/AEAD 校验失败、组装不存在或策略/撤销拒绝。
     - `"progress"` requires `CapRelayChunkProgress`. It reports a strictly increasing `bytes_received` ciphertext offset below the declared chunk size. It carries no `have_bitmap`. The receiver reports actual reads at most once per 200 ms for a chunk and may drop a report when a control or sender queue is occupied. The sender accepts it for the matching in-flight chunk on the authenticated session. It can renew only the P2P inactivity timer. It cannot confirm a chunk, satisfy an elective handoff probe, advance durable transfer progress, or confirm delivery.
   - `have_bitmap`（可选）：在 `status` 为 `"recorded"`、`"duplicate"` 或 `"completed"` 时携带，反映接收端处理完本块后的最新已落盘位图（编码规则同 `relay_handoff_ack`），供发送端实时估算剩余工作量与断线回落集合。
   - 发送时机：接收端在完成该分块的校验与落盘判定（或判定重复/拒绝）后，立即经有界异步控制写队列入队 `relay_chunk_ack`，不等待整笔传输提交或中转 HTTP 清理。

### 5.3 接收端共享组装器（`TransferAssembly`）与回落容错

- **单份资源记账**：同一个 `(sender_id, transfer_id)` 无论同时有多少块来自 HTTP、多少块来自 P2P，只占用**一份** `total_plaintext_bytes` 的接收预留与一个有界暂存目录（位于 `InboxDir/unic-recv` 下，受启动清理与 `MaxStoredBytes` 约束）。
- **逐块写入与校验**：每收到一块 `C[i]`（来自 HTTP 或 P2P），先校验 `SHA256(C[i]) == chunk_hashes[i]`，再用 `CEK` 解密，按块序落盘并置位 `have_bitmap[i]`；重复块幂等忽略。若该块经由已协商 `CapRelayChunkAck` 的 P2P 会话送达，按 §5.2 立即回报对应 `relay_chunk_ack`。
- **统一提交、先回执后清理（0040）**：当 `have_bitmap` 全部 `0..N-1` 置位后，按序解析 `PlaintextStream` 中的 `wire.Clip` 元数据与各个 `part`，校验 `clip.Snapshot.Hash`，再走既有 `admitReceive` → `received` 处理器 → 历史与 `Received` 原子发布 + 持久化跨后端去重记录。
  - After a successful receive commit through a P2P handoff with `clip_ack` negotiated, the receiver immediately queues `clip_ack{id: transfer_id, status: "received"}`. For a durable history commit, it then attempts the Relay `POST .../ack` with a bounded timeout.
  - Relay cleanup is independent of the receive result and the P2P receipt. If the consumption ACK fails, the receiver can repeat it on rediscovery using the durable history commit record. The Relay TTL remains the cleanup fallback.
  - 保留既有失败与放弃语义：仅在 Engine 提交成功后才发送 `clip_ack(received)`；接收失败绝不发送成功回执（沿用 `clip_ack(failed)` / `clip_ack(discarded)` 以及 `relay_stored` 与 `remote_received` 区分；回执仅确认 Engine 接收提交，系统剪贴板写入仍归宿主所有）。
- **P2P 中途断线反向回落**：若 `relay_chunk_data` 推送中途 P2P 连接中断，发送端依据对端已知 `have_bitmap`（来自 `relay_handoff_ack` 与 `relay_chunk_ack`）恢复通过 HTTP `PUT` 上传剩余未传分块；接收端继续接收 WebSocket 事件，并通过 `GET` 拉取缺失块，**已落盘的分块全部保留不丢失**。
- **P2P recovery when the receive slot is busy**. If the receiver returns `resource_exhausted` for a recovery handoff offer after a terminal Relay failure, the sender uses the existing bounded offer retry budget. The budget allows up to two retries. The retry delay is 500 milliseconds times the retry number.

### 5.4 P2P-to-Relay continuation

An authorized online target can start in the shared receive assembly. Both engines must enable Relay and negotiate `CapRelayHandoff`, `CapRelayChunkAck`, and `CapClipAck`. The sender requires a compatible peer Relay profile and excludes [small online delivery](#44-small-online-deliveries-with-releasable-relay-quota) payloads. It calculates the ciphertext size before opening the payload. An encrypted size above `effective_relay_max_bytes` uses ordinary streaming P2P. A receiver that declines the initial offer because its assembly slot is occupied or Relay is unavailable can still receive ordinary P2P.

The sender seals the existing plaintext header and all parts into one signed `Envelope`. It stages the ciphertext on disk within the shared Engine storage budget and reuses the exact envelope for the lifetime of the delivery. Engine allows up to four simultaneous online Relay send workers across small hedges and continuations. If it cannot reserve staging space, it can use ordinary streaming P2P. The following chunk layout applies only to P2P-first sends. Offline Relay-first keeps its existing single-chunk threshold.

| Plaintext size, including the clip header | Chunk size |
| --- | --- |
| Up to 256 KiB | One chunk of the plaintext size |
| Over 256 KiB through 2 MiB | 256 KiB |
| Over 2 MiB | 1 MiB |

The count is the ceiling of plaintext size divided by chunk size. An exact 1 MiB file has four full chunks and one tail because the plaintext also contains the clip header. A file slightly smaller than 1 MiB can fit in four chunks.

1. Send `relay_handoff_offer` with an all-zero `relay_uploaded_bitmap`. One writer frames chunks in order and keeps up to two unconfirmed chunks in flight. The sender applies authenticated cumulative verified bitmaps before scheduling further chunks. New verified chunks or negotiated in-flight byte progress renew the three-second inactivity timer. Only newly verified chunks renew the separate 30-second verification budget. An authenticated `clip_ack` confirms the delivery outcome.
2. Start at most one Relay attempt when the P2P transport fails, an offer or chunk makes no progress for three seconds, the verification budget expires, or sustained slow progress qualifies below. The P2P writer keeps filling its two-chunk window while its session can advance. Relay starts with missing chunks outside that window. Chunks already in the window become eligible for Relay after another inactivity interval or when the P2P window stops. An initial offer or progress stall starts a five-second cooldown for the session. Matching pongs, authenticated progress, and session replacement clear the cooldown. [Send-time liveness check](sync-backend-contract.md#peer-session-liveness-probes-and-link-inspection)
3. Submit the same envelope to the ordinary `POST /v1/relay/mailboxes/{mailbox_id}/transfers` endpoint. Relay can upload up to three chunks concurrently and checks the latest verified bitmap before starting each upload. Operations already in flight can overlap. The receiver deduplicates both sources in its shared assembly. Relay charges the full `total_ciphertext_bytes` at creation under the existing account and mailbox limits.
4. A verified receiver receipt ends remaining upload work and reports `remote_received` or `remote_discarded`. A delivery completed through P2P before the sender observes a successful Relay commit can report `p2p` and schedule bounded Relay cleanup after receipt publication. If the HTTP commit response races the peer receipt, the route reflects the sender's observations. A Relay-assisted result retains the route from the start of the Relay attempt. It reports `hybrid` if P2P already confirmed part of the delivery, or `relay` if it had not. Relay storage alone reports `relay_stored` after successful upload completion and at least one successful chunk commit. Relay rejection or timeout ends only that attempt. The active P2P window retains its verification and body I/O budgets. If it loses its session, bounded recovery can resume with the same envelope and a fresh verified bitmap.
5. When the sender has confirmed the complete chunk set and only the final receipt is missing, repeat the offer to query the result on a surviving or replacement session. The query sends no payload and starts no Relay transfer. The receiver checks the signed envelope and current authorization before replaying its recorded result. The existing deduplication transaction stores the envelope signature with the commit result, so a receiver restart can replay the receipt while the envelope and deduplication record remain valid.

**Sustained slow progress.** On authenticated receiver progress, compare consecutive intervals of at least one second and less than three seconds. Estimate P2P throughput from newly verified bytes plus changes in partial offsets. Only verified chunks count as delivered. Use the same Relay client's last successful storage PUT of at least 256 KiB within one minute. A failed PUT clears the sample. Do not create a probe upload. Keep the ordinary stall rules when no sample is available.

Require two consecutive intervals with at least two missing chunks, some work outside the active window and at least 2 MiB of remaining plaintext after partial progress. For each interval, estimate Relay time as remaining bytes divided by the sampled upload rate plus 50 ms. Start Relay only if both estimates are at least 25 percent shorter than the corresponding P2P estimates. Preserve the active window and apply the existing quota, receipt and cleanup rules.

An updated receiver makes no transfer-scoped Relay HTTP requests while an assembly has seen only P2P. The required capabilities predate this behavior. A compatible older receiver can still use its earlier polling and cleanup behavior. A verified Relay announcement, a matching chunk event, an offer with uploaded chunks, or a matching mailbox listing enables HTTP catch-up and Relay cleanup. An incomplete listing can advance a matching active assembly. It cannot create a new assembly. Within the active receiver process, recorded P2P chunks survive a network disconnect until the assembly completes, is cancelled by the receiver, or expires. Receiver restart and Relay reconfiguration clear uncommitted staging. A sparse `relay_stored` receipt confirms that Relay stored the missing chunks. An idle assembly can yield its slot to a waiting Relay transfer after five seconds if it has no P2P-recorded chunks. The envelope expiry bounds recorded staging when the sender disappears before a Relay announcement. A durable commit permits a consumption ACK. The receiver retains a temporary receipt's Relay copy for TTL cleanup.

---

## 6. 默认配置与资源硬边界

| 参数 | 默认值 | 硬上限 / 说明 |
|---|---|---|
| `sync.relay.enabled` | `false` (enabled automatically after Cloud sign-in unless `--no-relay`, or when configuring manual/self-hosted relay) | Zero relay network requests or staging overhead when false |
| `sync.relay.url` | `""` (official `https://relay.uniclipboard.app` or Cloud-advertised HTTPS origin) | Official mode when empty (UI hides access-key controls; Engine receives a runtime view of the Cloud session. The session stores its trusted HTTPS origins and origin-bound credentials in `cloud-session.json`. The URL configuration stays in `config.toml`); custom `sync.relay.url` or `UNIC_RELAY_URL` selects a static explicit target |
| `sync.relay.access_key` | `""` | Optional manual Cloud API key (`uc_ak_...`) or self-hosted `X-Unic-Relay-Key` (or `UNIC_RELAY_ACCESS_KEY`); only sent to an explicit `sync.relay.url` / `UNIC_RELAY_URL` origin or the fixed default `https://relay.uniclipboard.app` when empty (never sent to expired/non-default Cloud-advertised origins), cleared on origin change when omitted in `Replace`, and never serialized in logs/status DTOs |
| `sync.relay.max_bytes` | `25 MiB` | At most `100 MiB` of ciphertext per transfer, including the encrypted clip header and chunk authentication tags. Files also obey `sync.cross_network_file_max_bytes`. |
| `SINGLE_CHUNK_THRESHOLD` | `2 MiB` | ≤ 2 MiB 走 1-RTT 单块上传 |
| `DEFAULT_CHUNK_SIZE` | `1 MiB` | 允许范围 `256 KiB .. 4 MiB` |
| `MAX_CHUNKS` | `4096` | 超过拒绝 |
| `RELAY_OBJECT_TTL` | `10 min` | Starts at envelope creation. Fetch attempts never extend it. A consumption ACK deletes the transfer early. See the self-hosted retention rules above. |
| `RELAY_UPLOAD_CONCURRENCY` | `3` | 单笔大传输并发上传分块数 |
| `HANDOFF_MIN_REMAINING_BYTES` | `2 MiB` | 低于此门槛不触发中途接力，直接 HTTP 收尾 |
| `HANDOFF_PROBE_TIMEOUT` | `3s` | 0040 主动接力单块探测截止时间；每笔 `(transfer_id, peer_id)` 最多 1 次探测、重复开销上限 1 块 |
| `P2P_CHUNK_STALL_TIMEOUT` | `3s` | P2P inactivity budget. New verified chunks or authenticated in-flight byte progress renew it. |
| P2P chunk verification budget | `30s` | Only newly verified chunks renew this budget. |
| P2P chunk window | `2` | Maximum unconfirmed chunks during continuation |
| P2P stall cooldown | `5s` | Applies to the session that reached an offer or chunk progress timeout |
| Active receive assembly slots | `1` per Engine | An occupied slot can reject a fresh handoff offer with `resource_exhausted`. See [receive buffering](#45-relay-receive-buffer-and-consumption). |
| `ASSEMBLY_IDLE_TTL` | `10 min` | 超过过期时间或空闲超时立即回收暂存文件与配额 |
| `INLINE_MAX_CIPHERTEXT_BYTES` | `64 KiB` (`65536`, fixed) | Fixed hard cap for online single-chunk `text/*` inline ciphertext (`EncodeSingleFrame`), advertised via `X-Unic-Relay-Inline-Max-Bytes: 65536` |
| `MAILBOX_INLINE_BUDGET_BYTES` | `1 MiB` (`1048576`, fixed) | Fixed per-mailbox total `inline_chunks` budget; excess downgrades to `presigned` in the same RTT |

---

## 7. 验收测试矩阵（实现前置门控）

1. **密码学向量验收**：跨实现逐字节复现 `Ed25519→X25519`、`wrapped_cek`、分块 AEAD 加密/解密、外层信封签名、信箱 ID 与 Owner Auth 请求签名；篡改任意字段/块号/顺位/来源/目标/源域名均验证失败。
2. **零额外开销验收**：`sync.relay.enabled=false` 时运行既有 P2P 套件，验证零 HTTP 中转请求与零额外暂存占用。
3. **Healthy online P2P.** Send text, an image and a file over connected peers. Verify zero Relay transfer requests when P2P confirms delivery before hedge launch. Verify that ineligible sends use ordinary P2P.
4. **0 等待回退验收（Phase 1）**：断开/阻断 P2P 通道，发送端提交小文本（单块 1-RTT）与 8 MiB 文件（多分块），验证立即开始 HTTPS 上传、接收端实时收到并提交历史、中转服务端收不到明文与文件名、消费后分块即被删除。
5. **安全与撤销验收**：未授信设备、已 `UnpairDevice` 设备、暂停同步关联、过期信封、重放信封、错误 `delivery_token` 与 SSRF 内网 `relay_origin` 全部被拒绝。
6. **Level 3 中途结算与续传验收（Phase 2）**：限速 HTTP 上传 10 MiB 文件，上传至约 30% 时恢复 P2P 连接（已协商 `relay_handoff` 与 `clip_ack`），断言触发 `relay_handoff_offer`/`ack`、已传分块不重传、剩余分块经 P2P 补齐、接收端单次入库且文件 SHA-256 逐字节一致、中转临时分块被清理、发送端经 `clip_ack` 升级至 `ReceiptStage="remote_received"` 且 `TransportRoute="hybrid"`。
7. **P2P 接力中途断线反向回落与接收放弃验收（Phase 2）**：(a) 在 P2P 续传进行到 70% 时主动切断 P2P 连接，验证剩余 30% 自动回落 HTTP 补齐并完整提交，无重复记录、无暂存泄漏；(b) 在纯中转拉取及 P2P 接力中途分别调用 `DiscardReceive`，验证暂存与配额即时释放、中转分块被清理，且接力场景发送端收到 `discarded` 及时停传并落入 `TargetDiscarded`（`ReceiptStage="remote_discarded"`）。
8. **Cloud API Key scopes, managed credential lifecycle, and UI/persistence isolation**: Verify fail-closed `scopes` enforcement on `/api/relay/v2/keys/verify` (`NULL`/`""`/`[]`/malformed/insufficient scopes, expiry, and family revocation), 5-minute overlap rotation under cross-process `cloud-session.lock`, non-blocking `Options.RelayAuth` send-time admission and `401` single-retry guard, origin-switch credential clearing (`localconfig.Manager.Replace` and mobile target-bound `mobile-relay-secret` startup recovery from preset states), and sanitized `env_access_key_set` projection. Keep Cloud web UI/route checks (`/account/api-keys` and `/account/devices`) separate from native client key-control visibility checks (hidden access-key controls in official mode vs visible key entry in self-hosted mode across Desktop software views and Android/iOS simulators). After the production D1 migration and Worker deployment, two isolated CLI profiles on one Mac completed browser authorization and exchanged 51 bytes through the official Relay with matching SHA-256 digests. In one logout run, the Relay accepted the revoked credential at 52.632 seconds and first rejected it at 58.009 seconds after logout completed. The other profile remained authorized. Mobile browser-to-native PKCE redirects, live mid-write `SIGKILL` crash injection, signed iOS App Group handoff, Android background renewal, and physical-device sync remain outside local verification (`NOT_RUN`).
9. **P2P 接管前探测验证与先回执后清理验收（0040）**：
   - 使用相同字节样本覆盖五类接力场景：(a) 快速 P2P（探测返回 `relay_chunk_ack{status:"recorded"}` 且预计更快 → 切换剩余分块）；(b) 慢速或停滞 P2P（探测超时或预计更慢 → 保持 Relay 完成）；(c) Relay 率先送达探测块（返回 `duplicate` → 放弃探测保持 Relay）；(d) 对端未协商 `CapRelayChunkAck`（不中断 Relay 主动切换）；(e) Relay 终态失败恢复与 P2P 切换后断线反向回落至已验证 `have_bitmap`。均需断言单条历史记录、原始字节哈希一致且探测重复开销不超过 1 块。
   - 在接收提交后人为挂起 Relay `POST .../ack` 响应，验证发送端在 HTTP 响应释放前即收到 `clip_ack(received)`；重复验证清理超时与接收失败场景，断言接收失败绝不发出成功回执。
10. **Official Relay local admission, zero `uc-cloud` transfer-chain calls, handoff/rollback, and async settlement**:
   - **Verified in isolated local dual-Worker acceptance (`Gate 3 r4 PASS`)**: zero `uc-cloud` foreground transfer-chain calls across a `70,249 ms` Cloud outage + cold start and a simulated 31-minute clock advance (`1,860,000 ms`, zero 30-min cutoff / data-plane Cloud fallback); atomic shared-balance enforcement; authoritative UTC billing-month assignment to the first deducting authority and `reservation_id` UUID replay preserving the original billed `month_start_ms` across UTC rollovers and lost replies (`V-R1`–`V-R4`); strict `"relay"`-only scope enforcement with mixed `NULL`-scope projection handling (`V13`); replay deduplication across `ACK`/`DELETE` (`V14`); aged-month settlement idempotency across cleanup retention (`V12`); failed manual key issuance slot preservation (`V15`); forward cutover (`V10`, `140/140`), same-month rollback and reactivation (`V11`, `175/175`), pause-state `503` + `Retry-After: 5` on new creates/issuances with uninterrupted in-flight transfers (`V10a`), crash recovery preserving single-writer invariants (`V11a`), and non-official zero-touch of `AUTHORITY_DO` (`V2/V16`).
   - **`NOT_RUN` (pending production cutover & physical-device validation)**: production Cloudflare bidirectional Service Bindings and external scheduler wiring, production cutover switches, live COS/R2 direct upload/fallback latency, and physical iOS `Unic 测试` → development desktop history send (`M1`–`M8`) against the pre-cutover `537 ms` `create_wall_ms` / `518 ms` Cloud quota RPC baseline. Full evidence, simulation boundaries, and prior-round failure records are tracked in [the local-admission acceptance receipt](../exec/0036-relay-local-admission-acceptance.md).
11. **Online short-text E2EE inline fast path (acceptance scope)**:
    - Online `inline=1` receiver: short text (including with 16 KiB `source_application` icon) completes with 0 S3 `PUT`/`GET`/`DELETE` calls, metadata-only `events` table, `inline_chunks` deleted on `ACK`/`DELETE`/TTL, and `ReceiptStage="relay_stored"` + `TransportRoute="relay"`.
    - Disconnected catch-up after inline commit: `GET /transfers` (`available_bitmap` only) + `GET /chunks/0` (`Accept: application/octet-stream`) completes with 0 S3 calls; non-octet-stream `GET /chunks/0` returns `406` without lazy S3 write.
    - Reference-server downgrade tests (the Worker also supports offline Inline and negotiated Direct as specified above): P2P completion before hedge launch makes no Relay transfer request; `image/*`, `PartFile`, `> 64 KiB` text, offline receiver, legacy `?inline=1`-absent subscriber, WebSocket disconnect before commit, `> 1 MiB` mailbox budget, and legacy server (`400 invalid_json` or `415` without `X-Unic-Relay-Inline-Max-Bytes`) all fall back to `presigned` without double-charging quota; corrupted/length-mismatched/multi-chunk inline frames are rejected (`400`/`413`) before quota deduction; debug logs contain zero plaintext, ciphertext, tokens, or mailbox IDs.

12. **Small online deliveries with releasable quota.** Verify eligible text and PNG with two Engine processes and the isolated Worker ledger. Cover a P2P body stall, unique receiver commit, release before Relay commit, retained usage after Relay commit, delayed create, missing capability, and insufficient quota. Keep the sender receipt and quota cleanup results independent.

13. **Relay receive buffer and durable consumption**.
    - Hold Engine startup until the receiver downloads a pending payload. Verify that it sends no consumption ACK during startup. Release startup and verify one history commit before the ACK.
    - Keep the WebSocket connected after a failed first mailbox query. Verify that the receiver retries and consumes the pending transfer. Publish another payload after a successful initial query but before the WebSocket subscription becomes active. Verify that the query triggered by the successful connection finds that payload.
    - Request a manual refresh while the WebSocket is healthy and verify a mailbox query without a new subscription. Repeat during WebSocket reconnect backoff and verify that the next subscription attempt starts without waiting for that backoff to expire.
    - Queue two complete uploads and hold the first download. Verify that no second download starts before the slot releases. Hold the first consumption ACK after its history commit. Verify that the second can complete while that ACK is pending.
    - Return an incomplete upload and a complete upload in one mailbox query. Verify that the complete upload can use the slot. Then stall a live ordinary HTTP assembly with another transfer waiting. Verify that the receiver yields the slot after the idle interval, keeps the stalled transfer unacknowledged, and picks it up after its upload completes.
    - Reject a P2P recovery offer with `resource_exhausted`. Verify that the sender retries within the bounded offer budget and completes if the slot becomes available within that budget.
    - Interrupt the receiver before local commit and verify that the Relay copy remains. Force a history write failure and verify that the receiver sends no consumption ACK. Drop the consumption ACK after commit, then restart the receiver and verify that the repeated ACK leaves one history item. Verify that a `persist=false` receipt leaves its mailbox entry for TTL cleanup.

14. **P2P-to-Relay continuation for medium and large payloads (0042 Phase 2)**.
    - Healthy online P2P for both a 1 MiB file (`256 KiB` chunks) and a multi-megabyte file (`1 MiB` chunks): verify zero Relay HTTP requests (`POST /transfers`, `ListTransfers`, `POST /ack`, `DELETE`) on both sender and receiver, `TransportRoute="p2p"`, and exact SHA-256 match.
    - Stall or disconnect after verified `relay_chunk_ack{recorded}` chunks land. Verify Relay uploads only the unconfirmed chunks with up to two overlapping chunks. Verify that the receiver preserves recorded chunks, commits one matching history item, cleans up Relay with `POST /ack`, and reports `TransportRoute="hybrid"`.
    - Pace P2P below 256 KiB/s while each confirmation advances within three seconds. Verify P2P completes without Relay. Delay the first confirmation and verify that the second chunk starts before it. Drop the first confirmation and verify that a subsequent cumulative bitmap recovers it.
    - Pre-chunk-0 stall/disconnect (`TransportRoute="relay"`), lost final `clip_ack` after all chunks confirmed (result query without Relay upload), unavailable/quota-exhausted Relay falling back to P2P recovery within the deadline, over-limit files (`> effective_relay_max_bytes`) remaining on ordinary streaming P2P, and a receiver WebSocket blip during partial Relay continuation recovered via `pollPending` merge into the active `TransferAssembly`.
