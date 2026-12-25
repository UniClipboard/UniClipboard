# 桌面端「设备管理」Side 重构与像素猫指纹核验执行计划

- 日期：2026-12-04
- 状态：Implemented
- 参考原型：[devices-side-proposal-a-refined.html](../../prototype/devices-side-proposal-a-refined.html)
- 相关契约：[Native BoardUI component contract](../contracts/boardui-native-contract.md)、[设备与后端关联契约](../contracts/device-contract.md)

## 背景与目标

当前桌面端「设备管理」页面采用四列布局（图标导航栏 + 仅含「全部设备 / 待批准请求」两项的 Side + 中间设备卡片列表 + 右侧 380px Inspector），Side 区域空间利用率偏低，同时挤压了设备详情与策略配置的展示空间。

本次重构按已确认的 **方案 A（经典主从分栏 Master-Detail Side，无左侧竖线指示器）** 落地：

1. **零后端改动**：完全复用现有 `engine`、`internal/localapi` 与 `internal/identity/fingerprint` 能力（含 `ConnectionPath`、`LatencyMs`、`LastCheckedMs`、`BindingSyncPolicy`、`CatFeaturesFromFingerprint`、`VerificationQRPayload`）。
2. **消除冗余四列**：将待批准请求、我的设备、外部渠道、可能认识与同步渠道运行状态收拢进左侧 `Side` 面板，右侧主区升级为宽敞的单设备 / 待审批 / 渠道详情工作台。
3. **指纹默认以 0039 像素猫展示**：已信任设备详情与待批准请求均默认以像素猫 + 六项特征标签展示，支持平滑切换「核对猫码（QR）」与「完整指纹（8 组十六进制）」。

---

## 与当前后端能力的对齐边界

- **P2P 延迟检查 & 路径分类（已支持）**：`DeviceBinding` 已返回 `ConnectionPath`（`direct` / `derp` / `peer_relay`）、`LatencyMs` 和 `LastCheckedMs`；顶栏「刷新状态」触发全量 `RefreshConnections`，本次直接展示连接路径、延迟与最近检测时间，不新增单设备独立测速接口。
- **同步策略粒度（对齐后端）**：单设备路径保留现有 `BindingSyncPolicy` 按内容类型（文本 / 图片 / 文件）独立控制方向的交互；自动文件同步上限（`AutoFileMaxBytes`）属于渠道级配置（`BackendSyncPolicy`），在单设备详情页仅以只读摘要展示并引导前往同步渠道/插件设置修改，不改动后端协议。
- **0039 像素猫与核对猫码（已支持）**：直接复用 `internal/identity/fingerprint/fingerprint_cat.go` 中的 `CatFeaturesFromFingerprint`、`LocalAvatarCatFeatures` 与 `VerificationQRPayload`（`unic-fp:v1:<hex>`）。

---

## 实施步骤

### 步骤 1：重构设备管理 Side 面板（主列表）

- **涉及文件**：
  - `app/desktop/internal/desktopui/activity_rail.go`（替换 `devicesSidebar`）
  - 新增 `app/desktop/internal/desktopui/devices_sidebar.go`
- **实现要点**：
  - 顶部固定 **「待批准请求」** 入口：
    - `len(d.pending) > 0` 时使用 BoardUI 琥珀色柔和背景 + 边框 + 数量徽章 + 候审设备名副标题；
    - `len(d.pending) == 0` 时保持安静的常规行样式（显示 `0`）；
    - 点击选中 `"pending:queue"`（或首条待批准项），主区展示待批准工作台（含空态）。
  - 中间可滚动分组列表：
    - **我的设备**：复用 `renderDeviceAvatar`（0039 像素猫 + OS 徽章）、设备名、`本机` 标签 / 在线状态点、系统与连接状态副标题。
    - **外部渠道**：复用 `externalChannelIconTile`、渠道名、启用状态点与提供方副标题（如 `unic.wxime · 第三方`）。
    - **可能认识**：仅在 `len(d.candidates) > 0` 时展示，带 `候选` 标识与介绍人副标题。
  - **选中态样式**：采用淡蓝背景 + 柔和边框高亮，**不渲染左侧竖线指示器**。
  - 底部固定 **「同步渠道运行状态」** 紧凑卡片：展示当前运行渠道状态点，点击切换主区至 `"channels:overview"` 同步渠道管理视图。
  - 保留 `d.sidebarAnnouncement(...)` 通知槽位与 `d.compact` 模式下选中后自动收起边栏行为。

### 步骤 2：重构主工作区（移除冗余中间列，升级为宽敞详情工作台）

- **涉及文件**：
  - `app/desktop/internal/desktopui/devices.go`（`devicesWorkspace`、`deviceDetail`、`localDeviceDetail`、`trustedDeviceDetail`、`pendingDetail`、`externalChannelDetail`、`candidateDetail`）
  - `app/desktop/internal/desktopui/view.go`（按需补充指纹视图模式等局部 UI 状态）
- **实现要点**：
  - `devicesWorkspace.body` 移除 `deviceOverviewCanvas` + 固定 `380px` Inspector 的双列切割，改为全宽自适应居中工作区（内容容器 `MaxWidth(820)`）。
  - 补齐 `deviceDetail` 路由分支：
    - `local`：本机 Hero + 行内重命名 + 本机设备 ID + 同步渠道运行概览（宽屏 2 列卡片）。
    - `<deviceID>`：远端信任设备 Hero（含连接路径、`LatencyMs` 延迟、`LastCheckedMs` 最近检测时间）+ 现有 `bindingPolicyPanel`（按类型方向控制 + 渠道自动文件上限只读摘要与跳转）+ 新版像素猫安全指纹卡片。
    - `pending:queue` / `pending:<id>`：待批准请求工作台（无待批准时展示空态；有待批准时展示待审队列卡片，支持批准/拒绝）。
    - `channel:<id>`：外部渠道详情（自动写入开关、移除渠道）。
    - `candidate:<id>`：可能认识详情（介绍人说明、忽略 / 发起连接）。
    - `channels:overview`：同步渠道总览视图（基于 `runningSyncChannels()`，展示运行状态、支持类型、关联设备与插件设置入口）。
  - 适配 `singlePane` / 窄屏模式与 `Escape` 返回行为，保持 `devicesBack` 退出重命名与返回历史的一致语义。

### 步骤 3：升级 0039 像素猫指纹核验组件（默认像素猫展示）

- **涉及文件**：
  - `app/desktop/internal/desktopui/fingerprint_cat.go`
- **实现要点**：
  - **默认展示像素猫**：修正 `fpVisualTrusted` 当前默认展开十六进制网格的行为，使已信任设备与待批准请求均默认处于 **「像素猫」** 模式。
  - **三种模式分段切换**：右上角提供分段控件 **`像素猫` | `核对猫码` | `完整指纹`**：
    - **像素猫（默认）**：暖色圆形舞台展示 0039 像素猫 + 毛色标题 + 5 项特征胶囊（耳朵 / 眼睛 / 嘴巴 / 尾巴 / 配饰）；悬停或点击特征胶囊时高亮对应部位。
    - **核对猫码**：调用 `fingerprint.VerificationQRPayload(fp)` 生成 `unic-fp:v1:<hex>` 二维码（复用现有二维码位图渲染能力，中心嵌小猫），附带一键复制文本指纹。
    - **完整指纹**：展示现有 8 组 4 位十六进制 `fingerprintGrid`，支持逐组点击勾选核对进度与一键复制。

### 步骤 4：测试更新与验收

- **涉及测试文件**：
  - `app/desktop/internal/desktopui/devices_redesign_test.go`
  - `app/desktop/internal/desktopui/devices_status_test.go`
  - `app/desktop/internal/desktopui/notifications_ui_test.go`
  - `app/desktop/internal/desktopui/devices_stability_test.go`
- **新增 / 调整测试用例**：
  - Side 面板正确渲染 `待批准请求`、`我的设备`、`外部渠道`、`可能认识` 与底部 `同步渠道` 入口，点击各项直接切换主工作区。
  - 待批准为 0 时进入待批准工作台展示空态；批准后设备实时加入 `我的设备` 并选中详情。
  - `fingerprintVisualPanel` 对已信任设备与待批准请求均默认渲染像素猫（十六进制网格默认收起），切换「核对猫码」与「完整指纹」正常工作。
  - 保留通知直达 `pending:<id>` 跳转语义及窄屏 / `Escape` 返回行为。

---

## 验证命令

```bash
go test -race ./app/desktop/internal/desktopui/...
go build -o /tmp/unic-desktop ./app/desktop/cmd/unic-desktop
go run ./tools/docscheck
```
