# M7 自动恢复邀请与待批准列表

[0078 验收交接](../../../docs/exec/0078-lan-invite-review.md) · [模型](Pending.tla) · [套件](../suite.yaml) · [矩阵](../matrix.yaml)

F3。D 删除 LAN 授权，K 仍保留授权。双方已有 Tailcat 信任。[自动恢复规则](../../../docs/contracts/device-contract.md#automatic-requests-for-existing-peers)取代 [M6](../asymmetric/README.md) 的手动 Reopen 和 ExplicitOnly。旧模型单独运行，用于对照旧交互。M7 从删除到 D 持久化 Seal，后续沿用 M6 的发布、回执、当前连接证明与晋升流程。两组结果不构成组合协议的完整证明。

## 状态与边界

1. Remove 不建立授权。启动、重连、变网、恢复前台或移除后的 Scan 发现对端。Verify 抽象当前互信、能力协商、策略允许、恰好一份旧授权和同网预期密钥验证。首次添加、双方已有授权和陌生设备在入口之外。
2. K 收到 Offer 并持久化卡片，回复 shown，D 再记录。两端可先后出现。cards 和 blocked 是本地持久状态。待批准按设备去重，不强制弹窗。Restart 只保留卡片，等待验证时可拒绝，不能批准。
3. seen、proof、live 和 votes 属于当前轮次。每轮都需要双方明确批准。K 发出 Echo 后不能再取消，D 在 Seal 前仍可拒绝。Seal 不代表可以传输数据。owed、refused 和 clicks 独立跟踪应展示的卡片、真实拒绝和本轮点击。
4. Reject 在本地生效，Notify 可丢失，Suppress 在对方获知后撤下对方的卡片。断联期间无法保证远端立即消失。每端的 Rearm 只清除本人的拒绝。Cut 后不得通过迟到的消息重建本地授权或卡片。

单对设备、一次删除、每端最多拒绝和重新开启各一次、一次撤销、一次崩溃或过期、一次消息丢失。集合 q 允许按可用顺序消费 offer、shown、stop 和 echo。重复 offer 和跨轮次 UI 回调独立建模。链路退役清空旧消息，Rearm 抽象协商完成。未穷举半开连接、跨代 stop 重排、重开协商中崩溃、无限离线、真实时钟和平台渲染。Auto 无用户操作，Accept 假定双方愿意批准，Decline 假定至少一端拒绝且无人重开。进展切片对对应动作并集施加弱公平，有界干扰后发现、验证、投递最终可用，无永久重复和撤销。安全检查不要求公平。

## 重放与反例

按[说明](../../README.md)设置 Java 和 JAR。Windows 11，Java 17.0.21.1，TLC 2.19，单 worker，seed 1，fp 0，允许终态。基线 fb52df068308fe3fff586b3b3ce42418a03b1179 加工作区模型，套件 SHA-256 为 6fb6244b62138f713d80d57b7d86fc3c93e5a18dd175d317bcede64e1dd47506。

```sh
go run ./tools/formalcheck all lan-invite --group pending
go run ./tools/formalcheck replay .artifacts/formalcheck/lan-invite/RUN/pending/clearBoth
```

| 检查 | 生成 | 不同 | 剩余 |
|---|---:|---:|---:|
| safety，10 项不变量 | 164787 | 49919 | 0 |
| auto，Visible | 156 | 116 | 0 |
| accept，Handoff | 303 | 181 | 0 |
| decline，Quiet | 1785 | 704 | 0 |

四项通过。15 个模型故障和 4 个探针命中预期轨迹，19 条轨迹逐一重放一致。

| 注入 | 违反性质 | 轨迹与影响 |
|---|---|---|
| manual | Visible | 重启并验证后停顿，等待手动触发 |
| unverified | Verified | Remove 后直接 Offer，跳过认证 |
| append | OneReview | Show、Duplicate、Show 追加第二行 |
| popup | InlineOnly | Show 强制打开弹窗 |
| forgetCard | Durable | 展示后崩溃重启丢失待批准行 |
| remember | FreshVotes | Allow 后中断仍保留票 |
| stale | FreshVotes | 旧回调跨中断到达新轮次并被计票 |
| oldGrant | BothClicked | D 单票后 Echo、Seal，把旧授权当作 K 的同意 |
| proof | FreshProof | Verify 后中断，旧证明仍有效 |
| revive | NoResurrection | Offer、Cut、Show，撤销后迟到提议复活 |
| forgetNo | RefusalWins | 拒绝后重启丢失阻止标记 |
| clearBoth | RefusalWins | 双方拒绝，单方重开覆盖另一方决定 |
| relist | Silent | 双拒绝后重启，列表忽略阻止标记 |
| silent | Quiet | K 拒绝后不通知 D，远端无法收敛 |
| stall | Handoff | 提议丢失后重发，双票及 Echo 后无法封存 |

restart 见证重启后两行仍在且没有新证明。late 见证旧回调和新审批共存。offlineno 见证拒绝通知丢失、重发、抑制和重启。rearm 见证双方拒绝、分别重开、重新验证、双票并封存。
