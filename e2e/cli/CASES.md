# CLI 端到端用例索引

> 本文件由 `go test ./e2e/cli -run TestCatalog -update` 根据 `testdata/*.txtar` 顶部的说明生成，不要手改。
> 怎么运行、怎么新增用例见 [README.md](README.md)。
> 单用例运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/<用例名>' -v`。点击下方用例名直达对应 `.txtar` 查看完整流程、期望、不应条件与脚本。

| 用例 | 标题 | 目的 |
|---|---|---|
| [builtin-content-tags](testdata/builtin-content-tags.txtar) | 内置内容标签自动分类 | 验证真实服务进程在本机提交和远端接收时自动分类。 |
| [clipboard-source-metadata](testdata/clipboard-source-metadata.txtar) | Clipboard application metadata | Preserve source application identity and cached PNG through capture, synchronization and restart. |
| [cold-start-offline-peer](testdata/cold-start-offline-peer.txtar) | 冷启动发送时对端离线，在有限窗口后完成且不伪造成功 | 验证对端离线时 `unic send` 不会无限等待，本地提交保持成功，并且不报告发送成功。 |
| [cold-start-pairing-outcomes](testdata/cold-start-pairing-outcomes.txtar) | 冷启动 CLI 配对被中断或请求被撤销时给出各自明确的结果 | 验证 `unic device add` 在临时服务下，用户中断和请求被撤销是两种不同的结果，且都释放临时服务。 |
| [cold-start-pairing](testdata/cold-start-pairing.txtar) | 冷启动 CLI 配对时保持临时服务直到对端批准，批准窗口到期时给出明确结果 | 验证 `unic device add` 在临时服务下是有界会话：批准后报告 connected，到期则报告仍在等待，两者都不让服务提前退出。 |
| [cold-start-send-killed](testdata/cold-start-send-killed.txtar) | 冷启动发送在等待对端窗口内被杀，用量被回收且不重放 | 验证发送命令在连接窗口内死亡后，临时服务随最后一个用户消失，且之后没有任何自动提交。 |
| [cold-start-send-response-lost](testdata/cold-start-send-response-lost.txtar) | 提交已成功但响应丢失，不重放也不回滚 | 验证大文件发送途中命令被杀后，已提交的历史条目仍然只有一份，临时服务随之退出，且重启后没有自动重发。 |
| [cold-start-send](testdata/cold-start-send.txtar) | 冷启动 CLI 发送文本，等待本次发送完成后才停止临时服务 | 验证 unicd 未运行时 `unic send` 自动启动临时服务，等待已配对设备连接，观察本次发送的终态，然后才退出。 |
| [content-formats](testdata/content-formats.txtar) | HTML、PNG 和文件原样同步 | 验证除纯文本外的内容类型跨设备后字节不变，且富文本的多个表示都保留。 |
| [copy-file-image](testdata/copy-file-image.txtar) | Local image copy from a received file | Check the desktop copy-image endpoint, original file restore, read-back and echo suppression. |
| [crash-and-suspend-recovery](testdata/crash-and-suspend-recovery.txtar) | 对端崩溃或挂起后自动恢复 | 验证一端被强杀（SIGKILL）、或被挂起再恢复（SIGSTOP/SIGCONT）后，不需要人工干预就能重新同步。 |
| [custom-content-tags](testdata/custom-content-tags.txtar) | Custom content tagging rules | Verify regular expressions, local Lua, and stable built-in tag IDs through real services. |
| [data-dir-single-instance](testdata/data-dir-single-instance.txtar) | 同一数据目录只允许一个 unicd，日志不泄露秘密 | 验证第二个实例不会破坏已运行实例的数据，并且配对地址、票据与剪贴板正文不会写进日志。 |
| [default-content-tags](testdata/default-content-tags.txtar) | Default full-text classification | Verify four built-in regular expressions and their independent switches through a real service. |
| [directory-auto-responsive](testdata/directory-auto-responsive.txtar) | Slow automatic directory preparation does not block a newer copy | Keep clipboard observation responsive and supersede obsolete automatic preparation. |
| [directory-cli-export](testdata/directory-cli-export.txtar) | Directory CLI export preserves trees and protects user outputs | Verify production history export reconstructs directory roots without flattening. |
| [directory-copy-and-send](testdata/directory-copy-and-send.txtar) | Directory copy defers work and explicit send preserves a tree | Accept one-shot directory transfer through real paired services. |
| [directory-custom-receive](testdata/directory-custom-receive.txtar) | Directory custom receives remain user-managed | Verify complete custom trees, empty directory transfer, and history restore. |
| [directory-history-cancel](testdata/directory-history-cancel.txtar) | Directory history references defer work and cancellation releases preparation | Verify source history send, frozen snapshot resend, and bounded cancellation. |
| [directory-invalid-manifest](testdata/directory-invalid-manifest.txtar) | Directory manifests are validated through a real peer connection | Reject malformed manifests before receiver history or clipboard publication. |
| [directory-lan-direct](testdata/directory-lan-direct.txtar) | Explicit LAN Direct directory transfer | Exercise the production CLI and two services over the paired LAN path. |
| [directory-mixed-auto](testdata/directory-mixed-auto.txtar) | Mixed directory selections follow directory automatic policy | Verify default whole-batch suppression and opt-in one-shot automatic send. |
| [directory-receive-race](testdata/directory-receive-race.txtar) | A late directory apply preserves a newer local copy | Verify the final production adapter recheck after directory materialization. |
| [directory-roots-and-bounds](testdata/directory-roots-and-bounds.txtar) | Directory roots and resource bounds apply to the entire selection | Preserve separate equal-name roots and reject unsupported or oversized selections. |
| [directory-source-and-recovery](testdata/directory-source-and-recovery.txtar) | Directory preparation detects source changes and recovers owned staging | Exercise source mutation and process death at deterministic production seams. |
| [directory-source-metadata](testdata/directory-source-metadata.txtar) | Directory capture and preparation retain source application metadata | Verify provenance when deferred directory references become transferable snapshots. |
| [file-cache-boundary](testdata/file-cache-boundary.txtar) | Cache cleanup cannot escape the managed directory | Exercise cleanup after a cache directory becomes a symlink. |
| [file-cache-retention](testdata/file-cache-retention.txtar) | Unified cleanup deletes managed files with history | Verify history count cleanup releases managed payloads and honors tags. |
| [file-cache-scope](testdata/file-cache-scope.txtar) | File cache and receive ownership | Verify cleanup and ownership boundaries for managed and user-owned files. |
| [file-path-tags](testdata/file-path-tags.txtar) | File path classification | Verify Unix and Windows path syntax through clipboard capture and history. |
| [file-size-policy](testdata/file-size-policy.txtar) | Cross-network file limit and user-managed receives | Exercise file transfer admission, local history and audit through paired daemons. |
| [history-auto-cleanup](testdata/history-auto-cleanup.txtar) | Unified history cleanup and tag exclusions | Verify default favorite protection, live cleanup, restart, and removed file settings. |
| [history-cache-quota](testdata/history-cache-quota.txtar) | Unified cleanup enforces the shared storage budget | Verify disabled cleanup and excluded tags block capacity reclamation. |
| [history-restore-sync](testdata/history-restore-sync.txtar) | History restore sync policy | Restore stored content without duplicate local history. |
| [host-received-files](testdata/host-received-files.txtar) | Host-owned custom receive files | Verify stream storage and opaque host references through real daemons. |
| [interactive-device-pairing](testdata/interactive-device-pairing.txtar) | 终端交互式设备配对全流程（出码端原地审批、加入端六位码/票据、事后审批、拒绝与安全边界） | 验证真实 CLI 在终端下两端均可原地核对完整 8 组指纹完成配对，并覆盖 unic pair、票据交互、device approve、拒绝及安全防误触。 |
| [optional-classification](testdata/optional-classification.txtar) | Optional content classification | Verify email and opt-in tags on clipboard capture and peer receipt through real service processes. |
| [pair-and-sync-text](testdata/pair-and-sync-text.txtar) | 两台设备配对批准后，文本双向同步 | 验证最基本的交付路径：全新的两个 unicd 经完整地址配对、双方批准后互通，且批准前不通。 |
| [peer-device-information](testdata/peer-device-information.txtar) | Exchange peer device information and retain it across an offline restart | Verify the normal device list reports metadata only after mutual approval. |
| [plugin-schema-reload](testdata/plugin-schema-reload.txtar) | 插件设置与 Lua 热替换 | 验证本机服务写入插件设置、秘密字段的只写语义、失败保留及重启持久化。 |
| [plugin-sensitive-blocks-sync](testdata/plugin-sensitive-blocks-sync.txtar) | 敏感内容插件：打标签、禁止同步、设置过期 | 验证本地 Lua 插件的目录发现、启用、重启生效，以及它对内容的三种干预（标签、禁发、过期）真的生效。 |
| [plugin-tag-and-action](testdata/plugin-tag-and-action.txtar) | 邮箱标签插件与 Action 改写 | 验证接收侧的插件标注，以及"用户主动触发的内容变换"（Action）产生新条目并同步，原条目不被改动。 |
| [restart-keeps-state](testdata/restart-keeps-state.txtar) | 重启后身份、配对、历史与标签保持不变 | 验证 unicd 正常退出（SIGTERM）再启动，不会重新生成身份、不丢配对和历史，并自动重连。 |
| [send-skips-offline-target](testdata/send-skips-offline-target.txtar) | 多目标发送时离线设备不是目标，在线目标正常完成 | 验证 C23 的多目标一半：离线设备不拖住命令，也不进入目标列表，无关工作被排除。 |
| [send-slow-peer-timeout](testdata/send-slow-peer-timeout.txtar) | 对端冻结时大文件发送在截止时间内以 timeout 结束，不重放 | 验证 C23 的慢文件超时一半：命令得到准确终态，本地提交保留，恢复对端后没有自动重发。 |
| [send-to-device](testdata/send-to-device.txtar) | send --to 只发给指定的已配对设备 | 验证 `unic send --to` 的目标选择，以及 `--to all` 与按名称、按 ID 选择。 |
| [service-replaced-mid-submit](testdata/service-replaced-mid-submit.txtar) | 提交途中服务被杀并重启，命令报告中断，不重放也不回滚 | 验证 C24 的服务被替换一半：已提交的条目保留，重启后没有第二次提交。 |
| [sync-local-only](testdata/sync-local-only.txtar) | Local mode without tailcat | Verify explicit backend disable preserves local history and Actions. |
| [sync-settings](testdata/sync-settings.txtar) | CLI settings and TOML policy | Verify persisted settings govern real paired daemons. |
| [temporary-transfer](testdata/temporary-transfer.txtar) | 两个没有配对的 unic 之间做临时传输 | 验证 `unic send`（不带 --to）生成链接并等待一个接收方，`unic recv <链接>` 取走内容，内容进入接收方的历史。 |
| [transfer-code](testdata/transfer-code.txtar) | 用 6 位码完成临时传输，并拒绝配对码 | 验证 `unic send` 在码服务可用时同时显示 6 位码，`unic recv <码>` 通过码取走内容； 配对码不能当作传输码使用，传输码也不能当作配对码使用。 |
| [warm-send](testdata/warm-send.txtar) | 借用已运行服务发送时，完成规则与冷启动相同，且不停止该服务 | 验证同一条发送规则同时适用于借用的服务和新启动的临时服务。 |
| [window-chrome-settings](testdata/window-chrome-settings.txtar) | 主窗口系统边框配置保存和重启 | 验证默认关闭、保存即持久化以及需要重开窗口。 |
