# 接口契约索引（`docs/contracts/`）

本目录存放 `unic` 的接口、DTO、协议与运行边界的精确规格。修改核心、本地服务、插件协议或各端集成前，请先阅读对应契约；涉及公开契约变更时，须先向用户展示复现证据、受影响条款与变更方案，待确认后再实施。

## 核心与流水线

- [Engine 公共契约](engine-contract.md)：Engine 接口、DTO、生命周期、信任、内容租约、发送与应用语义、事件恢复及错误码。
- [Original clipboard image contract](original-image-contract.md): Engine admission, history, export, and built-in peer transfer support PNG, JPEG, TIFF, WebP, GIF, HEIC, and HEIF; platform routing and native acceptance boundaries remain governed by this contract.
- [流水线提交契约](pipeline-contract.md)：提交与网络结果分离、请求幂等、三类入口状态转换、提交屏障、接收去重与资源账本。
- [本机历史契约](history-contract.md)：稳定历史 ID、分页查询、内容租约、更新/删除、过期与配额及历史应用。
- [History search contract](history-search-contract.md)：Engine 侧文本/文件搜索、类型过滤、预览与资源边界。
- [Directory content contract](directory-contract.md)：延迟目录引用、显式快照、清单格式、文件策略分组与接收所有权。
- [Source application contract](source-application-contract.md)：来源应用标识采集、校验与隐私边界。
- [SDK 扩展类型契约](sdk-extension-contract.md)：历史/提交/Action DTO、插件与 Lua 装配、可选值/零值与错误映射。

## 同步、身份与协议

- [设备与后端关联契约](device-contract.md)：统一设备、身份验证、候选/配对、实例关联审批、设备列表与全路径撤销。
- [身份密码学协议](identity-protocol.md)：设备身份、配对认证与重连代际密码学规格。
- [同步后端业务契约](sync-backend-contract.md)：状态快照/撤销屏障、连接审批、短期传输授权、接收准入与完成 DTO。
- [同步集成契约](sync-integration-contract.md)：可扩展外部同步后端集成契约（含 SyncClipboard 文本与图片切片）。
- [混合中转同步契约](hybrid-relay-contract.md)：零知识 E2EE 分块信封、预签名 S3 直传/直下、本地凭据/配额准入、P2P 优先与 0 等待回退、Level 3 分块接力续传及先回执后清理约束。
- [后端迁移契约](backend-migration-contract.md)：全新设备/传输身份初始化、私有目录/锁、恢复边界与显式装配入口。

## 插件与 Action

- [插件契约](plugin-contract.md)：Go/Lua 标识、注册、生命周期、配置、顺序、上下文、GitHub 安装与 `builtin.tailcat` 边界。
- [插件 RPC 核心协议](plugin-rpc-contract.md)：二进制帧、握手、核心方法、取消、patch、流控与互操作向量。
- [插件设置 Schema 契约](plugin-settings-contract.md)：JSON Schema 子集、UI 提示、Go 生成、校验/默认值与秘密字段。
- [Action 契约](clipboard-action-contract.md)：用户主动触发的内容变换（`ListActions`/`RunAction`）与 `origin=action` 历史条目语义。
- [Lua 运行时契约](lua-runtime-contract.md)：上游版本锁定、增强 VM、白名单、资源预算与失败状态。

## 宿主、桌面、服务与发布

- [本地服务契约](local-service-contract.md)：`unicd` 本地 HTTP/IPC 协议主契约（私有 socket 边界、Desktop 禁调 `unic`、无头提交、`/v1/events` 投递、适配器会话、桌面更新、服务生命周期、离线日志归档及子契约路由）。
  - [外部剪贴板 API 契约](external-clipboard-api-contract.md)：独立 `/ext/v1` 监听器、Bearer token（`external-api.token`）、Host/Origin/CORS、读写限流与 SSE 事件。
  - [本地服务配置与 CLI 初始化契约](local-service-config-contract.md)：`/v1/history/search*`、`GET/PUT /v1/config` 偏好与存储/中转投影、目录提交取消、显式 CLI 迁移初始化（`cli-migration.json`、exit 6 `migration_required`、`unic init`/`migrate`）。
  - [本地服务插件、同步后端与 Action Cue 契约](local-service-plugins-contract.md)：`/v1/plugins*` 设置/市场/安装/启停/回滚、`/v1/sync-backends`、历史批注与 `/v1/cue*` Action Cue 槽位。
  - [本地审计日志与性能契约](local-audit-contract.md)：`/v1/audit/traces*`、导出/清空/保留天数（7/30/90）、`/v1/audit/perf*`（1,024 FIFO、`MaxDiskBytes`、`background_window` 与进程注册）。
- [Native BoardUI component contract](boardui-native-contract.md)：生产展示层归属、源组件边界、调用方持有状态与原生验收边界。
- [Desktop Quick Panel contract](desktop-quick-panel-contract.md)：独立 Quick Panel 行为、焦点与自动粘贴边界。
- [Desktop E2E contract](desktop-e2e-contract.md)：桌面端端到端测试与验证契约。
- [可观测性契约](observability-contract.md)：诊断日志、指标、采样链路、配置开关与计费保护上限（§11）。
- [发布契约](release-contract.md)：各端独立构建、版本、包身份与发布门禁。
