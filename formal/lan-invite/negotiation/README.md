# T01 · Tailcat 邀请能力协商

[模型](Negotiation.tla)从一条已认证、双方互信的内置 Tailcat 会话开始。两端独立发送 hello，只有支持 `lan_invite_v1` 且已注册处理器的端才声明能力。初始集合枚举双方都不支持、仅 A、仅 B、双方都支持。未协商出邀请能力时仍可完成 hello。

- `Agreement` 要求已决策的本端在且仅在双方支持时交出邀请句柄。`ignoreRemote` 忽略对端能力，`disable` 则在双方支持时也不交出句柄。
- `CurrentOnly` 在发送准入这一刻检查本地句柄。会话替换和关闭都由 `Retire` 表示，保留旧句柄模拟迟到回调。`staleSend` 跳过检查。合法发送之后再关闭会话不构成违规。
- `exchange` 和 `mixed` 使用无故障配置，分别寻找双端均能发送、混合版本双方完成协商却都没有邀请句柄的见证。可达性不保证调度器一定安排发送。

每端至多发送一次，用来观察首帧准入。模型不模拟网络字节、写入完成、拨号、插件启动或认证过程。后续审批见 [basic](../README.md)。真实版本升级和既有同步通道的可用性由[验收表](../../../docs/exec/0078-lan-invite-review.md)另行核对。

在仓库根目录按[工具说明](../../README.md)配置 Java 和 JAR，然后运行以下命令。

```sh
go run ./tools/formalcheck all lan-invite --group negotiation
```
