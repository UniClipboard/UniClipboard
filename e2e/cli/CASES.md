# CLI 端到端用例

> 本文件由 `go test ./e2e/cli -run TestCatalog -update` 根据 `testdata/*.txtar` 顶部的说明生成，不要手改。
> 怎么运行、怎么新增用例见 [README.md](README.md)。

| 用例 | 标题 |
|---|---|
| [builtin-content-tags](#builtin-content-tags) | 内置内容标签自动分类 |
| [clipboard-source-metadata](#clipboard-source-metadata) | Clipboard application metadata |
| [cold-start-offline-peer](#cold-start-offline-peer) | 冷启动发送时对端离线，在有限窗口后完成且不伪造成功 |
| [cold-start-pairing-outcomes](#cold-start-pairing-outcomes) | 冷启动 CLI 配对被中断或请求被撤销时给出各自明确的结果 |
| [cold-start-pairing](#cold-start-pairing) | 冷启动 CLI 配对时保持临时服务直到对端批准，批准窗口到期时给出明确结果 |
| [cold-start-send-killed](#cold-start-send-killed) | 冷启动发送在等待对端窗口内被杀，用量被回收且不重放 |
| [cold-start-send-response-lost](#cold-start-send-response-lost) | 提交已成功但响应丢失，不重放也不回滚 |
| [cold-start-send](#cold-start-send) | 冷启动 CLI 发送文本，等待本次发送完成后才停止临时服务 |
| [content-formats](#content-formats) | HTML、PNG 和文件原样同步 |
| [crash-and-suspend-recovery](#crash-and-suspend-recovery) | 对端崩溃或挂起后自动恢复 |
| [custom-content-tags](#custom-content-tags) | Custom content tagging rules |
| [data-dir-single-instance](#data-dir-single-instance) | 同一数据目录只允许一个 unicd，日志不泄露秘密 |
| [default-content-tags](#default-content-tags) | Default full-text classification |
| [directory-auto-responsive](#directory-auto-responsive) | Slow automatic directory preparation does not block a newer copy |
| [directory-cli-export](#directory-cli-export) | Directory CLI export preserves trees and protects user outputs |
| [directory-copy-and-send](#directory-copy-and-send) | Directory copy defers work and explicit send preserves a tree |
| [directory-custom-receive](#directory-custom-receive) | Directory custom receives remain user-managed |
| [directory-history-cancel](#directory-history-cancel) | Directory history references defer work and cancellation releases preparation |
| [directory-invalid-manifest](#directory-invalid-manifest) | Directory manifests are validated through a real peer connection |
| [directory-lan-direct](#directory-lan-direct) | Explicit LAN Direct directory transfer |
| [directory-mixed-auto](#directory-mixed-auto) | Mixed directory selections follow directory automatic policy |
| [directory-receive-race](#directory-receive-race) | A late directory apply preserves a newer local copy |
| [directory-roots-and-bounds](#directory-roots-and-bounds) | Directory roots and resource bounds apply to the entire selection |
| [directory-source-and-recovery](#directory-source-and-recovery) | Directory preparation detects source changes and recovers owned staging |
| [directory-source-metadata](#directory-source-metadata) | Directory capture and preparation retain source application metadata |
| [file-cache-boundary](#file-cache-boundary) | Cache cleanup cannot escape the managed directory |
| [file-cache-retention](#file-cache-retention) | Unified cleanup deletes managed files with history |
| [file-cache-scope](#file-cache-scope) | File cache and receive ownership |
| [file-path-tags](#file-path-tags) | File path classification |
| [file-size-policy](#file-size-policy) | Cross-network file limit and user-managed receives |
| [history-auto-cleanup](#history-auto-cleanup) | Unified history cleanup and tag exclusions |
| [history-cache-quota](#history-cache-quota) | Unified cleanup enforces the shared storage budget |
| [history-restore-sync](#history-restore-sync) | History restore sync policy |
| [host-received-files](#host-received-files) | Host-owned custom receive files |
| [interactive-device-pairing](#interactive-device-pairing) | 终端交互式设备配对全流程（出码端原地审批、加入端六位码/票据、事后审批、拒绝与安全边界） |
| [optional-classification](#optional-classification) | Optional content classification |
| [pair-and-sync-text](#pair-and-sync-text) | 两台设备配对批准后，文本双向同步 |
| [peer-device-information](#peer-device-information) | Exchange peer device information and retain it across an offline restart |
| [plugin-schema-reload](#plugin-schema-reload) | 插件设置与 Lua 热替换 |
| [plugin-sensitive-blocks-sync](#plugin-sensitive-blocks-sync) | 敏感内容插件：打标签、禁止同步、设置过期 |
| [plugin-tag-and-action](#plugin-tag-and-action) | 邮箱标签插件与 Action 改写 |
| [restart-keeps-state](#restart-keeps-state) | 重启后身份、配对、历史与标签保持不变 |
| [send-skips-offline-target](#send-skips-offline-target) | 多目标发送时离线设备不是目标，在线目标正常完成 |
| [send-slow-peer-timeout](#send-slow-peer-timeout) | 对端冻结时大文件发送在截止时间内以 timeout 结束，不重放 |
| [send-to-device](#send-to-device) | send --to 只发给指定的已配对设备 |
| [service-replaced-mid-submit](#service-replaced-mid-submit) | 提交途中服务被杀并重启，命令报告中断，不重放也不回滚 |
| [sync-local-only](#sync-local-only) | Local mode without tailcat |
| [sync-settings](#sync-settings) | CLI settings and TOML policy |
| [temporary-transfer](#temporary-transfer) | 两个没有配对的 unic 之间做临时传输 |
| [transfer-code](#transfer-code) | 用 6 位码完成临时传输，并拒绝配对码 |
| [warm-send](#warm-send) | 借用已运行服务发送时，完成规则与冷启动相同，且不停止该服务 |
| [window-chrome-settings](#window-chrome-settings) | 主窗口系统边框配置保存和重启 |

## builtin-content-tags

**内置内容标签自动分类**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/builtin-content-tags' -v`

**目的**

验证真实服务进程在本机提交和远端接收时自动分类。


**流程**

1. 启动并配对两个节点。
2. 复制普通文本、链接、图片和文件。
3. 检查发送端和接收端的历史标签。
4. 对链接运行文本 Action，重启并检查持久化标签。

**期望**

- 文本、图片、文件使用稳定的内置标签标识。
- 链接同时带文本和链接标签，正文保持不变。
- Action 和接收路径执行相同分类，标签在重启后保留。

**不应**

- 图片和文件获得文本或链接标签。
- 使用翻译后的名称保存标签。

<details><summary>脚本 testdata/builtin-content-tags.txtar</summary>

```
install-text-tools alpha
node-start alpha
node-start beta
pair alpha beta
board-set alpha text plain.txt
board-wait beta text plain.txt
until alpha 'builtin:text' h list --json
until beta 'builtin:text' h list --json
u beta h list --json
! stdout 'builtin:link'

board-set alpha text link.txt
board-wait beta text link.txt
until alpha 'builtin:link' h list --json
until beta 'builtin:link' h list --json
u alpha config set sync.enabled false
u alpha h action @1 example.texttools/trim
stdout 'builtin:link'
stdout 'builtin:text'
u alpha config set sync.enabled true

genfile png pic.png
board-set alpha png pic.png
board-wait beta png pic.png
until alpha 'builtin:image' h list --json
until beta 'builtin:image' h list --json
u beta h list -n 1 --json
! stdout 'builtin:text'
! stdout 'builtin:link'

genfile rand sample.bin 128
board-set alpha files sample.bin
board-wait beta files sample.bin
until alpha 'builtin:files' h list --json
until beta 'builtin:files' h list --json
u beta h list -n 1 --json
! stdout 'builtin:text'
! stdout 'builtin:image'
! stdout 'builtin:link'
node-stop beta
node-start beta
u beta h list --json
stdout 'builtin:text'
stdout 'builtin:link'
stdout 'builtin:image'
stdout 'builtin:files'
```

</details>

## clipboard-source-metadata

**Clipboard application metadata**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/clipboard-source-metadata' -v`

**目的**

Preserve source application identity and cached PNG through capture, synchronization and restart.


**流程**

1. Pair disposable nodes and capture text with an application and icon.
2. Verify both histories, restart the receiver and restore the record.
3. Capture without an icon and capture without source metadata.

**期望**

- Both histories retain the original application identity and exact PNG.
- Restart and restore preserve metadata without duplicate history.

**不应**

- Receiver identity replaces the original source or unknown source inherits stale metadata.
- Application metadata changes alone generate clipboard records.

<details><summary>脚本 testdata/clipboard-source-metadata.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta
board-set alpha source app.json text captured.txt
board-wait beta text captured.txt
u alpha history list --json
stdout '"identifier":"org.example.Editor"'
stdout '"attribution":"clipboard_owner"'
stdout '"icon_png":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGNQcGj4DwADRAHgMqq/hAAAAABJRU5ErkJggg=="'
u beta history list --json
stdout '"identifier":"org.example.Editor"'
stdout '"platform":"linux"'
stdout '"icon_png":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGNQcGj4DwADRAHgMqq/hAAAAABJRU5ErkJggg=="'
node-stop beta
node-start beta
u beta history list --json
stdout '"identifier":"org.example.Editor"'
stdout '"icon_png":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGNQcGj4DwADRAHgMqq/hAAAAABJRU5ErkJggg=="'
u alpha config set sync.automatic false
board-set alpha text between.txt
u beta config set sync.on_restore true
u beta history use @1
board-wait beta text captured.txt
board-wait alpha text captured.txt
u alpha history list -n 1 --json
stdout '"identifier":"org.example.Editor"'
u beta history list --json
! stdout '"id".*"id"'
u alpha config set sync.automatic true
board-set alpha source no-icon.json text captured.txt
! board-wait beta text second.txt
u alpha history list -n 1 --json
stdout '"identifier":"org.example.Editor"'
board-set alpha source no-icon.json text second.txt
board-wait beta text second.txt
u beta history list -n 1 --json
stdout '"identifier":"org.example.NoIcon"'
! stdout '"icon_png"'
board-set alpha text third.txt
board-wait beta text third.txt
u beta history list -n 1 --json
! stdout '"source_application"'
u beta history list -n 10 --json
! stdout '"id".*"id".*"id".*"id"'

# Metadata must fit the remaining application storage budget even when the body is tiny.
node-start budget
u budget config set storage.max_bytes '"1GiB"'
u budget config set history.auto_cleanup false
node-stop budget
# Leave 128 bytes available for a clipboard capture.
history-budget-fill budget 1073741696
node-start budget
board-set budget source app.json text tiny.txt
! until budget '"kind":"text"' history list --json
board-set budget text third.txt
until budget '"kind":"text"' history list --json
! stdout '"source_application"'
```

</details>

## cold-start-offline-peer

**冷启动发送时对端离线，在有限窗口后完成且不伪造成功**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/cold-start-offline-peer' -v`

**目的**

验证对端离线时 `unic send` 不会无限等待，本地提交保持成功，并且不报告发送成功。


**流程**

1. 启动 alpha 和 beta 并配对批准，然后停止两者。
2. 在 alpha 上执行 `unic send --to all --json`；beta 保持离线。
3. 确认命令结束后 alpha 的临时服务已退出。

**期望**

- 命令成功退出，提交结果为 committed。
- 发送结果不是 success。
- 命令结束后 alpha 没有服务进程或 socket。

**不应**

- 无限等待离线设备。
- 把没有目标的提交报告成网络发送成功。

<details><summary>脚本 testdata/cold-start-offline-peer.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta

node-stop alpha TERM
node-stop beta TERM
service-gone alpha

u alpha send --to all --json nobody home
stdout '"phase":"committed"'
! stdout '"outcome":"success"'
service-gone alpha
```

</details>

## cold-start-pairing-outcomes

**冷启动 CLI 配对被中断或请求被撤销时给出各自明确的结果**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/cold-start-pairing-outcomes' -v`

**目的**

验证 `unic device add` 在临时服务下，用户中断和请求被撤销是两种不同的结果，且都释放临时服务。


**流程**

1. beta 保持运行。alpha 在后台使用 beta 的六位码发起配对，等 beta 看到请求。
2. 向 alpha 的配对命令发送 INT；确认结果为中断，alpha 服务退出。
3. gamma 再次配对 beta；在 gamma 自己的服务上撤销该请求；确认结果为请求被撤销，gamma 服务退出。

**期望**

- 六位码加入端显示两端各自的批准命令和需要核对的指纹。
- 在加入端误用自己的 ID 批准时，提示查看当前设备的待批准请求。
- 中断的命令以退出码 4 结束，并说明如何重新发起配对。
- 被撤销的命令以退出码 4 结束，并说明请求被移除或替换。
- 两个临时服务都已退出。

**不应**

- 把中断或撤销报告成成功。
- 把两种结果报成同一条消息。

<details><summary>脚本 testdata/cold-start-pairing-outcomes.txtar</summary>

```
rendezvous-start
node-start beta
node-id beta BETA
node-define alpha

u-async invite beta device add
u-grab invite '(?m)^(\d{3} \d{3})$' code.txt
u-wait invite
u-async p alpha device add @code.txt
u-grab p '(?m)^Fingerprint: ([0-9A-F]{4}(?: [0-9A-F]{4}){7})' fingerprint.txt
until beta '[0-9A-F]{4} [0-9A-F]{4}' device list
node-id alpha ALPHA
! u alpha device approve $ALPHA '0000 0000 0000 0000 0000 0000 0000 0000'
stderr 'no pending request for this ID on this device'
stderr 'unic device list'
u-kill p INT
! u-wait p
stdout 'On beta, approve the request from alpha.\n  unic device approve '$ALPHA' ''[0-9A-F]{4}( [0-9A-F]{4}){7}''$'
stdout 'On this device, approve the request from beta.\n  unic device approve '$BETA' ''[0-9A-F]{4}( [0-9A-F]{4}){7}''$'
stderr 'keep this command running'
stderr 'second terminal'
stderr 'interrupted; the temporary service is stopping'
stderr 'unic daemon start'
stderr 'fresh pairing code'
stderr 'exit status 4'
service-gone alpha

node-define gamma
u beta device addr
cp stdout beta2.addr
u-async q gamma device add @beta2.addr
until gamma '[0-9A-F]{4} [0-9A-F]{4}' device list
u gamma device reject $BETA
! u-wait q
stderr 'removed or replaced'
stderr 'exit status 4'
service-gone gamma
```

</details>

## cold-start-pairing

**冷启动 CLI 配对时保持临时服务直到对端批准，批准窗口到期时给出明确结果**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/cold-start-pairing' -v`

**目的**

验证 `unic device add` 在临时服务下是有界会话：批准后报告 connected，到期则报告仍在等待，两者都不让服务提前退出。


**流程**

1. beta 保持运行；alpha 没有服务。alpha 在后台执行 `unic device add <beta 地址>`。
2. 双方核对指纹并批准；等待后台命令结束。
3. 第三台全新设备 gamma 用很短的窗口配对 beta，且无人批准。

**期望**

- 批准后 alpha 的配对命令成功并报告 connected。
- gamma 的命令以退出码 4 结束，并说明如何重新发起配对。
- 两个临时服务在各自命令结束后都已退出。

**不应**

- 用无关设备的事件当作配对完成。
- 把仍在等待的批准报告成成功。

<details><summary>脚本 testdata/cold-start-pairing.txtar</summary>

```
node-start beta
node-define alpha
u beta device addr
cp stdout beta.addr

u-async p alpha device add @beta.addr
until beta '[0-9A-F]{4} [0-9A-F]{4}' device list
until alpha '[0-9A-F]{4} [0-9A-F]{4}' device list
pair beta alpha decide
u-wait p
stdout 'approved: connected'
service-gone alpha

node-define gamma
u beta device addr
cp stdout beta2.addr
u-async q gamma ENV:UNIC_E2E_PAIRING_WINDOW_MS=3000 device add @beta2.addr
! u-wait q
stderr 'pairing did not connect within'
stderr 'unic daemon start'
stderr 'fresh pairing code or ticket'
stderr 'exit status 4'
service-gone gamma
```

</details>

## cold-start-send-killed

**冷启动发送在等待对端窗口内被杀，用量被回收且不重放**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/cold-start-send-killed' -v`

**目的**

验证发送命令在连接窗口内死亡后，临时服务随最后一个用户消失，且之后没有任何自动提交。


**流程**

1. 启动 alpha 和 beta 并配对批准，然后停止两者，beta 保持离线。
2. 在后台执行 `unic send`，等它进入等待对端的窗口后用 KILL 杀掉。
3. 确认 alpha 的临时服务已退出，再重新读取 alpha 的历史。

**期望**

- alpha 没有服务进程或 socket。
- 历史为空：窗口内死亡的命令没有留下提交。

**不应**

- 服务在发送命令死亡后继续运行。
- 服务重启后自动重放该提交。

<details><summary>脚本 testdata/cold-start-send-killed.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta

node-stop alpha TERM
node-stop beta TERM
service-gone alpha

u-async send alpha send --to all --json killed send text
sleep 3s
u-kill send KILL
service-gone alpha

u alpha history list
! stdout 'killed send text'
stderr 'no entries'
service-gone alpha
```

</details>

## cold-start-send-response-lost

**提交已成功但响应丢失，不重放也不回滚**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/cold-start-send-response-lost' -v`

**目的**

验证大文件发送途中命令被杀后，已提交的历史条目仍然只有一份，临时服务随之退出，且重启后没有自动重发。


**流程**

1. 启动 alpha 和 beta 并配对批准，停止 alpha，beta 保持在线。
2. 在后台执行 `unic send -f` 发送一个大文件，等历史里出现该条目后用 KILL 杀掉命令。
3. 确认 alpha 的临时服务已退出，再读取 alpha 的历史。

**期望**

- alpha 没有服务进程或 socket。
- alpha 历史里该文件恰好一条。
- 重启后按原 request-id 查询得到 no such submission，不承诺持久查询。

**不应**

- 提交被回滚。
- 重启服务后出现第二条同一文件的历史。
- 把已丢失的请求记录当作可持久查询的结果。

<details><summary>脚本 testdata/cold-start-send-response-lost.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta

node-stop alpha TERM
service-gone alpha

genfile rand big.bin 94371840
u-async send alpha send --to all --json --request-id lost-1 -f $WORK/big.bin
until alpha 'files' history list
u-kill send KILL
service-gone alpha

u alpha history list
stdout -count=1 'files'
! u alpha dev submission lost-1
stderr 'no such submission'
! stdout '@2'
service-gone alpha
```

</details>

## cold-start-send

**冷启动 CLI 发送文本，等待本次发送完成后才停止临时服务**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/cold-start-send' -v`

**目的**

验证 unicd 未运行时 `unic send` 自动启动临时服务，等待已配对设备连接，观察本次发送的终态，然后才退出。


**流程**

1. 启动 alpha 和 beta 并配对批准，然后完全停止 alpha。
2. 在 alpha 上执行 `unic send --to all --json`，此时没有任何 alpha 服务在运行。
3. 等 beta 的最新历史出现该文本。
4. 确认 alpha 的临时服务已经退出。

**期望**

- JSON 输出里提交结果与发送结果是分开的两个字段，发送结果为 success。
- beta 的最新历史内容等于发送的文本。
- 命令结束后 alpha 没有任何服务进程或 socket。

**不应**

- 在服务就绪或排队时就停止临时服务，导致 beta 收不到内容。

<details><summary>脚本 testdata/cold-start-send.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta

node-stop alpha TERM
service-gone alpha

u alpha send --to all --json cold start text
stdout '"submission":'
stdout '"outcome":"success"'
until beta 'cold start text' h show
service-gone alpha
```

</details>

## content-formats

**HTML、PNG 和文件原样同步**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/content-formats' -v`

**目的**

验证除纯文本外的内容类型跨设备后字节不变，且富文本的多个表示都保留。


**流程**

1. 启动并配对 alpha 和 beta。
2. alpha 复制一份同时带纯文本和 HTML 两个表示的内容，等 beta 收到。
3. alpha 复制一张 PNG 图片，等 beta 收到。
4. alpha 复制一个 300000 字节的随机文件，等 beta 收到。
5. 查看 beta 历史里图片、文件条目的类型和来源。

**期望**

- beta 的纯文本、HTML、PNG 字节与 alpha 发出的完全一致。
- beta 剪贴板里的文件内容与原文件逐字节相同。
- beta 的历史里图片是 image 类型、文件是 files 类型，来源都是 alpha。
- 带两个表示的内容到达 beta 后，纯文本和 HTML 两个表示都在 beta 的剪贴板里。

**不应**

- 富文本被压成纯文本，丢掉 HTML 表示。
- 图片或文件在传输中被截断、转码。

<details><summary>脚本 testdata/content-formats.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta

board-set alpha text rich.txt html rich.html
board-wait beta text rich.txt
board-wait beta html rich.html
until beta 'alpha\s+\d+B' h list

genfile png pic.png
board-set alpha png pic.png
board-wait beta png pic.png
until beta 'image\s+alpha' h list

genfile rand big.bin 300000
board-set alpha files big.bin
board-wait beta files big.bin
until beta 'files\s+alpha' h list
```

</details>

## crash-and-suspend-recovery

**对端崩溃或挂起后自动恢复**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/crash-and-suspend-recovery' -v`

**目的**

验证一端被强杀（SIGKILL）、或被挂起再恢复（SIGSTOP/SIGCONT）后，不需要人工干预就能重新同步。


**流程**

1. 启动并配对 alpha 和 beta，确认能同步。
2. 强杀 beta；alpha 在 beta 离线时复制一段文本。
3. 重新启动 beta，等双方重新 online。
4. alpha 每 5 秒复制一次带编号的文本，直到 beta 收到（对端刚恢复时旧连接上发出的内容会丢，所以允许重试；日志里记录第几次送达）。
5. 挂起 beta 几秒后恢复，同样重试复制直到 beta 收到。

**期望**

- beta 被强杀后重启，身份不变，仍是已配对设备，无需再批准。
- 重连后 90 秒内新内容能到达 beta。
- 挂起恢复后 90 秒内新内容能到达 beta。

**不应**

- beta 离线期间的内容在重连后被补发（本版本不排队）。
- 重启后出现需要重新批准的请求。

<details><summary>脚本 testdata/crash-and-suspend-recovery.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta
board-set alpha text a1.txt
board-wait beta text a1.txt

node-id beta BETA
node-stop beta KILL
board-set alpha text offline.txt
sleep 2s
node-start beta
until alpha 'online' device list
until beta 'online' device list
u beta status
stdout $BETA
! board-wait beta text offline.txt
u beta device list
! stdout 'Waiting for your approval'

retry-copy alpha beta after-crash

node-stop beta STOP
sleep 5s
node-stop beta CONT
retry-copy alpha beta after-suspend
```

</details>

## custom-content-tags

**Custom content tagging rules**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/custom-content-tags' -v`

**目的**

Verify regular expressions, local Lua, and stable built-in tag IDs through real services.


**流程**

1. Apply rules to one peer and verify the pending restart.
2. Reject an invalid regular expression and verify the saved rules survive.
3. Restart and send matching and nonmatching text between peers.

**期望**

- All matching rules contribute tags. Lua can add a label on receipt.
- Links and email addresses use canonical built-in IDs.

**不应**

- Apply rules before restart or modify the clipboard content.
- Save an invalid regex or create a second URL tag.

<details><summary>脚本 testdata/custom-content-tags.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta
u beta config apply $WORK/rules.toml
u beta config --json
stdout 'plugins.settings'
cp beta/config.toml saved.toml
! u beta config apply $WORK/invalid.toml
stderr 'invalid regular expression'
cmp beta/config.toml saved.toml
u beta config --json
stdout 'release-note'

board-set alpha text before.txt
board-wait beta text before.txt
until beta 'builtin:link' h list -n 1 --json
! stdout '"release-note"'
! stdout '"url"'

node-stop beta
node-start beta
until alpha 'online' device list
until beta 'online' device list
u beta config --json
! stdout 'plugins.settings'
u beta h list -n 1 --json
! stdout '"issue"'
board-set alpha text matching.txt
board-wait beta text matching.txt
until beta '"issue"' h list -n 1 --json
u beta h list -n 1 --json
stdout '"builtin:link"'
stdout '"builtin:email"'
stdout '"issue"'
stdout '"release-note"'
stdout '"from-lua"'
! stdout '"url"'
u alpha h list -n 1 --json
! stdout '"issue"'
! stdout '"release-note"'
! stdout '"from-lua"'

board-set alpha text plain.txt
board-wait beta text plain.txt
until beta '"total_bytes":25' h list -n 1 --json
! stdout '"issue"'
! stdout '"release-note"'
! stdout '"from-lua"'

board-set beta text local.txt
until beta '"tags":\["builtin:text","issue"\]' h list -n 1 --json
```

</details>

## data-dir-single-instance

**同一数据目录只允许一个 unicd，日志不泄露秘密**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/data-dir-single-instance' -v`

**目的**

验证第二个实例不会破坏已运行实例的数据，并且配对地址、票据与剪贴板正文不会写进日志。


**流程**

1. 启动并配对 alpha 和 beta，同步一段带哨兵字符串的文本。
2. 对 alpha 的同一数据目录再启动一个 unicd。
3. 检查两个节点的日志。

**期望**

- 第二个实例启动失败并报 in_use。
- 原实例继续正常工作。

**不应**

- 日志里出现剪贴板正文哨兵。
- 日志里出现 unic-pair: 票据前缀。
- 第二个实例影响已运行实例的连接。

<details><summary>脚本 testdata/data-dir-single-instance.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta
board-set alpha text sentinel.txt
board-wait beta text sentinel.txt

! node-start alpha
u alpha status
until alpha 'online' device list
board-set alpha text again.txt
board-wait beta text again.txt

! logs alpha SENTINEL-4f9c1e
! logs beta SENTINEL-4f9c1e
! logs alpha unic-pair:
! logs beta unic-pair:
logs alpha in_use
```

</details>

## default-content-tags

**Default full-text classification**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/default-content-tags' -v`

**目的**

Verify four built-in regular expressions and their independent switches through a real service.


**流程**

1. Copy representative values and nonmatching text with the default configuration.
2. Disable the color rule and reject an unknown default tag.
3. Check behavior before and after restarting the service.

**期望**

- Color, version, UUID and IPv4 values receive stable built-in tag IDs.
- Disabling the color rule leaves the other defaults and custom rules active.

**不应**

- Match a value embedded in ordinary text or an out-of-range IPv4 address.
- Apply a saved switch before restart or remove a tag from existing history.

<details><summary>脚本 testdata/default-content-tags.txtar</summary>

```
node-start alpha
until alpha '^startup-probe$' dev paste
board-set alpha text color.txt
until alpha '"tags":\["builtin:color","builtin:text"\]' h list -n 1 --json
board-set alpha text version.txt
until alpha '"tags":\["builtin:text","builtin:version"\]' h list -n 1 --json
board-set alpha text uuid.txt
until alpha '"tags":\["builtin:text","builtin:uuid"\]' h list -n 1 --json
board-set alpha text ipv4.txt
until alpha '"tags":\["builtin:ipv4","builtin:text"\]' h list -n 1 --json

board-set alpha text log.txt
until alpha '"total_bytes":24' h list -n 1 --json
stdout '"tags":\["builtin:text"\]'
board-set alpha text invalid-ipv4.txt
until alpha '"total_bytes":12' h list -n 1 --json
stdout '"tags":\["builtin:text"\]'

u alpha config apply $WORK/disabled.toml
u alpha config --json
stdout 'plugins.settings'
cp alpha/config.toml saved.toml
! u alpha config apply $WORK/invalid.toml
stderr 'unknown default classification tag'
cmp alpha/config.toml saved.toml
board-set alpha text color-before-restart.txt
until alpha '"tags":\["builtin:color","builtin:text"\]' h list -n 1 --json

node-stop alpha
node-start alpha
until alpha '^#12AB34$' dev paste
u alpha config --json
! stdout 'plugins.settings'
board-set alpha text color-after-restart.txt
until alpha '"tags":\["builtin:text","custom-color"\]' h list -n 1 --json
board-set alpha text version-after-restart.txt
until alpha '"tags":\["builtin:text","builtin:version"\]' h list -n 1 --json
u alpha h list --tag builtin:color --json
stdout '"builtin:color"'

u alpha config apply $WORK/alpha-defaults.toml
node-stop alpha
node-start alpha
until alpha '^v2\.4\.0$' dev paste
board-set alpha text color-reenabled.txt
until alpha '"tags":\["builtin:color","builtin:text"\]' h list -n 1 --json
```

</details>

## directory-auto-responsive

**Slow automatic directory preparation does not block a newer copy**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/directory-auto-responsive' -v`

**目的**

Keep clipboard observation responsive and supersede obsolete automatic preparation.


**流程**

1. Enable directory automatic sync and hold preparation after scanning.
2. Copy newer text while the directory is pending, then release the hold.

**期望**

- The newer text reaches local history and the peer without waiting for the directory.
- The obsolete directory preparation publishes no remote directory.

**不应**

- A slow old directory overwrites the newer text after preparation resumes.

<details><summary>脚本 testdata/directory-auto-responsive.txtar</summary>

```
mkdir source/tree/empty
cp content.txt source/tree/member
node-start alpha
node-start beta
pair alpha beta
retry-copy alpha beta warm-up
u alpha config set sync.directories.automatic true
directory-hold alpha snapshot
board-set alpha files source/tree
directory-probe alpha 1 1
board-set alpha text content.txt
board-wait beta text content.txt
directory-hold alpha false
! until beta '"kind":"directory"' history list --json
! directory-staging alpha
```

</details>

## directory-cli-export

**Directory CLI export preserves trees and protects user outputs**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/directory-cli-export' -v`

**目的**

Verify production history export reconstructs directory roots without flattening.


**流程**

1. Send nested directories with Unicode names, empty files and empty directories.
2. Export received history and compare all paths and hashes.
3. Reject an existing destination, delete history and restart without deleting exports.

**期望**

- Export preserves root names and complete trees. User exports survive cleanup.

**不应**

- Export raw manifests, flatten files, merge roots or overwrite user data.

<details><summary>脚本 testdata/directory-cli-export.txtar</summary>

```
mkdir source/tree/empty
mkdir other/tree/empty
cp other.txt other/tree/member
mkdir 'source/tree/中文 空格'
cp content.txt 'source/tree/中文 空格/member.txt'
cp empty.txt source/tree/zero
node-start alpha
node-start beta
pair alpha beta
retry-copy alpha beta warm-up
u alpha send --to all -f $WORK/source/tree --json
stdout '"outcome":"success"'
tree-wait beta source/tree
u beta history export @1 --output $WORK/export
tree-equal source/tree export/r0/tree
! u beta history export @1 --output $WORK/export
tree-equal source/tree export/r0/tree
u beta history delete @1 --yes
node-stop beta
node-start beta
tree-equal source/tree export/r0/tree

retry-copy alpha beta restart-warm-up
u alpha send --to all -f $WORK/source/tree $WORK/other/tree $WORK/content.txt --json
stdout '\"outcome\":\"success\"'
tree-wait beta other/tree
u beta history export @1 --output $WORK/mixed
tree-equal source/tree mixed/r0/tree
tree-equal other/tree mixed/r1/tree
cmp content.txt mixed/r2/content.txt
mkdir collision/r1
cp content.txt collision/r1/user.txt
! u beta history export @1 --output $WORK/collision
! exists collision/r0
cmp content.txt collision/r1/user.txt
u alpha send --to all -f $WORK/source/tree/empty --json
tree-wait beta source/tree/empty
u beta history export @1 --output $WORK/empty-export
tree-equal source/tree/empty empty-export/r0/empty
```

</details>

## directory-copy-and-send

**Directory copy defers work and explicit send preserves a tree**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/directory-copy-and-send' -v`

**目的**

Accept one-shot directory transfer through real paired services.


**流程**

1. Create nested, empty, hidden and zero-byte entries. Copy with directory automatic sync disabled.
2. Explicitly send the directory, then change a member and send again.
3. Reject special entries and hard limits. Restart and retain received history.

**期望**

- Copy alone sends nothing. Explicit send preserves the complete tree and current bytes.
- Unsupported members and limits fail without delivering a partial tree.

**不应**

- Watch source changes or overwrite existing user files.

<details><summary>脚本 testdata/directory-copy-and-send.txtar</summary>

```
mkdir source/tree/empty
mkdir source/tree/nested
cp content.txt source/tree/nested/file.txt
cp content.txt source/tree/.hidden
cp empty.txt source/tree/zero
node-start alpha
node-start beta
pair alpha beta
retry-copy alpha beta warm-up
board-set alpha files source/tree
! tree-wait beta source/tree
until alpha '"kind":"directory_reference"' history list --json
directory-probe alpha 0 0
u alpha history list --tag builtin:folder --json
stdout '"kind":"directory_reference"'
u alpha config --json
stdout '"directories":\{"automatic":false\}'
u alpha send --to all -f $WORK/source/tree --json
stdout '"outcome":"success"'
tree-wait beta source/tree
u beta history list --tag builtin:folder --json
stdout '"kind":"directory"'
cp changed.txt source/tree/nested/file.txt
! tree-wait beta source/tree
u alpha send --to all -f $WORK/source/tree --json
stdout '"outcome":"success"'
tree-wait beta source/tree
u alpha config set sync.cross_network_file_max_bytes '1'
! u alpha send --to all -f $WORK/source/tree --json
u alpha config set sync.cross_network_file_max_bytes '"100MB"'
symlink source/tree/link -> ../content.txt
! u alpha send --to all -f $WORK/source/tree --json
rm source/tree/link
u alpha config set sync.files false
! u alpha send --to all -f $WORK/source/tree --json
u alpha config set sync.files true
node-stop beta
node-start beta
u beta history list --json
stdout '"kind":"directory"'
```

</details>

## directory-custom-receive

**Directory custom receives remain user-managed**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/directory-custom-receive' -v`

**目的**

Verify complete custom trees, empty directory transfer, and history restore.


**流程**

1. Configure an existing custom receive directory and restart the receiver.
2. Send a nested tree and an empty tree. Restore received history after restart.

**期望**

- Received roots are in separate custom batches. Empty trees remain usable.
- Restoring durable directory history recovers top-level roots.

**不应**

- Require a nonempty file payload for a directory transfer.

<details><summary>脚本 testdata/directory-custom-receive.txtar</summary>

```
mkdir source/tree/empty
cp content.txt source/tree/member
mkdir empty-only
mkdir custom
node-start alpha
node-start beta
u beta config set storage.inbox '"'$WORK'/custom"'
node-stop beta
node-start beta
pair alpha beta
retry-copy alpha beta warm-up
u alpha send --to all -f $WORK/source/tree --json
stdout '"outcome":"success"'
tree-wait beta source/tree
u alpha send --to all -f $WORK/empty-only --json
stdout '"outcome":"success"'
tree-wait beta empty-only
node-stop beta
node-start beta
u beta history use @1 --json
tree-wait beta empty-only
file-path beta CUSTOM_ROOT
u beta history delete @1 -y
board-set beta text content.txt
exists $CUSTOM_ROOT
```

</details>

## directory-history-cancel

**Directory history references defer work and cancellation releases preparation**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/directory-history-cancel' -v`

**目的**

Verify source history send, frozen snapshot resend, and bounded cancellation.


**流程**

1. Capture a directory reference and send it from history.
2. Hold preparation, cancel a second send, and retry an independent send.
3. Restart the source and send the durable directory reference.

**期望**

- Capture does not scan or snapshot. Cancellation creates no snapshot or remote partial tree.
- Sending to a specific device leaves the original history row as the newest row.
- A history source reference survives restart and can be sent explicitly.

**不应**

- A cancelled operation resumes when the hold is released.

<details><summary>脚本 testdata/directory-history-cancel.txtar</summary>

```
mkdir source/tree/empty
cp content.txt source/tree/member
node-start alpha
node-start beta
pair alpha beta
retry-copy alpha beta warm-up
board-set alpha files source/tree
until alpha '"kind":"directory_reference"' history list --json
directory-probe alpha 0 0
u alpha history tag @1 --add source
u alpha history send @1 --to beta --json
stdout '"outcome":"success"'
u alpha history list -n 1 --json
stdout '"kind":"directory_reference"'
tree-wait beta source/tree
directory-probe alpha 1 1
directory-hold alpha true
u-async pending alpha send --to all -f $WORK/source/tree --request-id cancel-directory --json
directory-probe alpha 2 1
submission-cancel alpha cancel-directory
! u-wait pending
directory-probe alpha 2 1
directory-hold alpha false
u alpha send --to all -f $WORK/source/tree --json
stdout '"outcome":"success"'
directory-probe alpha 3 2
node-stop alpha
node-start alpha
u alpha history list --tag source --json
stdout '"kind":"directory_reference"'
u alpha history send @2 --to beta --json
stdout '"outcome":"success"'
```

</details>

## directory-invalid-manifest

**Directory manifests are validated through a real peer connection**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/directory-invalid-manifest' -v`

**目的**

Reject malformed manifests before receiver history or clipboard publication.


**流程**

1. Pair two isolated services and establish a normal transfer.
2. Send traversal, absolute, duplicate, orphan, hash, size, reserved-name and oversized manifests.

**期望**

- No directory history or directory clipboard is published for malformed content.

**不应**

- Treat a sender's completed write as proof of receiver publication.

<details><summary>脚本 testdata/directory-invalid-manifest.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta
retry-copy alpha beta warm-up
directory-attack alpha traversal
directory-attack alpha absolute
directory-attack alpha duplicate
directory-attack alpha orphan
directory-attack alpha hash
directory-attack alpha size
directory-attack alpha reserved
directory-attack alpha manifest-limit
! until beta '"kind":"directory"' history list --json
! exists beta/escape
```

</details>

## directory-lan-direct

**Explicit LAN Direct directory transfer**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/directory-lan-direct' -v`

**目的**

Exercise the production CLI and two services over the paired LAN path.


**流程**

1. Pair the services and set a small cross-network cap.
2. Send a directory to the selected device.
3. Verify the LAN receipt, downloaded tree and reference history.

**期望**

- One chunked file, one small file and an empty directory are published.
- The destination holds the received tree and history retains a reference.

**不应**

- Transfer the oversized payload through the ordinary peer clip path.

<details><summary>脚本 testdata/directory-lan-direct.txtar</summary>

```
[!lan] skip 'set UNIC_LAN_E2E=1 on a host with a private LAN interface'
mkdir source/project/empty
genfile rand source/project/chunked.bin 5242883
cp small.txt source/project/small.txt
node-start alpha
node-start beta
pair alpha beta
node-id beta TARGET
u alpha config set sync.cross_network_file_max_bytes 64
u alpha send --to $TARGET -f $WORK/source/project --json
stdout '"transport_route":"lan_direct"'
stdout '"receipt_stage":"remote_received"'
tree-equal source/project beta-downloads/Unic/project
u beta history list --json
stdout '"kind":"directory_reference"'
```

</details>

## directory-mixed-auto

**Mixed directory selections follow directory automatic policy**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/directory-mixed-auto' -v`

**目的**

Verify default whole-batch suppression and opt-in one-shot automatic send.


**流程**

1. Copy one file and one directory under the default policy.
2. Enable directory automatic sync and copy another directory.

**期望**

- No regular-file-only partial send occurs. Enabled automatic sync transfers a complete tree.

**不应**

- Replay a previously copied selection merely because a setting changes.

<details><summary>脚本 testdata/directory-mixed-auto.txtar</summary>

```
mkdir first/empty
mkdir second/empty
cp content.txt first/member
cp content.txt second/member
node-start alpha
node-start beta
pair alpha beta
retry-copy alpha beta warm-up
board-select alpha first content.txt
! tree-wait beta first
! board-wait beta files content.txt
until alpha '"kind":"directory_reference"' history list --json
directory-probe alpha 0 0
u alpha config set sync.directories.automatic true
u beta config set sync.directories.automatic true
! tree-wait beta first
board-set alpha files second
tree-wait beta second
directory-probe alpha 1 1
board-set alpha files second
directory-probe alpha 2 2
directory-probe beta 0 0
```

</details>

## directory-receive-race

**A late directory apply preserves a newer local copy**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/directory-receive-race' -v`

**目的**

Verify the final production adapter recheck after directory materialization.


**流程**

1. Hold only the fixture clipboard read after a received directory view exists.
2. Copy newer local text while the old directory apply waits.
3. Release the read and verify text, peer progress and directory lease cleanup.

**期望**

- The older directory never replaces the newer local text. The deferred view is released.

**不应**

- Use the system clipboard or claim native paste acceptance.

<details><summary>脚本 testdata/directory-receive-race.txtar</summary>

```
mkdir source/tree/empty
cp directory.txt source/tree/member
node-start alpha
node-start beta
pair alpha beta
retry-copy alpha beta warm-up
board-apply-gate beta hold
u alpha send --to all -f $WORK/source/tree --json
stdout '"outcome":"success"'
board-apply-gate beta wait
board-set beta text newer.txt
board-apply-gate beta release
board-wait beta text newer.txt
board-wait alpha text newer.txt
! tree-wait beta source/tree
received-dismiss-all beta
! directory-staging beta
```

</details>

## directory-roots-and-bounds

**Directory roots and resource bounds apply to the entire selection**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/directory-roots-and-bounds' -v`

**目的**

Preserve separate equal-name roots and reject unsupported or oversized selections.


**流程**

1. Send two distinct directories with the same display name plus a regular file.
2. Reject overlapping roots, reserved names, deep trees and excessive entry counts.
3. Disable automatic sync and explicitly resend within bounds.

**期望**

- Both equal-name roots retain their distinct contents. No source tree is modified.
- Invalid selections fail before remote partial publication.

**不应**

- Skip unsupported entries or bypass hard limits for explicit send.

<details><summary>脚本 testdata/directory-roots-and-bounds.txtar</summary>

```
mkdir left/project/empty
mkdir right/project/empty
cp first.txt left/project/member
cp second.txt right/project/member
node-start alpha
node-start beta
node-start gamma
pair alpha beta
pair alpha gamma
retry-copy alpha beta warm-up
retry-copy alpha gamma warm-up-gamma
u alpha send --to all -f $WORK/left/project $WORK/right/project $WORK/first.txt --json
stdout '"outcome":"success"'
tree-wait beta left/project
tree-wait beta right/project
tree-wait gamma left/project
tree-wait gamma right/project
directory-probe alpha 1 1
! u alpha send --to all -f $WORK/left $WORK/left/project --json
cp first.txt left/project/CON
! u alpha send --to all -f $WORK/left/project --json
rm left/project/CON
gen-tree deep 65 0
! u alpha send --to all -f $WORK/deep --json
gen-tree many 0 4097
! u alpha send --to all -f $WORK/many --json
u alpha config set sync.automatic false
u alpha send --to all -f $WORK/left/project --json
stdout '"outcome":"success"'
tree-wait beta left/project
cmp left/project/member first.txt
cmp right/project/member second.txt
```

</details>

## directory-source-and-recovery

**Directory preparation detects source changes and recovers owned staging**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/directory-source-and-recovery' -v`

**目的**

Exercise source mutation and process death at deterministic production seams.


**流程**

1. Pause after scanning, mutate a member, resume and reject the changed source.
2. Pause at a file read with owned staging allocated, kill and restart the service.

**期望**

- Source mutation returns source_changed and publishes no partial directory.
- Restart removes only owned transient staging and does not replay the old send.

**不应**

- Delete the source tree or leave a cancelled preparation holding staging.

<details><summary>脚本 testdata/directory-source-and-recovery.txtar</summary>

```
mkdir source/tree/empty
cp first.txt source/tree/member
node-start alpha
node-start beta
pair alpha beta
retry-copy alpha beta warm-up
directory-hold alpha snapshot
u-async mutate alpha send --to all -f $WORK/source/tree --request-id mutate-directory --json
directory-probe alpha 1 1
cp second.txt source/tree/member
directory-hold alpha false
! u-wait mutate
u alpha dev submission mutate-directory
stdout 'source_changed'
! directory-staging alpha
directory-hold alpha file
u-async crash alpha send --to all -f $WORK/source/tree --request-id crash-directory --json
directory-probe alpha 2 2
sleep 200ms
directory-staging alpha
node-stop alpha KILL
! u-wait crash
node-start alpha
! directory-staging alpha
! until beta '"kind":"directory"' history list --json
cmp source/tree/member second.txt
```

</details>

## directory-source-metadata

**Directory capture and preparation retain source application metadata**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/directory-source-metadata' -v`

**目的**

Verify provenance when deferred directory references become transferable snapshots.


**流程**

1. Capture a directory with an application icon and explicitly send its history record.
2. Restart the receiver and verify the source metadata remains available.
3. Enable automatic directory sending and recopy a changed tree with another application.

**期望**

- Source application identity and PNG survive explicit directory preparation and receipt.
- Automatic preparation preserves the new source identity without reusing a stale icon.

**不应**

- Lose provenance during preparation or remove directory copy-action detection.

<details><summary>脚本 testdata/directory-source-metadata.txtar</summary>

```
mkdir source/tree/empty
cp content.txt source/tree/member.txt
node-start alpha
node-start beta
pair alpha beta
retry-copy alpha beta warm-up
board-set alpha source app.json files source/tree
until alpha '"kind":"directory_reference"' history list -n 1 --json
u alpha history list -n 1 --json
stdout '"identifier":"org.example.Editor"'
! tree-wait beta source/tree
u alpha history send @1 --to all --json
stdout '"outcome":"success"'
tree-wait beta source/tree
u beta history list -n 1 --json
stdout '"kind":"directory"'
stdout '"identifier":"org.example.Editor"'
stdout '"icon_png":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGNQcGj4DwADRAHgMqq/hAAAAABJRU5ErkJggg=="'
node-stop beta
node-start beta
u beta history list -n 1 --json
stdout '"identifier":"org.example.Editor"'
retry-copy alpha beta warm-up-after-restart
u alpha config set sync.directories.automatic true
cp changed.txt source/tree/member.txt
board-set alpha source no-icon.json files source/tree
tree-wait beta source/tree
u beta history list -n 1 --json
stdout '"kind":"directory"'
stdout '"identifier":"org.example.NoIcon"'
! stdout '"icon_png"'
cp content.txt source/tree/member.txt
board-set alpha source app.json files source/tree
tree-wait beta source/tree
u beta history list -n 1 --json
stdout '"identifier":"org.example.Editor"'
stdout '"icon_png":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGNQcGj4DwADRAHgMqq/hAAAAABJRU5ErkJggg=="'
```

</details>

## file-cache-boundary

**Cache cleanup cannot escape the managed directory**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/file-cache-boundary' -v`

**目的**

Exercise cleanup after a cache directory becomes a symlink.


**流程**

1. Receive a default-cache file and stop its daemon.
2. Replace that payload directory with a symlink to unrelated files.
3. Age the cache entry and restart cleanup.

**期望**

- Cleanup never deletes the symlink target or a familiar-prefix directory.
- The real cached payload remains in its moved directory.

**不应**

- A stored cache ID grants deletion authority over an external symlink target.

<details><summary>脚本 testdata/file-cache-boundary.txtar</summary>

```
node-start alpha
node-start beta managed-cache
pair alpha beta
genfile rand payload.bin 100
board-set alpha files payload.bin
board-wait beta files payload.bin
file-path beta CACHED
u beta dev copy release
u beta config set history.retention_days 1
node-stop beta
history-age beta 172800
cache-link beta $CACHED
node-start beta
sleep 1s
cmp outside/keep.txt keep.txt
cmp moved-payload/payload.bin payload.bin
exists beta/inbox/clip-user/keep.txt
```

</details>

## file-cache-retention

**Unified cleanup deletes managed files with history**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/file-cache-retention' -v`

**目的**

Verify history count cleanup releases managed payloads and honors tags.


**流程**

1. Receive files with cleanup disabled and protect a tagged file.
2. Release clipboard holders and enable a count limit.
3. Remove the excluded tag and verify physical deletion.

**期望**

- Both file content and its history survive while excluded.
- Cleanup deletes eligible file history and its unheld payload.

**不应**

- File-only cleanup leaves unavailable history records.

<details><summary>脚本 testdata/file-cache-retention.txtar</summary>

```
node-start alpha
node-start beta managed-cache
pair alpha beta
u beta config set history.auto_cleanup false
genfile rand protected.bin 100
board-set alpha files protected.bin
board-wait beta files protected.bin
file-path beta PROTECTED
u beta h tag @1 --add keep
u beta dev copy release-protected
retry-copy alpha beta ready-for-second
genfile rand old.bin 110
board-set alpha files old.bin
board-wait beta files old.bin
file-path beta OLD
u beta dev copy release-old
until beta '"size":110,[^}]*"held":false' dev cache --json
u beta config set history.excluded_tags '["keep"]'
u beta config set history.max_items 1
u beta config set history.auto_cleanup true
! file-wait $OLD
cmp $PROTECTED protected.bin
u beta h list --json
! stdout '"available":false'
stdout keep
node-stop beta
node-start beta
cmp $PROTECTED protected.bin
u beta config set history.excluded_tags '[]'
! file-wait $PROTECTED
u beta h list --json
! stdout '"kind":"files"'
```

</details>

## file-cache-scope

**File cache and receive ownership**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/file-cache-scope' -v`

**目的**

Verify cleanup and ownership boundaries for managed and user-owned files.


**流程**

1. Clear interrupted Engine writes and receive files into the legacy managed cache.
2. Change to a custom receive directory and delete its history.
3. Restart with cleanup enabled and compare the custom files.

**期望**

- Startup reclaims private staging files and leaves unrelated paths intact.
- Managed files remain available through their history references after restart.
- Custom receives ignore the default quota and survive history deletion and restart.

**不应**

- Cleanup follows a symlink or deletes files outside the default directory.
- A custom receive becomes an owned history copy.

<details><summary>脚本 testdata/file-cache-scope.txtar</summary>

```
exec printf reset
cp stdout reset.txt
# Simulate interrupted Engine-owned temporary writes before startup.
mkdir alpha/inbox/unic-content-dead
mkdir alpha/inbox/unic-recv/clip-dead
mkdir alpha/inbox/holiday-photos
cp reset.txt alpha/inbox/holiday-photos/keep.txt
mkdir outside
cp reset.txt outside/keep.txt
symlink alpha/inbox/unic-content-link -> $WORK/outside
symlink alpha/inbox/unic-content-dead/link -> $WORK/outside
node-start alpha
! exists alpha/inbox/unic-content-dead
! exists alpha/inbox/unic-recv/clip-dead
cmp alpha/inbox/holiday-photos/keep.txt reset.txt
cmp outside/keep.txt reset.txt
node-stop alpha KILL
mkdir alpha/inbox/unic-content-interrupted
mkdir alpha/inbox/unic-recv/clip-interrupted
node-start alpha
! exists alpha/inbox/unic-content-interrupted
! exists alpha/inbox/unic-recv/clip-interrupted
cmp alpha/inbox/holiday-photos/keep.txt reset.txt
cmp outside/keep.txt reset.txt
node-start beta managed-cache
pair alpha beta
genfile rand one.bin 100
board-set alpha files one.bin
board-wait beta files one.bin
file-path beta ONE
genfile rand two.bin 110
board-set alpha files two.bin
board-wait beta files two.bin
cmp $ONE one.bin
file-path beta TWO
node-stop beta KILL
node-start beta
cmp $TWO two.bin
u beta h list --json
! stdout '"available":false'
mkdir custom
u beta config set storage.inbox '"'$WORK'/custom"'
node-stop beta
node-start beta
until alpha 'online' device list
retry-copy alpha beta custom-ready
genfile rand custom.bin 200
board-set alpha files custom.bin
board-wait beta files custom.bin
file-path beta CUSTOM
cmp $CUSTOM custom.bin
u beta h delete @1 -y
cmp $CUSTOM custom.bin
u beta dev copy clear
node-stop beta
node-start beta
cmp $CUSTOM custom.bin
u beta config set storage.inbox '""'
node-stop beta
node-start beta
cmp $CUSTOM custom.bin
u beta config --json
stdout '"scope":"default_directory_only"'
```

</details>

## file-path-tags

**File path classification**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/file-path-tags' -v`

**目的**

Verify Unix and Windows path syntax through clipboard capture and history.


**流程**

1. Copy Unix and Windows paths, then copy similar text and URLs.
2. Disable the path rule and copy new paths before and after restarting the service.

**期望**

- Paths receive builtin:path alongside builtin:text and can be filtered by tag.
- The setting takes effect after restart. Existing tags and other default rules remain active.

**不应**

- Tag URLs, MIME types, incomplete UNC paths, unclosed quotes, text containing paths, or multiple lines as a path.

<details><summary>脚本 testdata/file-path-tags.txtar</summary>

```
node-start alpha
until alpha '^startup-probe$' dev paste

board-set alpha text unix.txt
until alpha '"total_bytes":37[,}]' h list -n 1 --json
stdout '"tags":\["builtin:path","builtin:text"\]'
board-set alpha text home.txt
until alpha '"total_bytes":21[,}]' h list -n 1 --json
stdout '"tags":\["builtin:path","builtin:text"\]'
board-set alpha text unix-relative.txt
until alpha '"total_bytes":16[,}]' h list -n 1 --json
stdout '"tags":\["builtin:path","builtin:text"\]'
board-set alpha text windows-relative.txt
until alpha '"total_bytes":19[,}]' h list -n 1 --json
stdout '"tags":\["builtin:path","builtin:text"\]'
board-set alpha text windows-quoted.txt
until alpha '"total_bytes":33[,}]' h list -n 1 --json
stdout '"tags":\["builtin:path","builtin:text"\]'
board-set alpha text windows-slash.txt
until alpha '"total_bytes":21[,}]' h list -n 1 --json
stdout '"tags":\["builtin:path","builtin:text"\]'
board-set alpha text unc.txt
until alpha '"total_bytes":36[,}]' h list -n 1 --json
stdout '"tags":\["builtin:path","builtin:text"\]'
board-set alpha text unc-slash.txt
until alpha '"total_bytes":15[,}]' h list -n 1 --json
stdout '"tags":\["builtin:path","builtin:text"\]'

board-set alpha text url.txt
until alpha '"total_bytes":32[,}]' h list -n 1 --json
stdout '"tags":\["builtin:link","builtin:text"\]'
board-set alpha text file-uri.txt
until alpha '"total_bytes":23[,}]' h list -n 1 --json
stdout '"tags":\["builtin:text"\]'
board-set alpha text prose.txt
until alpha '"total_bytes":24[,}]' h list -n 1 --json
stdout '"tags":\["builtin:text"\]'
board-set alpha text mime-type.txt
until alpha '"total_bytes":11[,}]' h list -n 1 --json
stdout '"tags":\["builtin:text"\]'
board-set alpha text incomplete-unc.txt
until alpha '"total_bytes":9[,}]' h list -n 1 --json
stdout '"tags":\["builtin:text"\]'
board-set alpha text two-paths.txt
until alpha '"total_bytes":18[,}]' h list -n 1 --json
stdout '"tags":\["builtin:text"\]'
board-set alpha text unclosed-quote.txt
until alpha '"total_bytes":22[,}]' h list -n 1 --json
stdout '"tags":\["builtin:text"\]'

u alpha config apply $WORK/disabled.toml
board-set alpha text before-restart.txt
until alpha '"total_bytes":23[,}]' h list -n 1 --json
stdout '"tags":\["builtin:path","builtin:text"\]'
node-stop alpha
node-start alpha
board-set alpha text after-restart.txt
until alpha '"total_bytes":26[,}]' h list -n 1 --json
stdout '"tags":\["builtin:text"\]'
board-set alpha text version.txt
until alpha '"total_bytes":7[,}]' h list -n 1 --json
stdout '"tags":\["builtin:text","builtin:version"\]'
u alpha h list --tag builtin:path -n 1 --json
stdout '"total_bytes":23[,}]'
stdout '"tags":\["builtin:path","builtin:text"\]'
```

</details>

## file-size-policy

**Cross-network file limit and user-managed receives**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/file-size-policy' -v`

**目的**

Exercise file transfer admission, local history and audit through paired daemons.


**流程**

1. Receive a file of exactly 100 MiB.
2. Expire the received history item and verify the downloaded file remains.
3. Copy an oversized file, a multi-file batch and a directory.
4. Lower the receive limit and reject a smaller sender-accepted file.

**期望**

- The default is 104857600 bytes and an exact-size file transfers in full.
- Each oversized copy stays in local history and has a redacted audit reason.
- The old settings map to 100 MiB and 4 GiB with deprecation warnings.

**不应**

- A sender can override the receiver limit.

<details><summary>脚本 testdata/file-size-policy.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta
u alpha config --json
stdout '"cross_network_file_max_bytes":104857600'
stdout '"max_bytes":4294967296'
stdout '"deprecation_warnings":\['
logs alpha 'limits.max_file_bytes'
logs alpha 'file_cache.max_bytes'
genfile rand exact.bin 104857600
board-set alpha files exact.bin
board-wait beta files exact.bin
u beta config --json
stdout '"resolved_inbox":"[^"]*/beta-downloads/Unic"'
file-path beta SAVED
u beta h expire @1 1s
until beta '^\[\]$' h list --json
cmp $SAVED exact.bin
genfile rand over.bin 104857601
board-set alpha files over.bin
until alpha '"total_bytes":104857601' h list --json
! board-wait beta files over.bin
audit-file-blocked alpha 1
! stdout 'over.bin|/beta-downloads/'
u beta config set sync.cross_network_file_max_bytes '"1MiB"'
genfile rand rejected.bin 1048577
board-set alpha files rejected.bin
! board-wait beta files rejected.bin
u alpha config set sync.cross_network_file_max_bytes 100
u alpha config set sync.directories.automatic true
genfile rand one.bin 60
genfile rand two.bin 61
board-select alpha one.bin two.bin
until alpha '"total_bytes":121' h list --json
audit-file-blocked alpha 2
! stdout 'one.bin|two.bin'
mkdir tree
cp one.bin tree/one.bin
cp two.bin tree/two.bin
board-set alpha files tree
until alpha '"kind":"directory_reference"' h list --json
audit-file-blocked alpha 3
! stdout 'tree/|one.bin|two.bin'
! tree-wait beta tree
u beta h list --json
! stdout '"kind":"files"|"kind":"directory"'
```

</details>

## history-auto-cleanup

**Unified history cleanup and tag exclusions**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/history-auto-cleanup' -v`

**目的**

Verify default favorite protection, live cleanup, restart, and removed file settings.


**流程**

1. Disable cleanup and create tagged and untagged local history.
2. Enable a count limit and protect one tag.
3. Restart and remove tag protection.
4. Check count and age cleanup on a fresh profile with a favorite and an ordinary record.

**期望**

- Excluded history survives; oldest eligible records disappear.
- Favorites survive by default; an explicitly empty exclusion list removes protection.
- Zero count means unlimited; removed file keys are rejected.

**不应**

- Cleanup resumes while disabled or an excluded record is counted.

<details><summary>脚本 testdata/history-auto-cleanup.txtar</summary>

```
node-start alpha
u alpha config set history.auto_cleanup false
u alpha config set history.max_items 1
u alpha dev copy protected-one
u alpha h tag @1 --add keep
exec curl -sf --unix-socket $WORK/.alpha.sock http://unic/v1/history/tags
stdout keep
u alpha dev copy ordinary-two
u alpha dev copy ordinary-three
u alpha h show @3
stdout protected-one
u alpha h show @2
stdout ordinary-two
u alpha h show @1
stdout ordinary-three
u alpha config set history.excluded_tags '["keep", "other"]'
u alpha config set history.auto_cleanup true
u alpha h show @2
stdout protected-one
u alpha h show @1
stdout ordinary-three
! u alpha h show @3
node-stop alpha
node-start alpha
u alpha h show @2
stdout protected-one
u alpha h show @1
stdout ordinary-three
u alpha config set history.excluded_tags '[]'
u alpha h show @1
stdout ordinary-three
! u alpha h show @2
u alpha config set history.max_items 0
u alpha dev copy unlimited-four
u alpha h show @2
stdout ordinary-three
u alpha h show @1
stdout unlimited-four
! u alpha config set file_cache.retention_hours 1
! u alpha config set file_cache.auto_cleanup true
u alpha config --json
! stdout retention_hours
! stdout default_ttl_days
u alpha config set history.auto_cleanup false
u alpha config set history.retention_days 1
node-stop alpha
history-age alpha 172800
node-start alpha
u alpha h show @1
stdout unlimited-four
u alpha config set history.auto_cleanup true
! u alpha h show @1

node-start beta
u beta dev copy default-favorite
u beta h tag @1 --add favorite
u beta dev copy ordinary-history
u beta config set history.max_items 1
u beta h show @2
stdout default-favorite
u beta h show @1
stdout ordinary-history
node-stop beta
history-age beta 15638400
node-start beta
u beta h show @1
stdout default-favorite
! u beta h show @2
u beta config set history.excluded_tags '[]'
! u beta h show @1
node-stop beta
node-start beta
u beta config --json
stdout '"excluded_tags":[[:space:]]*\[\]'
```

</details>

## history-cache-quota

**Unified cleanup enforces the shared storage budget**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/history-cache-quota' -v`

**目的**

Verify disabled cleanup and excluded tags block capacity reclamation.


**流程**

1. Fill most of the storage budget with protected history and release a cached file's clipboard holder.
2. Enable cleanup while excluding the retained record's tag.
3. Remove the exclusion and resend the rejected batch.

**期望**

- Disabled cleanup and tag exclusions each preserve the first file and record.
- Removing the exclusion permits coupled record/file deletion and new admission.

**不应**

- Quota reclamation bypasses the unified switch or tag exclusions.

<details><summary>脚本 testdata/history-cache-quota.txtar</summary>

```
node-start alpha
node-start beta managed-cache
u beta config set storage.max_bytes '"1GiB"'
u beta config set history.excluded_tags '["budget-filler"]'
u beta config set history.auto_cleanup false
node-stop beta
# Leave 150 bytes of the shared budget for the managed receive cache.
history-budget-fill beta 1073741674
node-start beta
pair alpha beta
genfile rand first.bin 100
board-set alpha files first.bin
board-wait beta files first.bin
file-path beta FIRST
u beta h tag @1 --add keep
u beta dev copy -f $FIRST
u beta dev cache --json
stdout '"stored_bytes":100'
u beta dev copy release
until beta '"size":100,[^}]*"held":false' dev cache --json
retry-copy alpha beta reset-off
genfile rand next.bin 110
board-set alpha files next.bin
! board-wait beta files next.bin
cmp $FIRST first.bin
u beta h list --tag keep --json
stdout keep
u beta config set history.excluded_tags '["budget-filler","keep"]'
u beta config set history.auto_cleanup true
retry-copy alpha beta reset-protected
board-set alpha files next.bin
! board-wait beta files next.bin
cmp $FIRST first.bin
u beta h list --tag keep --json
stdout keep
u beta config set history.excluded_tags '["budget-filler"]'
retry-copy alpha beta reset-eligible
board-set alpha files next.bin
board-wait beta files next.bin
! file-wait $FIRST
u beta h list --tag keep --json
! stdout keep
u beta h list --tag budget-filler --json
stdout budget-filler
```

</details>

## history-restore-sync

**History restore sync policy**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/history-restore-sync' -v`

**目的**

Restore stored content without duplicate local history.


**流程**

1. Create stored text, change the clipboard, and restore it.
2. Enable restore sync and repeat with automatic sending off.

**期望**

- Default restore affects only the local clipboard.
- Enabled restore updates the peer while automatic sending is off.

**不应**

- Restoring history creates a duplicate local record.
- Restore bypasses the global pause.

<details><summary>脚本 testdata/history-restore-sync.txtar</summary>

```
exec printf first
cp stdout first.txt
exec printf second
cp stdout second.txt
node-start alpha
node-start beta
pair alpha beta
u alpha dev copy first
board-wait beta text first.txt
u alpha dev copy second
board-wait beta text second.txt
u alpha h use @2
board-wait alpha text first.txt
! board-wait beta text first.txt
u alpha h list -n 10 --json
! stdout '"id".*"id".*"id"'
u alpha config set sync.on_restore true
u alpha config set sync.automatic false
u alpha h use @2 --request-id repeated --json
stdout '"local_applied":true'
board-wait beta text first.txt
u beta config set sync.automatic false
board-set beta text changed.txt
u alpha h use @2 --request-id repeated --json
! board-wait beta text first.txt
u alpha h list --json
! stdout '"id".*"id".*"id"'
u alpha config set sync.enabled false
u alpha h use @1
board-wait alpha text second.txt
! board-wait beta text second.txt
```

</details>

## host-received-files

**Host-owned custom receive files**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/host-received-files' -v`

**目的**

Verify stream storage and opaque host references through real daemons.


**流程**

1. Start a custom receiver with an explicit application storage budget.
2. Remove its destination and verify failure does not fall back to default storage.
3. Restore the directory, receive a file, and read and apply it after restart.
4. Expire its history and compare the user-owned file bytes.

**期望**

- Failed host storage publishes no file history or clipboard content.
- Custom files use opaque persistent references without owned history blobs.
- File bytes survive restart, history expiry, and clipboard lease release.

**不应**

- Engine treats the host reference as a local filesystem path.
- Default cache quota rejects a host-managed file or cleanup deletes it.

<details><summary>脚本 testdata/host-received-files.txtar</summary>

```
mkdir custom
node-start alpha
node-start beta
pair alpha beta
u beta config set storage.max_bytes '"1GiB"'
u beta config set storage.inbox '"'$WORK'/custom"'
node-stop beta
node-start beta
retry-copy alpha beta store-ready
mv custom unavailable
retry-copy alpha beta unavailable-ready
genfile rand rejected.bin 100
board-set alpha files rejected.bin
! board-wait beta files rejected.bin
! until beta '"kind":"files"' h list --json
u beta dev cache --json
stdout '"stored_bytes":0'
stdout '"files":\[\]'
mv unavailable custom
genfile rand accepted.bin 110
board-set alpha files accepted.bin
board-wait beta files accepted.bin
file-path beta SAVED
external-ref beta
u beta h show @1 --part 0
cp stdout read-before.bin
cmp read-before.bin accepted.bin
node-stop beta
node-start beta
u beta h show @1 --part 0
cp stdout read-after.bin
cmp read-after.bin accepted.bin
u beta h use @1 --json
stdout '"local_applied":true'
board-wait beta files accepted.bin
u beta h show @1 --json
! stdout 'desktop-received:'
u beta h expire @1 1s
sleep 2s
! until beta '"kind":"files"' h list --json
cmp $SAVED accepted.bin
u beta dev copy release
cmp $SAVED accepted.bin
u beta dev cache --json
stdout '"stored_bytes":0'
stdout '"custom_destination":true'
```

</details>

## interactive-device-pairing

**终端交互式设备配对全流程（出码端原地审批、加入端六位码/票据、事后审批、拒绝与安全边界）**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/interactive-device-pairing' -v`

**目的**

验证真实 CLI 在终端下两端均可原地核对完整 8 组指纹完成配对，并覆盖 unic pair、票据交互、device approve、拒绝及安全防误触。


**流程**

1. 出码端（TTY `unic pair` 选 1）与加入端（TTY `unic pair <code>`）双端交互配对；修改待批准关联验证重审后双端原地输入 y 完成连通。
2. 离线票据（`unic device addr` + TTY `unic device add <ticket>`）交互配对；出码端用无参 TTY `unic device approve` 交互审批完成连通。
3. 交互确认中输入 r 直接拒绝并清理 pending 请求。
4. 常驻服务上的加入端验证等待超时。再验证回车、中断和管道输入 y 不自动批准。

**期望**

- 出码端在 TTY 下原地展示对端请求与完整 8 组指纹，按 y 后等待连通并退出 0。
- 加入端（六位码与票据）均原地展示完整 8 组指纹，待批准关联变化后要求重新确认，连通后退出 0。
- 无参 TTY `unic device approve` 展示完整指纹并交互批准，无需手抄 ID 和指纹。
- 按 r 拒绝请求并退出 0，pending 列表不再包含该请求。
- 直接回车或中断只结束交互（退出 4）；管道输入 y 走非交互路径，不批准请求。

**不应**

- 收到配对码或仅单侧按 y 后立即报告成功。
- 在用户核对指纹前授权关联。

<details><summary>脚本 testdata/interactive-device-pairing.txtar</summary>

```
[windows] skip 'requires a Unix PTY'

rendezvous-start
node-start issuer
node-define joiner

# 1. Two-sided interactive pairing via `unic pair` (issuer wizard + joiner code + revision conflict)
u-async code issuer TTY pair
u-input code 'Choice \[1\]:' ''
u-grab code '(?m)^(\d{3} \d{3})$' code.txt
u-async join joiner TTY pair @code.txt
u-input join '\[y\] Approve\s+\[r\] Reject\s+\[n\] Later'
u-input code '\[y\] Approve\s+\[r\] Reject\s+\[n\] Later'
u-async binding joiner device list --json
u-grab binding '"paths":\[\{"id":"([a-z0-9]+)"' binding.txt
u-grab binding '"state":"pending".*?"revision":([0-9]+)' revision.txt
u-wait binding
stdout '"peers":\[\],"pending":\[\{'
u-async change joiner device path policy @binding.txt @revision.txt --text send_only
u-wait change
u-async fingerprint issuer device list
u-grab fingerprint '([0-9A-F]{4}(?: [0-9A-F]{4}){3}) [0-9A-F]{4}(?: [0-9A-F]{4}){3}' fp1.txt
u-grab fingerprint '[0-9A-F]{4}(?: [0-9A-F]{4}){3} ([0-9A-F]{4}(?: [0-9A-F]{4}){3})' fp2.txt
u-input join @fp1.txt
u-input join @fp2.txt y
u-input join '(?s)Pairing request changed.*\[y\] Approve'
u joiner device list --json
stdout '"peers":\[\],"pending":\[\{'
u-input join 'Pairing request changed' y
u-input join 'Approved on this device'
u-input code @fp1.txt
u-input code @fp2.txt y
u-wait code
stdout 'approved: connected to joiner'
u-wait join
stdout 'approved: connected to issuer'
service-gone joiner

# 2. Ticket interactive pairing + interactive `unic device approve` (no args)
node-define ticketjoiner
u issuer device addr
cp stdout issuer.ticket
u-async tjoin ticketjoiner TTY device add @issuer.ticket
u-input tjoin '\[y\] Approve\s+\[r\] Reject\s+\[n\] Later' y
u-input tjoin 'Approved on this device'
until issuer '[0-9A-F]{4} [0-9A-F]{4}' device list
u-async tapprove issuer TTY device approve
u-input tapprove '\[y\] Approve\s+\[r\] Reject\s+\[n\] Later' y
u-wait tapprove
stdout 'approved: connected to ticketjoiner'
u-wait tjoin
stdout 'approved: connected to issuer'
service-gone ticketjoiner

# 3. Interactive reject with [r]
node-define rejecter
u-async code-rej issuer device add
u-grab code-rej '(?m)^(\d{3} \d{3})$' code.txt
u-async rej rejecter TTY device add @code.txt
u-input rej '\[y\] Approve\s+\[r\] Reject\s+\[n\] Later' r
u-wait rej
stdout 'rejected issuer'
service-gone rejecter
u rejecter device list --json
stdout '"peers":\[\],"pending":\[\]'

# 4. Persistent joiner timeout after local approval
node-start persistent
u-async code2 issuer device add
u-grab code2 '(?m)^(\d{3} \d{3})$' code.txt
u-async wait persistent TTY ENV:UNIC_E2E_PAIRING_WINDOW_MS=3000 device add @code.txt --backend builtin.tailcat
u-input wait '\[y\] Approve\s+\[r\] Reject\s+\[n\] Later' y
u-input wait 'Approved on this device'
! u-wait wait
stderr 'approved on this device; pairing did not connect within'
stderr 'exit status 4'
u persistent device list --json
stdout '"state":"authorized"'

# 5. Enter, Ctrl+C, and piped y never approve
node-define decline
u-async code3 issuer device add
u-grab code3 '(?m)^(\d{3} \d{3})$' code.txt
u-async decline decline TTY device add @code.txt
u-input decline '\[y\] Approve\s+\[r\] Reject\s+\[n\] Later' ''
! u-wait decline
stderr 'pairing cancelled before local approval'
stderr 'exit status 4'
service-gone decline
u decline device list --json
stdout '"peers":\[\],"pending":\[\{'

u-async interrupt-code issuer device add
u-grab interrupt-code '(?m)^(\d{3} \d{3})$' code.txt
u-async interrupt decline TTY device add @code.txt
u-input interrupt '\[y\] Approve\s+\[r\] Reject\s+\[n\] Later'
u-kill interrupt INT
! u-wait interrupt
stderr 'pairing cancelled before local approval'
stderr 'exit status 4'
service-gone decline

node-start unattended
u-async code4 issuer device add
u-grab code4 '(?m)^(\d{3} \d{3})$' code.txt
u-async unattended unattended PIPE:y device add @code.txt
u-wait unattended
! stderr '\[y\] Approve'
u unattended device list --json
stdout '"peers":\[\],"pending":\[\{'
```

</details>

## optional-classification

**Optional content classification**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/optional-classification' -v`

**目的**

Verify opt-in tags on clipboard capture and peer receipt through real service processes.


**流程**

1. Pair two fresh nodes and copy a complete email address.
2. Save the four opt-in rules on one node and verify the pending restart.
3. Restart that node, copy valid and invalid examples, and filter history by tag.
4. Disable email classification, restart, and check new and existing records.

**期望**

- Valid email receives its tag by default. Other valid text receives its selected tags.
- Peers classify new records with their own settings.

**不应**

- Enable opt-in rules by default, accept malformed input, or rewrite existing tags.

<details><summary>脚本 testdata/optional-classification.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta

board-set alpha text default-email.txt
board-wait beta text default-email.txt
until alpha '^default@163\.com$' h show @1
u alpha h show @1 --json
stdout '"builtin:text"'
stdout '"builtin:email"'

u alpha config apply $WORK/enabled.toml
u alpha config --json
stdout 'plugins.settings'
! u alpha config apply $WORK/unknown.toml
stderr 'unknown optional classification tag'
! u alpha config apply $WORK/duplicate.toml
stderr 'duplicate optional classification tag'

board-set alpha text pending-email.txt
board-wait beta text pending-email.txt
until alpha '"pending"' h show @1
u alpha h show @1 --json
stdout '"builtin:email"'
! stdout '"builtin:json"'
node-stop alpha
node-start alpha
until alpha 'online' device list
until beta 'online' device list
u alpha config --json
! stdout 'plugins.settings'

board-set alpha text json-email.txt
board-wait beta text json-email.txt
until alpha '"contact"' h show @1
u alpha h show @1 --json
stdout '"builtin:email"'
stdout '"builtin:json"'
until beta '"contact"' h show @1
u beta h show @1 --json
stdout '"builtin:email"'
! stdout '"builtin:json"'

board-set beta text email.txt
board-wait alpha text email.txt
until alpha 'Contact fixture@163\.com or fixture@hotmail\.com' h show @1
u alpha h show @1 --json
stdout '"origin":"remote_device"'
stdout '"builtin:email"'
! stdout '"builtin:json"'
u alpha h action @1 host.open/email
stdout '"value":"mailto:fixture@163.com"'

board-set alpha text csv.txt
until alpha '^Name,Value$' h show @1
u alpha h show @1 --json
stdout '"builtin:table_text"'

board-set alpha text tsv.txt
until alpha '^First\s+Second$' h show @1
u alpha h show @1 --json
stdout '"builtin:table_text"'

board-set alpha text ipv6.txt
until alpha '^2001:db8::1$' h show @1
u alpha h show @1 --json
stdout '"builtin:ipv6"'

board-set alpha text date.txt
until alpha '^2028-02-29$' h show @1
u alpha h show @1 --json
stdout '"builtin:date"'

board-set alpha text malformed-date.txt
until alpha '^2026-02-29$' h show @1
u alpha h show @1 --json
! stdout '"builtin:date"'

board-set alpha text malformed-table.txt
until alpha '^Ragged,Table$' h show @1
u alpha h show @1 --json
! stdout '"builtin:table_text"'

board-set alpha text malformed-json.txt
until alpha 'trailing text' h show @1
u alpha h show @1 --json
! stdout '"builtin:json"'

board-set alpha text ipv4.txt
until alpha '^192\.0\.2\.1$' h show @1
u alpha h show @1 --json
stdout '"builtin:ipv4"'
! stdout '"builtin:ipv6"'

board-set alpha text unsupported.txt
until alpha '^@163\.com  @hotmail\.com$' h show @1
u alpha h show @1 --json
! stdout '"builtin:(email|email_domain)"'

board-set alpha text excluded.txt
until alpha '^192\.0\.2\.0/24$' h show @1
u alpha h show @1 --json
! stdout '"builtin:(ipv4|ipv6|network_prefix|code)"'

u alpha config apply $WORK/email-disabled.toml
node-stop alpha
node-start alpha
board-set alpha text disabled-email.txt
until alpha '^disabled@163\.com$' h show @1
u alpha h show @1 --json
! stdout '"builtin:email"'
u alpha h list --tag builtin:email --json
stdout '"builtin:email"'
u alpha h list --tag builtin:json --json
stdout '"builtin:json"'

board-set alpha text array.txt
until alpha '^\[1,2\]$' h show @1
u alpha h show @1 --json
stdout '"builtin:json"'
```

</details>

## pair-and-sync-text

**两台设备配对批准后，文本双向同步**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/pair-and-sync-text' -v`

**目的**

验证最基本的交付路径：全新的两个 unicd 经完整地址配对、双方批准后互通，且批准前不通。


**流程**

1. 启动 alpha 和 beta 两个全新节点，各自使用独立的状态目录和目录剪贴板。
2. beta 用 alpha 的完整地址发起配对；两边都出现待批准请求。
3. 批准前，在 alpha 复制一段文本，等待一会儿，beta 的剪贴板不应出现它。
4. 两边各自批准，互相显示 online。
5. 在 alpha 复制文本，等 beta 剪贴板收到；再在 beta 复制文本，等 alpha 收到。
6. 查看接收方历史里这两条的来源。

**期望**

- 两端的待批准请求里指纹完全一致（pair 命令逐字核对）。
- 批准后 peers 显示对方 online。
- beta 的剪贴板内容等于 alpha 复制的文本，反向同理。
- 接收方历史里该条目的来源是发送方的设备名（alpha 或 beta）。

**不应**

- 批准之前 beta 收到 alpha 的任何内容。

<details><summary>脚本 testdata/pair-and-sync-text.txtar</summary>

```
node-start alpha
node-start beta

pair alpha beta request

# 请求已发出但没有批准：内容不能流动。
board-set alpha text before.txt
sleep 3s
! board-wait beta text before.txt
! until beta 'before' h list

pair alpha beta approve

board-set alpha text from-alpha.txt
board-wait beta text from-alpha.txt
until beta 'alpha\s+\d+B' h list

board-set beta text from-beta.txt
board-wait alpha text from-beta.txt
until alpha 'beta\s+\d+B' h list
```

</details>

## peer-device-information

**Exchange peer device information and retain it across an offline restart**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/peer-device-information' -v`

**目的**

Verify the normal device list reports metadata only after mutual approval.


**流程**

1. Start two services against the local pairing code service and join by code.
2. Inspect both pending lists before approving, then approve on both sides.
3. Read device information in JSON and text on both ends.
4. Stop one peer, restart the other service and inspect its offline record.
5. Unpair the offline peer and restart again.

**期望**

- Both paired devices report the computer category and the service operating system.
- The offline record preserves device information across restart until unpair.

**不应**

- A pending request or a revoked record exposes peer device information.

<details><summary>脚本 testdata/peer-device-information.txtar</summary>

```
rendezvous-start
node-start alpha
node-start beta
node-id beta BETA

u-async invite alpha device add
u-grab invite '(?m)^(\d{3} \d{3})$' code.txt
u-async join beta device add @code.txt
until alpha '"pending":\[\{' device list --json
! stdout '"device_info"'
until beta '"pending":\[\{' device list --json
! stdout '"device_info"'

pair alpha beta decide
u-wait join
until alpha '"device_info":\{' device list --json
stdout '"kind":"computer"'
stdout '"os":"(windows|macos|linux)"'
until beta '"device_info":\{' device list --json
stdout '"kind":"computer"'
stdout '"os":"(windows|macos|linux)"'
u beta device list
stdout '(?i)computer'
stdout 'Windows|macOS|Linux'

node-stop beta
node-stop alpha
node-start alpha
u alpha device list --json
stdout '"device_info":\{'
stdout '"kind":"computer"'
stdout '"os":"(windows|macos|linux)"'
stdout '"connected":false'
u alpha device remove $BETA
node-stop alpha
node-start alpha
u alpha device list --json
! stdout $BETA
! stdout '"device_info"'
```

</details>

## plugin-schema-reload

**插件设置与 Lua 热替换**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/plugin-schema-reload' -v`

**目的**

验证本机服务写入插件设置、秘密字段的只写语义、失败保留及重启持久化。


**流程**

保存配置和凭据，尝试过期修订和 Lua 拒绝的配置，重启后清除凭据。


**期望**

Lua 立即使用新标签。重启后设置保留。清除后凭据状态为 false。


**不应**

显示凭据明文，或在 Lua 拒绝配置时替换已保存的设置。


<details><summary>脚本 testdata/plugin-schema-reload.txtar</summary>

```
node-start alpha
u alpha plugin settings show example.required
stdout '"/keyword":false'
stdout '"restart_required":false'
u alpha plugin settings show example.schema
stdout '"/credential":false'
u alpha plugin settings save example.schema $WORK/valid.json
stdout '"/credential":true'
! stdout 'fixture-secret'
u alpha plugin settings show example.schema
stdout '"/credential":true'
! stdout 'fixture-secret'
! u alpha plugin settings save example.schema $WORK/stale.json
stderr 'settings changed'
! u alpha plugin settings save example.schema $WORK/invalid.json
u alpha plugin settings show example.schema
stdout '"tag":"saved"'
board-set alpha text first.txt
until alpha 'saved' h list -n 1
u alpha h list -n 1
! stdout 'required-ready'
u alpha plugin settings save example.required $WORK/required.json
stdout '"restart_required":true'
node-stop alpha
node-start alpha
u alpha plugin settings show example.schema
stdout '"/credential":true'
! stdout 'fixture-secret'
board-set alpha text second.txt
until alpha 'second setting fixture' h show @1
until alpha 'saved' h list -n 1
until alpha 'required-ready' h list -n 1
cp broken.lua alpha/plugins/lua/schema/main.lua
sleep 400ms
board-set alpha text third.txt
until alpha 'third setting fixture' h show @1
until alpha 'saved' h list -n 1
cp next.lua alpha/plugins/lua/schema/main.lua
sleep 400ms
board-set alpha text fourth.txt
until alpha 'fourth setting fixture' h show @1
until alpha 'reloaded' h list -n 1
u alpha plugin settings save example.schema $WORK/clear.json
stdout '"/credential":false'
u alpha plugin disable example.schema
grep 'enabled = false' alpha/config.toml
grep 'on_error = "block_sync"' alpha/config.toml
u alpha plugin enable example.schema
! grep 'enabled = false' alpha/config.toml
```

</details>

## plugin-sensitive-blocks-sync

**敏感内容插件：打标签、禁止同步、设置过期**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/plugin-sensitive-blocks-sync' -v`

**目的**

验证本地 Lua 插件的目录发现、启用、重启生效，以及它对内容的三种干预（标签、禁发、过期）真的生效。


**流程**

1. 在 alpha 的插件目录放入 example.lua-sensitive（用户 git 拉取后复制的方式），未启用前 plugin list 显示 disabled。
2. 用 unic plugin enable 启用，重启 alpha 让它生效，再与 beta 配对。
3. alpha 复制一段普通文本，beta 应收到。
4. alpha 复制含 "password:" 的文本。
5. 查看 alpha 历史条目的标签和过期时间，并等待足够久确认 beta 没有收到。
6. 把该条目手动设为 3 秒后过期，等它被清理。

**期望**

- 启用前 plugin list 为 disabled，启用后为 enabled。
- 普通文本照常同步到 beta。
- 含密码的条目带 sensitive 标签和过期时间，仅存在于 alpha 本机。
- 过期后条目从 alpha 历史中消失。

**不应**

- 含密码的文本出现在 beta 的剪贴板或历史里。
- 含密码的文本出现在任何一个节点的日志里。

<details><summary>脚本 testdata/plugin-sensitive-blocks-sync.txtar</summary>

```
node-start alpha
node-start beta
install-plugin alpha sensitive
u alpha plugin list
stdout 'example.lua-sensitive\s+1.0.0\s+disabled'
u alpha plugin enable example.lua-sensitive
u alpha plugin list
stdout 'enabled'
node-stop alpha
node-start alpha
pair alpha beta

board-set alpha text plain.txt
board-wait beta text plain.txt

board-set alpha text secret.txt
until alpha 'sensitive' h list
until alpha '"expires_at_ms":[1-9]' h show @1 --json
sleep 4s
! board-wait beta text secret.txt
! until beta '\s21B' h list

u alpha config set sync.on_restore true
u alpha h use @1 --json
stdout '"sync_disposition":"not_requested"'
! board-wait beta text secret.txt
u alpha h expire @1 3s
sleep 6s
u alpha h list --tag sensitive
! stdout 'sensitive'
! logs alpha hunter2-e2e
! logs beta hunter2-e2e
```

</details>

## plugin-tag-and-action

**邮箱标签插件与 Action 改写**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/plugin-tag-and-action' -v`

**目的**

验证接收侧的插件标注，以及"用户主动触发的内容变换"（Action）产生新条目并同步，原条目不被改动。


**流程**

1. 在 beta 安装并启用 example.lua-emailtag，在 alpha 安装并启用 example.lua-textcase，重启后配对。
2. alpha 复制含邮箱地址的文本，beta 收到。
3. alpha 复制 "hello e2e world"，对该条目运行 Action example.lua-textcase/title。
4. 检查 alpha 的新条目来源与剪贴板，并等 beta 收到改写后的文本。

**期望**

- beta 收到含邮箱的文本时带 email 标签。
- Action 产生一个来源为 action:example.lua-textcase 的新条目，剪贴板变成 "Hello E2e World"。
- beta 随后收到 "Hello E2e World"。

**不应**

- 自动阶段改写任何正文（插件只能标注，改写必须由用户触发）。
- 不含邮箱的文本被打上 email 标签。

<details><summary>脚本 testdata/plugin-tag-and-action.txtar</summary>

```
node-start alpha
node-start beta
install-plugin beta emailtag
install-plugin alpha textcase
u beta plugin enable example.lua-emailtag
u alpha plugin enable example.lua-textcase
node-stop alpha
node-stop beta
node-start alpha
node-start beta
pair alpha beta

board-set alpha text mail.txt
board-wait beta text mail.txt
until beta 'alpha\s+\d+B\s+([^ ]*,)?email(,|$)' h list

board-set alpha text hello.txt
board-wait beta text hello.txt
until beta 'alpha\s+\d+B' h list -n 1
u beta h list -n 1
! stdout 'email'
u alpha h action @1 example.lua-textcase/title --apply
stdout '"item"'
board-wait alpha text title.txt
board-wait beta text title.txt
u alpha h list -n 5
stdout 'action:example.lua-textcase'
```

</details>

## restart-keeps-state

**重启后身份、配对、历史与标签保持不变**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/restart-keeps-state' -v`

**目的**

验证 unicd 正常退出（SIGTERM）再启动，不会重新生成身份、不丢配对和历史，并自动重连。


**流程**

1. 启动并配对 alpha 和 beta，beta 同步收到一条文本，并给它加标签 keep。
2. 记录两个节点的设备 ID。
3. 两个节点都用 SIGTERM 退出再启动。
4. 对比设备 ID，检查 peers、历史和标签，再同步一条新文本。

**期望**

- 重启前后设备 ID 完全相同。
- 重启后无需重新配对，peers 自动恢复 online。
- 历史里的旧条目和 keep 标签仍在。
- 重启后新复制的文本仍能同步。

**不应**

- 重启后出现新的待批准请求。
- 退出时进程被强杀或超时。

<details><summary>脚本 testdata/restart-keeps-state.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta
board-set alpha text one.txt
board-wait beta text one.txt
u beta h tag @1 --add keep
node-id alpha ALPHA
node-id beta BETA

node-stop alpha TERM
node-stop beta TERM
node-start alpha
node-start beta

u alpha status
stdout $ALPHA
u beta status
stdout $BETA
until alpha $BETA'\s+\S+\s+online' device list
until beta $ALPHA'\s+\S+\s+online' device list
u beta device list
! stdout 'Waiting for your approval'
u beta h list --tag keep
stdout 'alpha'

board-set alpha text two.txt
board-wait beta text two.txt
```

</details>

## send-skips-offline-target

**多目标发送时离线设备不是目标，在线目标正常完成**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/send-skips-offline-target' -v`

**目的**

验证 C23 的多目标一半：离线设备不拖住命令，也不进入目标列表，无关工作被排除。


**流程**

1. 启动 alpha、beta、gamma，alpha 分别与 beta、gamma 配对批准。
2. 停止 gamma，等待超过连接窗口。
3. 在 alpha 上执行 `unic send --to all --json`。

**期望**

- 本地提交为 committed，发送结果为 success，目标列表只有一个设备。
- beta 收到内容，alpha 的服务仍在运行。

**不应**

- 因 gamma 离线而报告失败或延迟 beta。
- 把离线设备列为发送目标。

<details><summary>脚本 testdata/send-skips-offline-target.txtar</summary>

```
node-start alpha
node-start beta
node-start gamma
pair alpha beta
pair alpha gamma

node-stop gamma TERM
sleep 11s
u alpha send --to all --json offline skipped text
stdout '"phase":"committed"'
stdout '"outcome":"success"'
stdout -count=1 '"target_id":'
until beta 'offline skipped text' h show
! service-gone alpha
```

</details>

## send-slow-peer-timeout

**对端冻结时大文件发送在截止时间内以 timeout 结束，不重放**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/send-slow-peer-timeout' -v`

**目的**

验证 C23 的慢文件超时一半：命令得到准确终态，本地提交保留，恢复对端后没有自动重发。


**流程**

1. 启动 alpha 和 beta 并配对批准，两者保持运行。
2. 冻结 beta（STOP），把发送截止时间缩短为 4 秒。
3. 在 alpha 上发送大文件，命令在截止时间后结束。
4. 恢复 beta（CONT），等待后读取 alpha 的历史。

**期望**

- 命令以状态 4 退出，本地提交为 committed，发送结果为 timeout。
- alpha 历史里该文件恰好一条，alpha 的服务仍在运行。

**不应**

- 把超时报告为 success。
- 恢复对端后自动重发出第二次提交。

<details><summary>脚本 testdata/send-slow-peer-timeout.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta

genfile rand slow.bin 94371840
node-stop beta STOP
u-async slow alpha ENV:UNIC_E2E_SEND_DEADLINE_MS=4000 send --to all --json --request-id slow-1 -f $WORK/slow.bin
! u-wait slow
stderr 'exit status 4'
stdout '"phase":"committed"'
stdout '"outcome":"timeout"'
node-stop beta CONT
sleep 5s
u alpha history list --json
stdout -count=1 '"kind":"files"'
! service-gone alpha
```

</details>

## send-to-device

**send --to 只发给指定的已配对设备**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/send-to-device' -v`

**目的**

验证 `unic send --to` 的目标选择，以及 `--to all` 与按名称、按 ID 选择。


**流程**

1. 启动 alpha、beta、gamma。alpha 分别与 beta 和 gamma 配对批准，并确认两条连接都已稳定（配对后连接会重建）。
2. 在 alpha 上执行 `unic send --to beta`。
3. 在 alpha 上执行 `unic send --to all`。
4. 在 alpha 上执行 `unic send --to` 一个不存在的设备。

**期望**

- 第 2 步只有 beta 收到内容，gamma 没有收到。
- 第 3 步 beta 和 gamma 都收到内容。
- 第 4 步失败，并提示没有这个已配对设备。

**不应**

- 指定设备时把内容发给其他设备。
- 目标不存在时仍然提交或发送。

<details><summary>脚本 testdata/send-to-device.txtar</summary>

```
node-start alpha
node-start beta
node-start gamma
pair alpha beta
pair alpha gamma
retry-copy alpha beta warm-up-beta
retry-copy alpha gamma warm-up-gamma

u alpha send --to beta --json only for beta
stdout '"outcome":"success"'
until beta 'only for beta' h show
! until gamma 'only for beta' h show

u alpha send --to all --json for everyone
stdout '"outcome":"success"'
until beta 'for everyone' h show
until gamma 'for everyone' h show

! u alpha send --to nobody not sent
stderr 'no paired device'
```

</details>

## service-replaced-mid-submit

**提交途中服务被杀并重启，命令报告中断，不重放也不回滚**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/service-replaced-mid-submit' -v`

**目的**

验证 C24 的服务被替换一半：已提交的条目保留，重启后没有第二次提交。


**流程**

1. 启动 alpha 和 beta 并配对批准，两者保持运行。
2. 在后台发送大文件，等历史里出现该条目后 KILL alpha 的服务，再重启 alpha。
3. 等发送命令结束，读取 alpha 的历史。

**期望**

- 发送命令非零退出。
- alpha 历史里该文件恰好一条。

**不应**

- 重启后自动重放出第二条同一文件的历史。
- 回滚已提交的条目。

<details><summary>脚本 testdata/service-replaced-mid-submit.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta

genfile rand big.bin 94371840
u-async send alpha send --to all --json --request-id replaced-1 -f $WORK/big.bin
until alpha 'files' history list
node-stop alpha KILL
node-start alpha
! u-wait send

u alpha history list
stdout -count=1 'files'
```

</details>

## sync-local-only

**Local mode without tailcat**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/sync-local-only' -v`

**目的**

Verify explicit backend disable preserves local history and Actions.


**流程**

1. Start a daemon with tailcat disabled.
2. Capture text and run an explicitly enabled text Action.
3. Restart and verify that no backend is silently restored.

**期望**

- Local history and text Actions remain available.
- Pairing reports an unavailable backend.

**不应**

- Start tailcat or silently fall back to it.

<details><summary>脚本 testdata/sync-local-only.txtar</summary>

```
install-text-tools alpha
node-start alpha
board-set alpha text hello.txt
until alpha 'local_system' h list --json
u alpha h action @1 example.texttools/upper --apply
! u alpha device addr
node-stop alpha
node-start alpha
u alpha config --json
stdout '"enabled":false'
! u alpha device addr
```

</details>

## sync-settings

**CLI settings and TOML policy**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/sync-settings' -v`

**目的**

Verify persisted settings govern real paired daemons.


**流程**

1. Save settings through CLI and edit TOML on disk.
2. Exercise automatic, manual, receive, pause, and file-limit paths.

**期望**

- Local history persists while automatic sending is off.
- Manual and received copies work independently of automatic sending.
- Invalid configuration preserves the last valid value.

**不应**

- Enabling automatic sync replays an old copy.
- A file above the configured transfer limit reaches the other clipboard.

<details><summary>脚本 testdata/sync-settings.txtar</summary>

```
exec printf manual
cp stdout manual.txt
exec printf incoming
cp stdout incoming.txt
node-start alpha
node-start beta
pair alpha beta
config-conflict alpha
u alpha config set sync.automatic false
u alpha config --json
stdout '"automatic":false'
board-set alpha text local.txt
until alpha 'local_system' h list --json
! board-wait beta text local.txt
u alpha dev copy manual
board-wait beta text manual.txt
u beta dev copy incoming
board-wait alpha text incoming.txt
u alpha config set sync.automatic true
! board-wait beta text local.txt
u alpha config set sync.enabled false
board-set alpha text paused.txt
until alpha '"total_bytes":7' h list --json
! board-wait beta text paused.txt
u alpha config set sync.enabled true
! board-wait beta text paused.txt
u alpha config set sync.cross_network_file_max_bytes '"100B"'
genfile rand too-big.bin 101
board-set alpha files too-big.bin
until alpha '"total_bytes":101' h list --json
! board-wait beta files too-big.bin
genfile rand exact.bin 100
board-set alpha files exact.bin
board-wait beta files exact.bin
u alpha config set sync.files false
genfile rand disabled.bin 80
board-set alpha files disabled.bin
! board-wait beta files disabled.bin
cp alpha/config.toml saved.toml
! u alpha config set sync.cross_network_file_max_bytes -1
cmp alpha/config.toml saved.toml
cp invalid.toml alpha/config.toml
until alpha 'unknown key' config
u alpha config apply $WORK/saved.toml
until alpha '"files":false' config --json
node-stop alpha
node-start alpha
u alpha config --json
stdout '"files":false'
stdout '"cross_network_file_max_bytes":100'
```

</details>

## temporary-transfer

**两个没有配对的 unic 之间做临时传输**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/temporary-transfer' -v`

**目的**

验证 `unic send`（不带 --to）生成链接并等待一个接收方，`unic recv <链接>` 取走内容，内容进入接收方的历史。


**流程**

1. 启动 alpha 和 beta，不配对。
2. alpha 在后台执行 `unic send` 发送一段文字，并打印链接。
3. beta 执行 `unic recv <链接>`。
4. alpha 再发送一个文件，beta 用同样方式接收。
5. 用无效的码、无效的链接和带配对票据前缀的文本接收。

**期望**

- 第 3 步 beta 打印收到的文字，alpha 报告 delivered 并以 0 退出。
- beta 的历史里有这段文字；alpha 的历史里没有来自 beta 的内容。
- 第 4 步 beta 的历史里出现该文件。
- 第 5 步每一种都失败并给出原因，不挂起。
- 两个设备之间没有建立任何配对关系。

**不应**

- 临时传输让 alpha 和 beta 成为已配对设备。
- 在日志之外的位置以明文以外的方式暴露链接。

<details><summary>脚本 testdata/temporary-transfer.txtar</summary>

```
node-start alpha
node-start beta

u-async s alpha send temp hello from alpha
u-grab s 'Link: (\S+)' link.txt
u-async r beta recv @link.txt
u-wait r
stdout 'temp hello from alpha'
u-wait s
stderr 'delivered'
until beta 'temp hello from alpha' h show
u beta h list
stdout 'external:unic.transfer'

u beta device list
! stdout alpha
u alpha device list
! stdout beta

u-async s2 alpha send -f $WORK/note.txt
u-grab s2 'Link: (\S+)' link2.txt
u-async r2 beta recv @link2.txt
u-wait r2
stderr 'received file note.txt'
u-wait s2
u beta h list
stdout 'files'

! u beta recv 12345
stderr 'expected a 6-digit code or a transfer link'
! u beta recv not-a-link
stderr 'expected a 6-digit code or a transfer link'
! u beta recv unic-pair:abc
stderr 'pairing ticket'
! u beta recv 482913
stderr 'code service is unavailable'
```

</details>

## transfer-code

**用 6 位码完成临时传输，并拒绝配对码**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/transfer-code' -v`

**目的**

验证 `unic send` 在码服务可用时同时显示 6 位码，`unic recv <码>` 通过码取走内容；

配对码不能当作传输码使用，传输码也不能当作配对码使用。


**流程**

1. 启动本地码服务，再启动 alpha 和 beta（不配对）。
2. alpha 在后台执行 `unic send`，打印 6 位码。beta 执行 `unic recv <码>`。
3. 同一个码再接收一次。
4. alpha 执行 `unic device add` 生成配对码，beta 用 `unic recv <配对码>` 接收。
5. alpha 再发送一次，beta 用 `unic device add <传输码>` 加入。

**期望**

- 第 2 步 beta 打印收到的文字，alpha 报告 delivered。
- 第 3 步失败，提示码已过期或已用过。
- 第 5 步失败，且 alpha 与 beta 没有成为已配对设备。

**不应**

- 一个码被两次取走。
- 配对码触发临时传输，或传输码触发配对。

<details><summary>脚本 testdata/transfer-code.txtar</summary>

```
rendezvous-start
node-start alpha
node-start beta

u-async s alpha send via six digits
u-grab s 'Code: (\d{3} \d{3})' code.txt
u-async r beta recv @code.txt
u-wait r
stdout 'via six digits'
u-wait s
stderr 'delivered'

u-async r1 beta recv @code.txt
! u-wait r1
stderr 'expired or was already used'

u-async c alpha device add
u-grab c '(\d{3} \d{3})' pair.txt
u-async r2 beta recv @pair.txt
! u-wait r2
stderr 'this code pairs a device'
u-wait c

u-async s3 alpha send second one
u-grab s3 'Code: (\d{3} \d{3})' code3.txt
u-async j beta device add @code3.txt
! u-wait j
stderr 'not a unic pairing code|not valid|invalid'
u beta device list
! stdout alpha
u-kill s3 INT
```

</details>

## warm-send

**借用已运行服务发送时，完成规则与冷启动相同，且不停止该服务**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/warm-send' -v`

**目的**

验证同一条发送规则同时适用于借用的服务和新启动的临时服务。


**流程**

1. 启动 alpha 和 beta 并配对批准，两者都保持运行。
2. 在 alpha 上执行 `unic send --to all --json`，对端在线。
3. 停止 beta 后再次提交，对端离线。

**期望**

- 第一次提交报告 outcome 为 success，beta 收到内容。
- 第二次提交的本地提交为 committed，发送结果不是 success。
- 两次命令结束后 alpha 的服务仍在运行。

**不应**

- 命令结束后停止借用的服务。
- 对端离线时报告发送成功。

<details><summary>脚本 testdata/warm-send.txtar</summary>

```
node-start alpha
node-start beta
pair alpha beta

u alpha send --to all --json warm text
stdout '"submission":'
stdout '"outcome":"success"'
until beta 'warm text' h show
! service-gone alpha

node-stop beta TERM
sleep 11s
u alpha send --to all --json warm offline text
stdout '"phase":"committed"'
! stdout '"outcome":"success"'
! service-gone alpha
```

</details>

## window-chrome-settings

**主窗口系统边框配置保存和重启**

运行：`UNIC_E2E=1 go test ./e2e/cli -run 'TestCLI/window-chrome-settings' -v`

**目的**

验证默认关闭、保存即持久化以及需要重开窗口。


**流程**

启动服务，开启配置，重启服务，再关闭配置。


**期望**

布尔值持久化，服务不报告窗口的待重启状态。


**不应**

丢失其他配置，或在重启后保留旧状态。


<details><summary>脚本 testdata/window-chrome-settings.txtar</summary>

```
node-start alpha
u alpha config --json
stdout '"system_window_frame": ?false'
u alpha config set desktop.system_window_frame true
u alpha config --json
stdout '"system_window_frame": ?true'
! stdout '"desktop.system_window_frame"'
node-stop alpha
node-start alpha
u alpha config --json
stdout '"system_window_frame": ?true'
! stdout '"desktop.system_window_frame"'
u alpha config set desktop.system_window_frame false
u alpha config --json
stdout '"system_window_frame": ?false'
```

</details>

