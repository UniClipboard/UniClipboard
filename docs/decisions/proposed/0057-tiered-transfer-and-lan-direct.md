# 0057 · 内容分级传输、局域网大文件直传与存储/大小配置重整

- 状态：已采纳，待实现
- 日期：2026-12-09
- 相关决策：取代 [0055](0055-large-file-sync.md) 在 `tailcat` 跨网路径放开 4 GiB 单文件上限的做法；收拢 [0016](0016-sync-and-file-settings.md) 与 [0017](0017-history-auto-cleanup.md) 之间的分散存储配额。

## 1. 背景与痛点

当前传输与配置体系在大文件与局域网场景下存在四个核心问题：

1. **局域网仍可能误退化到 DERP 中继**：即使双端位于同一局域网，`builtin.tailcat` P2P 仍可能因 NAT/UDP 策略、双栈抖动或 Disco 探测超时回退到 DERP 中继，导致吞吐骤降并增加中继负担。
2. **Cloud Relay 不适合大文件中转**：`hybrid-relay` 面向跨网/离线低延迟同步设计，承载大文件会带来高昂的流量/存储成本与延迟问题。
3. **局域网缺少稳定的大文件直传能力**：局域网内用户期望不限文件大小、不限文件数量的高速直连传输，且需要具备并行下载与断点续传能力，避免 Wi-Fi 抖动或移动端切后台后从零重传。
4. **大小与存储配置碎片化且互相冲突**：
   - 现有 `limits.max_file_bytes`（默认 `1 GiB`）、`limits.max_total_bytes`（默认 `4 GiB`）、`plugins.instances."builtin.tailcat".sync.auto_file_max_bytes`（默认 `0`）、`sync.relay.max_bytes`（默认 `25 MiB`，硬上限 `4 GiB`）、`history.max_bytes`（默认 `4 GiB`）、`file_cache.max_bytes`（默认 `500 MiB`）六个设置分散在五个配置段。
   - 例如：默认单文件传输上限为 `1 GiB`，而默认接收缓存配额 `file_cache.max_bytes` 仅 `500 MiB`，导致未修改自定义接收目录时，默认设置本身就会拒收 500 MiB 以上文件。

---

## 2. 核心决策

### 2.1 三级内容传输路由（Tiered Transfer Policy）

| 层级 | 适用场景与内容 | 传输通道 | 大小与数量边界 | 触发方式 |
|---|---|---|---|---|
| **Tier 1 · 常规跨网同步** | 文本、图片、小文件（及小型目录） | `builtin.tailcat` P2P + `hybrid-relay` | 单次文件同步默认上限 **`100 MiB`**（硬上限 `100 MiB`）；Cloud Relay 默认 `25 MiB`（硬上限 `≤ 100 MiB`） | 自动同步 + 显式发送 |
| **Tier 2 · 跨网大文件护栏** | 超过跨网文件上限（`> 100 MiB`）的任意文件/目录 | **禁止走 DERP 与 Cloud Relay** | 仅保留本地复制与本地历史；跨网不可达时直接拒传并返回明确原因码 | 自动同步一律拦截；显式发送须局域网直连可达 |
| **Tier 3 · 局域网大文件直传** | 处于同一局域网且直连可达的文件/目录 | **独立 LAN Direct Pull 数据面**（纯 LAN TCP + TLS 1.3 mTLS） | **不限单文件大小、不限总大小、不限文件数量** | 仅限显式发送；已信任对端静默自动拉取 |

#### 自动复制大文件的拦截与审计语义
- 本地复制超过跨网文件上限（默认 `100 MiB`）的文件或目录时：
  - 正常写入本机剪贴板历史（按外部路径引用，不复制原文件）。
  - **自动同步直接拦截，绝不自动发起发送**（无论对端是否在局域网，防止误复制大型目录瞬间写满对端磁盘）。
  - 在本地审计日志（[0047](0047-clipboard-lifecycle-audit-log.md)）中记录明确的脱敏拒绝原因码（如 `large_file_auto_sync_blocked`），不记录文件名、路径或对端地址，方便用户在审计页排查为何未自动同步。
- 用户可在历史记录、Quick Panel、CLI 或分享入口对该条目发起**显式发送**，触发 Tier 3 局域网大文件直传。

---

### 2.2 局域网大文件直传协议规范（LAN Direct Pull v1）

#### 1. 能力协商（Wire v1 兼容）
- 保持 `wire.Version = 1`，在 `wire.Hello.Caps` 新增能力 `CapLanDirect = "lan_direct_v1"`。
- 当显式发送内容超过跨网文件上限、且目标对端未声明 `lan_direct_v1` 时，直接返回 `unsupported`（带升级提示），不回退 DERP 也不降级强传。

#### 2. 控制面信令（复用已认证 `tailcat` 会话）
不另建第二套设备信任体系，不依赖易被企业/公共 Wi-Fi 拦截的 mDNS / UDP 多播；所有控制帧均为 `v: 1`、严格遵守 `wire.MaxControl = 1 MiB` 与秘密零泄露约束（IP、端口、证书指纹、Token 严禁写入日志、事件、审计、状态 DTO 或错误文本）：

1. **`lan_offer`（发送端 → 接收端）**：
   ```json
   {
     "t": "lan_offer",
     "v": 1,
     "transfer_id": "<random-id>",
     "root_name": "project-backup",
     "is_dir": true,
     "file_count": 12480,
     "total_bytes": 18253611008,
     "chunk_size": 4194304,
     "small_file_threshold": 4194304,
     "sender_addrs": ["192.168.1.20:54321", "[fd00::20]:54321"],
     "sender_cert_fp": "<base64url-sha256-of-ephemeral-cert>",
     "session_token": "<base64url-32B-random>",
     "expires_at_ms": 1765260000000
   }
   ```
   - `sender_addrs` 仅收集本机局域网非 loopback、非 link-local 的私网 IPv4 / IPv6 ULA 监听地址。
   - 控制帧只携带摘要，不塞全量文件列表，避免突破 1 MiB 控制帧限制。

2. **`lan_accept`（接收端 → 发送端）**：
   ```json
   {
     "t": "lan_accept",
     "v": 1,
     "transfer_id": "<same>",
     "accept": true,
     "reason": "",
     "receiver_addrs": ["192.168.1.35:55102"],
     "receiver_cert_fp": "<base64url-sha256-of-ephemeral-cert>"
   }
   ```
   - **静默自动拉取**：接收端校验设备信任状态、全局/设备级文件同步开关与目标分区剩余空间（至少保留 `1 GiB` 安全余量）全部通过后，**直接静默返回 `accept: true` 并开始拉取**，不弹窗阻断用户；传输进度在 UI/通知中实时可见且允许随时取消。
   - 拒绝时 `accept: false`，`reason` 仅允许有限枚举码：`sync_disabled`、`files_disabled`、`disk_full`、`busy`、`rejected`、`unsupported`。

3. **`lan_dial_fallback`（接收端 → 发送端）**：
   ```json
   {
     "t": "lan_dial_fallback",
     "v": 1,
     "transfer_id": "<same>"
   }
   ```
   - 接收端并发试探 `sender_addrs`（Happy Eyeballs，超时 `1.5s`）全部失败后发送此帧，触发发送端反向试探 `receiver_addrs`（超时 `1.5s`），避免双端同时抢连竞态。

4. **`lan_complete` / `lan_cancel`（双向终态同步）**：
   - `lan_complete`（接收端 → 发送端）：所有文件校验落盘并原子 `rename` 后发出，驱动发送端精准更新最终回执：
     `{"t": "lan_complete", "v": 1, "transfer_id": "<same>", "status": "received"}`
   - `lan_cancel`（双向）：任一方取消或失败时发出：
     `{"t": "lan_cancel", "v": 1, "transfer_id": "<same>", "reason": "user_cancelled|source_changed|lan_unreachable|disk_full"}`

#### 3. 数据面传输层：HTTP/2 over TLS 1.3（支持连接反转，零新依赖）
复用仓库已有的 Go 标准库与 `golang.org/x/net/http2`、`github.com/zeebo/blake3`，不引入新的第三方网络库：

- **传输安全**：强制 TLS 1.3 双向证书指纹钉扎（mTLS，校验对端临时证书 SHA-256 与控制面协商的 `*_cert_fp` 一致）+ 每个 HTTP 请求携带 `Authorization: Bearer <session_token>`（常量时间比较）。数据面只走纯局域网 TCP，绝不回退 DERP。
- **正向连接（接收端连发送端）**：发送端起临时 `http2.Server`，接收端建立 **4 条独立 TCP/TLS 连接**（多 TCP 连接避免 Wi-Fi 轻微丢包时的单连接队头阻塞）。
- **反向连接（发送端连接收端，穿透单向防火墙）**：收到 `lan_dial_fallback` 后，发送端向 `receiver_addrs` 建立 4 条反向 TLS 1.3 TCP 连接；每条连接握手后先发送极简绑定头（`magic + transfer_id + session_token`），随后**角色就地反转**：
  - 接收端通过 `http2.Transport.NewClientConn(tlsConn)` 将连接接管为 HTTP/2 Client；
  - 发送端通过 `http2.Server.ServeConn(tlsConn, ...)` 充当 HTTP/2 Server。
  - 正向与反向共享 **100% 同一套 HTTP/2 Handler 与 Pull 客户端逻辑**。
- **双向均失败**：返回 `lan_unreachable` 并终止传输。

#### 4. 数据面 3 个极简端点（混合拉取 + 单遍流式哈希）
默认参数：`chunk_size = 4 MiB`，`small_file_threshold = 4 MiB`，大文件单文件并发 `4` 路，全局并发连接池上限 `4–6`，单流固定缓冲 `512 KiB`（有界背压，峰值内存稳定在 `~16 MiB` 以内）。

1. **`GET /v1/transfers/{id}/manifest?cursor=<n>&limit=1000`**
   - 分页返回文件清单：`{file_id, rel_path, size, mode, mtime_ns, is_dir}`（路径与符号链接安全校验遵循现有目录契约，禁止 `..`、绝对路径与根目录逃逸）。
   - 接收端按页校验并创建目标目录骨架。

2. **`GET /v1/transfers/{id}/files/{file_id}/chunks/{chunk_index}`（大文件 `> 4 MiB` 并行拉取）**
   - 第 `k` 块固定对应字节区间 `[k * chunk_size, min((k+1) * chunk_size, size))`。
   - **单遍流式哈希**：发送端按 `512 KiB` 缓冲边读边写响应体，同时喂给 `blake3.New()`，写完该块后通过 **HTTP/2 Trailer `X-Chunk-Blake3: <hex>`** 返回摘要（零二次读盘）。
   - 发送端每次读块前/后核对源文件 `(size, mtime_ns)`，若发生变化返回 `409 Conflict`（`X-Unic-Error: source_changed`）。
   - 接收端通过 `WriteAt`（`pwrite`）写入 `.unicpart` 对应偏移并校验 `X-Chunk-Blake3`；单块校验失败仅重拉该块，不重传整文件。

3. **`POST /v1/transfers/{id}/batch`（小文件 `≤ 4 MiB` 流式打包拉取）**
   - 请求体：`{"file_ids": [101, ..., 356]}`（单批上限 `256` 个文件或总大小 `≤ 16 MiB`）。
   - 响应体：`application/octet-stream` 连续二进制帧流，每个文件格式为：
     `[4B uint32 file_id][1B status][8B uint64 size][size bytes 原始数据][32B BLAKE3 摘要]`
     （`status=0` 表示正常，`status=1` 表示 `source_changed`；摘要置尾保证发送端单遍读盘，**不在磁盘生成临时 zip/tar 包**）。
   - 接收端顺序流式解包直写目标路径并校验 32 字节 BLAKE3，断连后仅从未完成的 `file_id` 续传。

#### 5. 断点续传与跨会话自动命中
- **目录整洁与原子落盘**：
  - 用户接收目录（`inbox`）中仅存在未完成的 `<filename>.unicpart`，不放置任何 `.meta`/`.bitmap` 杂项文件；全部块校验通过后原子 `rename` 为最终文件名（重名按 `name (1).ext` 自动避让）。
  - 断点状态保存在应用私有目录 `<DataDir>/lan-resume/<transfer_id>.json`，记录 `peer_id`、`transfer_id`、各文件 `(rel_path, size, mtime_ns, temp_path, chunk_size, completed_bitmap)`、已完成小文件 ID 集合与过期时间（默认 **7 天**，到期自动清理残留 `.unicpart` 与状态文件）。
- **两级续传命中机制**：
  1. **同会话重试**：断连重连或用户点击「重试」时复用同一 `transfer_id`，直接按 bitmap 跳过已完成块/小文件。
  2. **跨会话自动命中**：用户**重新手动发送同一个文件**（新 `transfer_id`）时，接收端基于 **`(peer_id, rel_path/file_name, size, mtime_ns)`** 检索本地未过期 `.unicpart` 记录；命中后，**先抽样复核一个已完成块（如第 0 块）的 BLAKE3 摘要**与新发送端一致，校验通过即无缝接管旧 `.unicpart` 与 bitmap 继续续传（若摘要不一致则视为不同文件，丢弃旧命中并从头拉取，绝不拼出损坏文件）。
- **移动端适配**：
  - Android 发送大文件通过 `ContentResolver` 获取文件描述符（FD）直接分块 `pread`，避免向应用缓存目录整文件拷贝。
  - 移动端切后台被系统挂起断连后，回到前台重连即可基于上述机制自动续传。

---

### 2.3 大小与存储配置重整（新结构 + 旧键兼容）

推出清晰、正交的新配置结构，并在解析阶段保留对已发版旧键的自动映射与弃用提示：

#### 新配置结构（TOML）
```toml
[sync]
enabled = true
automatic = true
on_restore = false
files = true
# 跨网/DERP 路径单次文件同步上限（默认 100MiB，硬上限 100MiB，0 表示禁止跨网同步文件）
cross_network_file_max_bytes = "100MiB"

[sync.lan_direct]
# 局域网显式大文件直传（不限单文件大小、总大小与文件数量）
enabled = true

[sync.relay]
enabled = false
# Cloud Relay 单次中转上限（默认 25MiB，硬上限收紧至 <= 100MiB）
max_bytes = "25MiB"

[storage]
# 统一应用存储上限（合并原 history.max_bytes 与 file_cache.max_bytes，默认 4GiB，上限 8GiB，走 0017 统一自动清理）
max_bytes = "4GiB"
# 接收文件保存目录（留空则默认解析为系统下载目录下 Unic，如 ~/Downloads/Unic；
# 归用户所有，完全独立于 storage.max_bytes，永不被应用自动清理）
inbox = ""
```

*注：Engine 内部协议安全边界（如单条文本/富文本 `64 MiB`、原始图片 `128 MiB`）保持为引擎内置护栏，不再作为用户级「内容总大小上限」暴露。*

#### 已发版旧配置键的兼容与弃用映射规则
- 在配置解析层保留对以下旧键的读取，若新键未显式设置则自动映射并输出结构化弃用告警（用户保存新配置时按新结构规范化写回）：
  - `limits.max_file_bytes` / `limits.max_total_bytes` / `plugins.instances."builtin.tailcat".sync.auto_file_max_bytes` → 取有效较小值并钳制到 `0..100 MiB` 映射至 `sync.cross_network_file_max_bytes`（旧值 `0` 或超过 `100 MiB` 时收敛为 `100 MiB` 并提示大文件已切换至局域网直传）。
  - `history.max_bytes` 与 `file_cache.max_bytes` → 合并映射至 `storage.max_bytes`（优先采用显式配置的 `history.max_bytes`，确保不低于合理下限）。
  - 根级 `inbox` → 映射至 `storage.inbox`。
  - `sync.relay.max_bytes` 若旧值 `> 100 MiB` → 钳制为 `100 MiB` 并提示已收紧。

---

## 3. 备选方案与取舍说明

1. **为什么不直接采用 LocalSend v2 的单次 `POST /upload` 推流？**
   - LocalSend v2 基于无状态单次 HTTP POST，断连/超时即从 0% 重传，且逐文件请求在海量小文件场景握手开销大。采用 HTTP/2 Pull + 大文件 4 MiB 分片 + 小文件流式 Batch，同时解决断点续传、带宽打满与海量小文件效率问题。
2. **为什么选 HTTP/2 over TLS 1.3 而不是 Yamux + 自定义二进制协议？**
   - Go 标准库与 `golang.org/x/net/http2` 已在 `go.mod` 中，无需新依赖；`http2.Transport.NewClientConn` 与 `http2.Server.ServeConn` 原生支持在任意已建立的 `tls.Conn` 上就地反转 C/S 角色，且 HTTP/2 Trailer 天然支持单遍流式块哈希。
3. **为什么跨会话命中续传必须抽样复核块哈希？**
   - 仅凭 `(peer_id, file_name, size, mtime)` 存在极小概率碰撞（例如文件被同秒覆盖且长度不变）；复核第 0 块的 BLAKE3 摘要成本极低，却能彻底杜绝拼出损坏文件。
4. **为什么自动复制大文件不走局域网自动拉取，但显式发送允许静默拉取？**
   - 自动复制容易误触大目录/素材导致无意识刷爆对端磁盘，因此自动同步必须拦截并留审计原因；而显式发送是用户明确意图，面向已信任设备直接静默拉取可保持无感流畅体验。

---

## 4. 影响面与分阶段实施方向（规划索引）

实施进度将在 `docs/exec/` 独立跟踪，建议分三阶段推进：

- **Phase 1 · 配置模型重整与跨网护栏**：落地 `storage.max_bytes` / `storage.inbox` / `sync.cross_network_file_max_bytes` 与旧键弃用映射、收紧 `tailcat` 跨网与 Cloud Relay 上限至 `100 MiB`、新增自动大文件拦截审计原因码（`large_file_auto_sync_blocked`）、重构桌面/移动端设置页。
- **Phase 2 · LAN Direct 核心传输引擎**：实现 `CapLanDirect` 与 4 条控制面帧、双向试探 + HTTP/2 连接反转 TLS 1.3 数据面、3 个数据面端点（分页 Manifest / 4 MiB 并行 Chunk + BLAKE3 Trailer / 小文件流式 Batch）与同会话/跨会话 `.unicpart` 断点续传引擎。
- **Phase 3 · 各端接入与真机验收**：接入 Desktop / CLI / Expo 移动端显式大文件发送与静默接收进度/取消 UI，Android SAF `FD` 零拷贝分块读取，完成跨 OS 局域网与单向防火墙真机验收。
