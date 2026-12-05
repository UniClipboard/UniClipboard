# 0049 · 面向外部程序的最小暴露面 HTTP + SSE 剪贴板接口

- 状态：已归档（2026-12-05）
- 落地：[Headless architecture](../../architecture/headless.md#external-clipboard-api), [Desktop runtime](../../architecture/desktop-runtime.md), [Local service contract](../../contracts/local-service-contract.md#external-clipboard-api)
- 日期：2026-12-05
- 目标架构页：[headless](../../architecture/headless.md)
- 目标契约：[local-service-contract](../../contracts/local-service-contract.md)
- 相关契约：[plugin-contract](../../contracts/plugin-contract.md)、[engine-contract](../../contracts/engine-contract.md)、[observability-contract](../../contracts/observability-contract.md)

The Desktop exposes a separate External API settings page. The listener
applies configuration changes immediately. An enabled listener clears
interrupted upload staging when it starts.

## 背景

外部本机程序（脚本、编辑器、自动化工具、AI Agent、容器或受限进程）需要以标准 HTTP 协议读写剪贴板并实时感知变更。

现有 `unicd` 本地控制面（`/v1/*`）运行在 owner-only Unix socket（Windows `AF_UNIX`）上，暴露设备配对、配置修改、插件管理、审计日志与服务启停等完整同用户控制权限，且[本地服务契约](../../contracts/local-service-contract.md)明确禁止将控制面与生命周期接口暴露到 TCP。因此不能直接将内部 `/v1/*` 暴露为 TCP HTTP 服务，需要一套独立隔离、最小暴露面、同时覆盖桌面与无头（headless）场景的外部 HTTP + SSE 接口。

## 决策

在 `unicd` 宿主侧新增可选内置模块（如 `app/service/internal/extapi`），通过独立 `http.ServeMux` 与独立回环 TCP 监听器提供 `/ext/v1/*` 接口，默认关闭（opt-in）。

### 1. 宿主内置模块而非 Engine 插件

将外部 HTTP + SSE 接口作为 `unicd` 宿主侧可选内置模块，而非 Engine 插件（含 builtin 插件）：

- **职责与契约边界**：依据[插件契约](../../contracts/plugin-contract.md)，Engine 插件仅限 `processor`、`observer`、`action` 与 `sync_backend` 四类能力，刻意不向插件暴露 OS 剪贴板读写、Engine 再入提交、历史/Received 内容流以及 `unicd` 生命周期模式（`standalone`/`desktop`/`cli-temporary`）。
- **宿主编排需求**：外部接口需要同时协调本机剪贴板 adapter、无头提交/接收（`Submit`/`Received`）及服务代际模式（禁止 `cli-temporary` 监听），这些均属于 `unicd` 宿主层职责，与 `app/service/internal/server` 同层。
- **零开销约束**：`external_api.enabled = false`（默认）时不分配端口、不启动监听、不订阅事件，对普通路径零 I/O、零内存、零网络开销。

### 2. 安全与最小暴露面边界

1. **路由与监听物理隔离**：使用独立 `/ext/v1/*` 前缀与独立 `http.ServeMux`，不挂载任何控制面、配置、配对、历史列表/搜索、插件、Action 或服务启停路由。
2. **仅限回环监听**：默认 `127.0.0.1:17420`；配置校验拒绝非 loopback 地址（禁止 `0.0.0.0` / `::`）。
3. **防跨站与 DNS Rebinding**：
   - 严格校验 `Host` 仅允许 `127.0.0.1:<port>`、`localhost:<port>`、`[::1]:<port>`。
   - 不返回任何 CORS 头，并拒绝携带非空 `Origin` 头的请求（返回 `403`）。
4. **单 Token 认证与全局读写开关**：
   - 统一使用 `Authorization: Bearer <token>`（常量时间比对），**禁止**通过 URL query 传递 Token。
   - Token 为 256-bit 随机值（如 `unic_ext_<base64url>`），存储在 profile 目录下权限 `0600` 的独立文件（`external-api.token`），绝不写入 `config.toml` 明文、日志、事件、遥测或诊断导出包。
   - 通过配置级全局 `allow_read` / `allow_write` 开关控制最小权限。
5. **零文件路径暴露**：不接受也不返回本机文件系统绝对路径，所有文件读写均通过受限流式字节传输完成，防止受限外部程序借道读取任意本机文件。
6. **生命周期隔离**：仅 `standalone` 和 `desktop` 持久代际启动外部监听；`cli-temporary` 临时服务不启动外部监听。

### 3. 最小接口面（5 个端点）

| 方法与路径 | 用途 | 权限要求 | 说明 |
|---|---|---|---|
| `GET /ext/v1/health` | 存活与能力探测 | 需认证 | 返回 `ok` 与当前 `read`/`write`/`system_clipboard` 能力，不暴露设备名、路径、版本细节 |
| `GET /ext/v1/clipboard` | 读取剪贴板或无头最新接收 | `allow_read` | 支持 `Accept: text/plain \| image/png \| application/json` 协商 |
| `GET /ext/v1/clipboard/parts/{index}` | 流式下载指定文件或二进制 part | `allow_read` | 流式输出字节、`Content-Type`、`Content-Length` 与安全 `Content-Disposition` |
| `PUT /ext/v1/clipboard` | 写入文本、HTML、PNG 或文件 | `allow_write` | 支持 `text/plain`、`image/png`、`application/json`、`multipart/form-data` |
| `GET /ext/v1/events` | SSE 实时变更事件流 | `allow_read` | 严格零正文元信息推送，客户端按需 `GET` 拉取 |

### 4. 无头模式与系统剪贴板语义

保持既有不变量——**任何操作都不得将最新历史静默冒充为当前系统剪贴板**：

- **读取（`GET /ext/v1/clipboard` 及 `parts/{index}`）**：
  - `source=system`（默认）：读取当前本机 OS 剪贴板；无头模式无可用 adapter 时返回 `503`（`reason: "clipboard_unavailable"`）；剪贴板为空时返回 `204 No Content`。
  - `source=received`：读取 `unic` 无头接收队列（`Received`，30 分钟 TTL / 32 条）中最新一条远端接收记录；可附加 `&ref=<receipt_id>` 精确读取 SSE 通知的指定记录；无记录返回 `204 No Content`。
  - `source=auto`：存在本机 adapter 时读 `system`，无头时显式回退读 `received`，并在 JSON 响应中明确标注实际 `source` 与 `ref`。
  - 对 `system` 来源调用 `GET /ext/v1/clipboard/parts/{index}` 时支持 `If-Match: "<seq>"`；若剪贴板在两次请求间已变更则返回 `409`（`reason: "clipboard_changed"`）。
- **写入（`PUT /ext/v1/clipboard`）**：
  - `mode=auto`（默认）：存在本机 adapter 时写入 OS 剪贴板并按策略同步；无头模式自动走 `Submit`（提交历史并同步到已配对设备，不要求 OS 剪贴板）。
  - `mode=system`：强制写入 OS 剪贴板，无 adapter 时返回 `503`（`reason: "clipboard_unavailable"`）。
  - `mode=sync`：仅提交到同步与历史流水线，不改动本机 OS 剪贴板。
  - 支持 `Idempotency-Key`（最长 128 字节），同键同摘要幂等返回首次结果，同键异摘要返回 `409 conflict`。
  - 成功返回 `200` 及 `{ok, mode, seq, client_write_id, sync_disposition}`，其中 `client_write_id` 可用于订阅端过滤自身写入、避免回环。

### 5. 文件读写与资源上限

- **读文件**：`GET /ext/v1/clipboard`（JSON）返回结构化 `parts` 数组（`index`、`kind`、`name`、`mime`、`size`，不含绝对路径）；调用方通过 `GET /ext/v1/clipboard/parts/{index}` 流式下载。
- **写文件**：通过 `Content-Type: multipart/form-data` 上传一个或多个 `file` 字段（可选 `mode` / `sync` 表单字段）。
  - `unicd` 将上传字节写入 profile 私有临时暂存目录，严格清洗文件名（拒绝 `/`、`\`、`..`、空名、NUL 与控制字符）。
  - 写入受限额保护：文本/JSON 请求体上限 `4 MiB`，单 PNG 上限 `16 MiB`，`multipart/form-data` 上限 `64 MiB` 且最多 `20` 个文件（并同时受 Engine 内容与文件上限约束）。
  - 暂存文件在完成导入/应用或租约释放后自动清理；异常中断与服务重启时清理残留暂存目录。
- **并发与超时**：读写并发上限各 `4`，SSE 最大并发连接数 `8`；普通读写请求 deadline `8s`，SSE 单次写帧 deadline `8s`。

### 6. SSE 零正文事件协议

`GET /ext/v1/events` 返回 `text/event-stream`（`Cache-Control: no-cache`、`X-Accel-Buffering: no`），**严禁在任何事件载荷中携带剪贴板正文或本机路径**。

- 事件类型：
  - `event: ready`：建连确认，携带当前 `seq` 与 `capabilities`（`read`、`write`、`system_clipboard`）。
  - `event: clipboard.changed`：变更通知，携带 `seq`、`source`（`system` / `received`）、`ref`（无头接收时为 `receipt_id`）、`origin`、`kind`、`formats`、`part_count`、`client_write_id`、`timestamp_ms`。
  - `event: resync`：慢消费者队列溢出或 `Last-Event-ID` 落出缓冲窗口时触发，提示客户端主动调用 `GET /ext/v1/clipboard` 对齐。
- 保活与背压：每 `20s` 发送 `: ping\n\n`；进程内保留最近 `64` 条仅元信息环形缓冲以支持短断线 `Last-Event-ID`；单连接有界队列 `32` 条，溢出直接丢弃并标记 `resync`，绝不阻塞 `unicd` 主流水线。

### 7. 配置与 CLI 管理

`config.toml` 新增可选段（默认关闭）：

```toml
[external_api]
enabled = false
listen = "127.0.0.1:17420"
allow_read = true
allow_write = true
```

配套 CLI 管理命令（走现有 Unix socket / 本地 profile，不经外部 TCP）：
- `unic api token show`：读取并输出当前 profile 的 `external-api.token`（不存在时按需生成）。
- `unic api token rotate`：原子轮换新 Token 并使旧 Token 立即失效。

## 备选方案

1. **复用 `unicd` 现有 `/v1/*` 并开放 TCP 监听**：暴露配置、配对、设备、历史与服务生命周期接口，严重违背最小暴露面原则及[本地服务契约](../../contracts/local-service-contract.md)关于禁止 TCP 暴露控制面的约束，否决。
2. **实现为内置 Engine 插件（`builtin.*`）**：需要向 `plugin.Host` 新增 OS 剪贴板读写、Engine 再入提交、Received 流式读取及服务代际查询等大量特权接口，破坏宿主/插件职责分离与公共插件契约，否决。
3. **允许在 JSON 中传入/返回本机文件路径**：虽可省去 multipart 暂存，但会令受限外部程序获得任意本机文件读取与外泄能力，违背安全边界，否决。
4. **多 Token + 细粒度 Scope 管理体系**：首版引入额外的 Token 持久化索引、创建/列举/吊销管理面，增加复杂度与暴露面；首版采用单 Token + 全局 `allow_read`/`allow_write` 开关，未来若确有按应用隔离吊销诉求再向后兼容扩展。

## 验收与落地范围

实现后需覆盖以下验收项，并在验收通过后同步落地至 [headless](../../architecture/headless.md) 与 [local-service-contract](../../contracts/local-service-contract.md)：

- **禁用态零开销**：`enabled = false` 时不监听端口、不增加事件订阅与热路径开销；`cli-temporary` 代际即使配置启用也不监听。
- **安全边界**：非 loopback 绑定被配置校验拒绝；缺失/错误 Token 返回 `401`；query 传 Token 被拒；带 `Origin` 或非法 `Host` 返回 `403`；`allow_read`/`allow_write` 独立生效；日志与遥测中零 Token、零剪贴板正文、零文件路径泄露。
- **桌面与无头双路径**：文本、HTML、PNG 及多文件（`multipart/form-data` + `parts/{index}`）在桌面模式与无头模式下的读写、幂等、竞态 `If-Match` 及暂存清理闭环。
- **SSE 可靠性**：零正文校验、桌面变更与无头远端接收推送、自身写入识别、`Last-Event-ID` 与慢消费者 `resync` 降级、并发连接上限 `429`。
