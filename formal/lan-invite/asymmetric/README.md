# M6 · 单端移除 LAN 后的双方重新授权

F3，五项设计决策已批准。实现及验证状态见 0078 评审。[模型](Reauthorize.tla)补充 [0078 评审](../../../docs/exec/0078-lan-invite-review.md)。本轮只验证一对仍有 Tailcat 互信的设备。

## 为什么重启没有解决问题

D、K 原先都有 LAN。D 删除后本地禁止使用，K 仍保存旧关联。[现行契约](../../../docs/contracts/device-contract.md#automatic-requests-for-existing-peers)要求移除后抑制自动邀请。即使单独放开 D，K 已有 LAN，仍不满足普通新增条件。`oldGate` 复现了将此条件沿用到显式恢复时的停滞。这个反例假定请求已经送达，不能据此断言现场手机收到了请求或第二条关联就是 LAN。

## 已批准的协议

1. D 的设备详情分别标明 Tailcat 和 LAN。用户选择“恢复局域网直连”才创建一次请求。保留自动邀请抑制记录，旧版没有删除记录也允许从详情显式操作。仅发现、重启、切换网络均不得代替操作。K 可以显示旧授权状态，不能远程重开 D。
2. 双方在已授权的 Tailcat 通道协商独立的重新授权能力和用途。D 发送意图，沿用原有设备 ID 顺序选拨号端，业务发起方始终是 D。后续消息绑定双方身份、角色、唯一请求 ID、新授权代次、双方各自的信任和来源修订、D 的缺失状态版本及 K 的旧绑定 ID 和修订。禁止降级为普通自动邀请。对端不支持时保留现状，提示手动审核。
3. 双方核对当前同步策略、前台能力、系统权限及新鲜 LAN 双向证明。仅在此用途允许 K 带旧关联进入复核。K 持久去重后展示一次并回 shown，D 再展示。两端都须点击同意，且仅授权 LAN。旧关联、恢复按钮、shown 均不算同意。拒绝、取消或超时使本次未定案请求失效，同一请求不得重弹。K 拒绝后应要求 K 主动重新允许请求，防止换 ID 反复打扰。
4. 沿用[确认顺序](../../../docs/contracts/identity-protocol.md#known-peer-invitation)。D 发 vote，K 本次同意后回 echo。D 校验后先持久化 seal 再发 final。seal 无数据权限。K 校验本地修订及有效期，在同一事务中用新代次替换旧授权并写入匹配的 receipt，保留原有内容限制。提交前失败回滚，禁止先删除 K 旧关联。D 仅在收到匹配 receipt 的当前连接证明后，按本地版本条件提交新授权并消费 seal。重复提交同一代次应幂等。双方完成 confirm、done 和当前代次就绪校验后才允许收发。
5. 审批沿用两分钟窗口，封存及回执从各自落盘起最多十分钟，时钟回退或修订不符时拒绝。崩溃丢弃临时审批和连接证明。仅有 seal 而 K 未提交时不补授权。K 已提交且凭据仍有效时可重连、重新挑战、补写，无需再弹窗。窗口耗尽后回到手动审核，重连不续期。
6. 本地撤销立即关闭本地数据入口、失效旧尝试并推进修订。final 发出后 D 撤销，K 仍可能独立提交在途 final，D 必须拒绝补写和收发。K 撤销后则连 K 的旧事务也必须失败。后续重新审核使用全新请求，不能删除抑制记录来模拟审批。全程保留 Tailcat、设备身份与历史。

## TLC 检查与反例

2026-12-26，Windows、Java 17、TLC 2.19，单 worker。正常 safety 十项不变量生成 4,155 个状态，去重 1,672，队列 0。progress 的 Restored 生成 125 个，去重 72，队列 0。两项通过。以下均为单独注入的实际轨迹，省略共有前缀。12 个故障均命中预期性质。TRACE 在发现目标时停止，不能当作穷举通过。

|故障|性质|首次偏离与后果|
|---|---|---|
|oldGate|Restored|Remove → Reopen → Offer 后停顿。K 仍要求本机无 LAN，双方永远不能完成|
|nag|ExplicitOnly|Remove → Offer → Show 跳过主动重开，删除引发弹窗|
|repeat|OneReview|Show → Offer → Expire → Show，副本在过期后重弹|
|oldConsent|BothClicked|仅 D 投票，K 凭旧授权 Echo，D 错误 Seal|
|erase|KeepOld|Show 就清空 K 的旧授权，后续拒绝也无法保留原状态|
|early|WriteFirst|Echo → Publish，发出 final 时 D 还没有持久记录|
|sealOnly|ReceiptRequired|Seal → Promote，K 尚未提交，D 已获得授权|
|staleFinal|NoResurrection|Publish → Cut(K) → CommitK，在途 final 覆盖本地撤销|
|lateVote|NoLateDecision|Echo → Deny(D) → Seal，取消后迟到的结果重新封存|
|replay|FreshProof|Proof → Delay → Crash → Restart → DeliverDelayed，旧连接证明在新连接被接受|
|oldData|SafeAdmission|Remove → Receive，K 的旧状态绕过 D 的撤销屏障|
|forget|Restored|CommitK 后 proof 丢失，D 崩溃重启遗失 seal，重发 proof 也无法补写|

另有四条取反探针，全部找到见证。`rejected` 中 K 拒绝后仍保留旧授权，D 仍被阻止。`revokedFinal` 中 K 撤销时 final 仍在队列。`interrupted` 中 seal 后崩溃重启留下 D 单边封存、K 旧授权。`success` 中 K 提交后证明有延迟副本且原件丢失，崩溃换代后用新证明晋升、确认并实际执行模型的 Receive。旧副本的投递由 replay 单独覆盖。16 条轨迹均重放一致。

## 证明边界与交接

- 安全检查允许终止。两端本地持久状态独立，每种在途消息最多一份，可重发 offer，额外保留一份跨连接 proof。最多丢一条消息、一次单端崩溃、两个连接代次、一个新请求。Crash 清空共享连接的临时状态。拒绝传播、到期、撤销关闭连接、原子存储和双端就绪为抽象动作。模型未验证时钟实现、独立分区、多请求竞争、消息编码或真实存储原子性。
- 进展检查假设主动重开、双方同意、提交前无故障、有效期内无撤销，Drive 弱公平。K 提交后最多一次 proof 丢失与一次崩溃。Restored 要求最终持续双方新授权、当前连接就绪且该连接已接收。没有承诺仅重启就恢复、永久丢包能恢复或跨过期恢复。
- [矩阵](../matrix.yaml)沿用 T02 去重、T03 双票、T04 取消、T05 主动重开与保留旧授权、T06 落盘顺序、T07 恢复、T08 新鲜证明、T09 撤销与准入、T11 进展。实际协议见[单端恢复](../../../docs/contracts/device-contract.md#one-sided-lan-restore)。
- Store 测试覆盖两侧修订冲突、事务回滚及重开数据库。Engine 测试覆盖专用能力协商、旧请求迟到、重复 final 和旧证明。双端验收交换 D/K 所在平台和拨号方向，检查删除后重启静默、显式恢复双票、拒绝保留旧设置、崩溃补写、再次撤销、真实 LAN 收发及唯一历史。双 Engine 与原生界面分别记录结果。

## 复现

按[工具说明](../../README.md)配置 Java 和 TLC，在仓库根目录运行。最后一条命令可替换为表中任一故障或探针目录。

```sh
go run ./tools/formalcheck matrix lan-invite --snapshot
go run ./tools/formalcheck all lan-invite --group asymmetric
go run ./tools/formalcheck replay <run-dir>/asymmetric/oldGate
```
