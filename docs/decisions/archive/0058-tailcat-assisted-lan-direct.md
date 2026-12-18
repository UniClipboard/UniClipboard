# 0058 · 复用 `tailcat` 发现与配对的局域网直传

- 状态：已归档（2026-12-19）
- 落地：[Identity and trust](../../architecture/identity-and-trust.md), [Pipeline](../../architecture/pipeline.md#lan-direct), [LAN control and data](../../contracts/sync-backend-contract.md#lan-direct-control-and-data)
- 日期：2026-12-10
- 相关决策：[0057 内容分级与局域网大文件直传](../proposed/0057-tiered-transfer-and-lan-direct.md)、[0036 混合同步传输](../proposed/0036-hybrid-e2ee-relay-and-p2p-handoff.md)

The [independent LAN Direct revision](0058-independent-lan-direct.md) superseded this design in [PR #3346](https://github.com/UniClipboard/UniClipboard/pull/3346). The introduction and pairing requirements below describe the earlier implementation. Cross-network trust alone cannot grant LAN access. See the [cutover evidence](../../exec/0058-phase-6-evidence.md#merge-scope-for-3320).

## 背景

现有局域网直传在局域网内传输文件数据。发送邀请、接收确认和最终回执走已认证的 `tailcat` 会话。该会话断开时，Engine 无法用现有流程开始一次新的局域网传输。详见[局域网直传契约](../../contracts/sync-backend-contract.md#lan-direct-control-and-data)。

用户发起发送时，Engine 应根据已有设备授权和内容策略建立任务。P2P 在线状态只用于判断 P2P 路径。目标场景是两台设备已经交换局域网端点，外网随后中断，此时仍可在局域网内开始一次新传输。

## 方案取舍

| 方案 | 适用范围 |
| --- | --- |
| 继续用 `tailcat` 会话承载传输控制 | 复用现有协议。每次开始传输仍需要可用的 `tailcat` 会话。 |
| 用 `tailcat` 交换端点，随后在局域网建连 | 复用现有发现和配对流程。已知端点仍可达时，局域网传输可以独立开始。 |
| 增加独立的局域网设备发现 | 可覆盖没有已知端点的断网启动。需要额外的发现机制和跨平台验收。 |

首版采用第二种方案。现有配对身份和设备授权仍由 Engine 管理。局域网连接复用该身份和授权。

## 端点交换与本地认证

1. 双方通过已授权的 `tailcat` 会话协商能力并交换局域网控制端点。接收方在当前运行周期内，用合规的本地接口提供控制监听。文件继续使用 0057 的传输级监听、分块校验、接收目录和续传机制。
2. Engine 将候选端点保存在内存中。外网连接中断时，若局域网接口和授权仍有效，可继续使用候选端点。局域网接口变化或授权撤销时，清除相关候选。对端地址变化后，通过 `tailcat` 重新交换端点。
3. 发起传输时，先用既有配对身份进行双向认证。校验绑定授权和当前信任版本，再交换邀请、确认和回执。候选端点只用于建连。对端地址和凭据只在传输模块内使用，禁止写入日志、审计、事件和错误文本。
4. 仅支持 `lan_direct_v1` 的对端继续使用原有控制通道。首版进程重启后需要重新交换端点。没有候选端点且 `tailcat` 不可达时，报告局域网路径不可用。

## 逐目标选路

Engine 用现有发送任务和目标状态记录选路。用户继续通过现有设置允许或关闭局域网直传和 Cloud Relay。

| 优先级 | 条件和行为 |
| --- | --- |
| 局域网直传 | 对已知候选进行本地建连。认证和接收准入通过后开始发送。 |
| P2P 直连 | 在有限的建连预算内尝试直连。局域网不可用时，使用已就绪的 P2P 直连。DERP 沿用已有兼容路径，按实际传输路径识别。 |
| Cloud Relay | 直连不可用，或 P2P 出现持续的接收进度停滞时，按现有能力、加密后大小、接收策略和额度判断是否回退。支持分块接力时，复用现有接力机制。 |

超过跨网文件限制的文件或目录，只允许向指定设备发起显式局域网发送。自动同步继续遵守 0057 的内容和大小限制。路径切换保留同一个发送任务。局域网文件中断后优先恢复已验证分块。若接收端可能已提交，先查询原传输结果。结果无法确认时，保留未确认送达状态。仅在收到接收端提交回执时确认送达。

## 交付顺序与验收

1. **断网文件直传。** 复用[现有 CLI 双服务用例](../../../e2e/cli/CASES.md#directory-lan-direct)。在两个已配对服务交换端点后，阻断外网并确认 `tailcat` 会话已断开。保留局域网连通，再显式发送文件和目录。校验接收内容、对端回执和撤销信任后的拒绝。另测重启且无法交换端点时的不可用状态。
2. **断网剪贴板同步。** 让文本和图片复用本地连接和现有接收流程。核对自动同步设置、单次写入历史、单次剪贴板应用和无回环。
3. **三路选路。** 验证同一次发送中，各目标可以选择不同路径。覆盖局域网候选失效、P2P 停滞、Relay 超限或关闭，以及回执丢失。核对实际路径、回执和接收次数。

保留可重放命令和脱敏验收回执。在回执中记录构建版本、网络隔离条件、实际路径、测试内容摘要校验值和接收端提交次数。

## 契约影响

实现前确认 [Engine 局域网直传契约](../../contracts/engine-contract.md#lan-direct-transfers)、[同步后端控制通道契约](../../contracts/sync-backend-contract.md#lan-direct-control-and-data)与[Relay 逐目标路由契约](../../contracts/hybrid-relay-contract.md#41-逐目标路由判定)中的变更。实现并验收后，同步更新[流水线架构](../../architecture/pipeline.md#lan-direct)。
