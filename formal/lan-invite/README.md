# 旧设备追加局域网授权 · 第一阶段模型检查

[M7 自动恢复待批准](pending/README.md)覆盖自动展示、拒绝、重启和双方重新开启。

[单端移除后的双方重新授权提案](asymmetric/README.md)覆盖非对称授权、回放及恢复边界。

[能力协商](negotiation/README.md)及四阶段统一运行、错误注入和反例重放见[形式化验证工具](../README.md)。下文保留第一阶段设计时的背景。

基线为 `fb52df068308fe3fff586b3b3ce42418a03b1179`，2026-12-26 在 Windows 11 上使用 TLC 2.19、Java 17、Python 3.13 运行。这里描述待审批的设计。当前[同步后端](../../docs/contracts/sync-backend-contract.md#lan-direct-control-and-data)没有生产邀请通道，[Engine](../../docs/contracts/engine-contract.md#scoped-lan-decisions) 仍要求前台选择或在开放窗口内接触。现有[设备审批](../../docs/contracts/device-contract.md#scoped-lan-approval)和 [Go 协商逻辑](../../engine/internal/devices/lan.go)是模型的参考。

## 需求和建模选择

初始条件为 A、B 互信，已有获准的 Tailcat 会话，双方支持此功能且允许局域网连接，尚无 LAN 授权。只对这一对身份建模。目标是省去手动重新添加，保留双方确认。

1. 双方均可自动提议，手动添加可同时发生。允许多个提议在途。每对身份最多一项有效审批。模型让最先获准的提议占用审批位置，其他提议作废。实际分布式仲裁仍需设计。
2. 邀请只提供线索。以 `Proof` 表示在局域网验明既有身份，只有证明成功后才显示审批。证明前 Tailcat 断开会清掉自动请求，证明完成后允许独立协商。局域网变更清掉当前连接。
3. `Click` 记录用户在第 n 轮的选择，`Callback` 可以迟到。过期后保留点击历史供检查，旧回调不能计入新一轮。`Confirm` 表示双方已经确认共同选择。在此之前任一方可拒绝。
4. 拒绝只结束本次申请，保留跨网信任。暂按双方在此信任关系内持续抑制自动再邀请建模，重启不重置，仍可手动发起。超时允许重试。抑制期限及拒绝通知丢失的处理尚待决定。
5. 两端分别执行 `Write`。崩溃使本轮连接失效，已写入的授权保留。单边写入后可重新协商，不能直接传输。双方写入后仍需 `Connect` 确认可用，重启后的该步骤包含重新验证。撤销清除本端授权并阻止未完成的写入。

## 复现

在仓库根目录使用 [TLA+ Tools 1.7.4](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.4) 的 `tla2tools.jar`。本次 JAR 的 SHA-256 为 `936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88`。

```sh
go run ./tools/formalcheck all lan-invite --group basic --jar /path/to/tla2tools.jar
```

Java 不在 PATH 时追加 `--java /path/to/java`。每次在 `.artifacts/formalcheck/lan-invite/<运行目录>/basic/<用例>/` 保存模型副本、配置和完整的 `tlc.log`。可在任一用例目录执行 `java -cp /path/to/tla2tools.jar tlc2.TLC -workers 1 -seed 1 -fp 0 LanInvite`，对 progress 和 stall 在模块名前增加 `-deadlock`，允许终态停顿，由时序性质判断停顿是否违规。错误注入须出现目标错误及状态轨迹才算通过。

## 运行结果

最终运行目录为 `.artifacts/lan-invite/20261226-102122-750779/`。最初运行因 Init 未显式赋布尔初值而产生 0 个状态，修正后重跑。下表为进一步拆分提议和审批后的结果。

| 正常模型 | 生成 | 不同状态 | 队列剩余 | 深度 | 结果 |
|---|---:|---:|---:|---:|---|
| safety，完整 Next，9 项不变量及死锁检查 | 72,429 | 13,282 | 0 | 22 | 通过 |
| progress，稳定环境，自动发起，双方愿意批准 | 47 | 34 | 0 | 12 | 通过 |

活性要求为 `<>ready`。稳定场景排除手动发起、拒绝、超时、撤销、断网和崩溃。对整体 Stable 步骤要求弱公平，持续可执行时最终向前推进。该子图没有反复重试的循环。安全检查还覆盖 `SessionCurrent`，要求可用会话有局域网且双方在线。

## 反例分析

11 项注入均单独运行。下表省略共同前缀，列出导致违规的关键步骤。前十项为不变量违规，最后一项为活性违规。

| 注入 | 规则 | TLC 轨迹与设计约束 |
|---|---|---|
| parallel | NoDuplicateInvitation | A、B 都已提议，先接纳 A 再接纳 B，live 变为 {1,2}。审批位置须按身份互斥。 |
| spam | NoInvitationSpam | 拒绝后立即再提议并接纳。自动入口须检查抑制状态，单靠断开会话无效。 |
| stale | NoStaleApproval | A 点击第 1 轮批准 → 过期 → 第 2 轮证明完成 → 第 1 轮回调被计票。必须匹配请求代次，即使设备相同。 |
| implicit | NoImplicitAuthorization | Proof 后零票 Confirm。身份验证不能代替授权。 |
| single | MutualApproval | 仅一方点击并回调即 Confirm。要等双方明确同意。 |
| early | MutualApproval | 双方确认 → 仅一次 Write → Connect。确认和两端持久化就绪必须分开。 |
| revision | RevocationWins | Confirm → A 撤销 → 迟到的 Write 恢复 A 的授权。提交时仍要校验授权版本。 |
| lostTrust | PreserveExistingTrust | Reject 清空跨网信任。拒绝应只影响追加请求。 |
| newRecord | NoDuplicateDevice | 第一次 Write 使设备记录数从 1 变为 2。应向已有身份追加路径。 |
| keepReady | SessionCurrent | 双端写入并连接后切换 LAN，旧连接仍显示就绪。 |
| stall | EventuallyReady | 两次 Write 后禁用 Connect，状态 11 双端已有授权，状态 12 开始无限停顿。即使所有安全规则成立，仍须驱动就绪协商。 |

## 结论边界

最多两轮有效申请，足以让第一轮回调跨入第二轮。两端共用抽象的审批位置、拒绝标记和撤销视图。模型把失联清理、身份验证、双方确认以及重连证明各自抽象为原子步骤。没有模拟消息乱序或丢失导致的两端视图分歧、真实计时、密钥验证细节、撤销后重新配对、无限多轮重试或数据库事务内部故障。撤销集合表示授权已失效，没有模拟具体版本号复用。模型不证明故障恢复后最终可用。

实现前需细化两端如何选中同一邀请，如何在拒绝消息丢失时避免重复提示，以及如何在本地写入时核对当前授权版本。本次结果只覆盖模型，不能据此认定 Go 实现存在这些错误或已经符合设计。
