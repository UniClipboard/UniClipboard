# 用 formalcheck 验证 TLA+ 模型

按[项目分级与验证流程](../docs/guidelines/formal-verification.md)选择需要验证的性质。在仓库根目录运行，使用仓库根目录 go.mod 指定的 Go 工具链、Git、Java 17 以及 [TLA+ Tools 1.7.4](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.4) 的 `tla2tools.jar`。工具检查 JAR 的 SHA-256 为 `936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88`，不自动下载。

## 运行 0078

将 `TLA2TOOLS_JAR` 指向 JAR，Java 不在 PATH 时设置 `TLC_JAVA`。也可以在每次执行时追加 `--jar 路径` 和 `--java 路径`。例如 PowerShell 使用 `$env:TLA2TOOLS_JAR = 'C:\tools\tla2tools.jar'`，sh 使用 `export TLA2TOOLS_JAR=/opt/tla2tools.jar`。

```sh
go run ./tools/formalcheck list lan-invite
go run ./tools/formalcheck all lan-invite
go run ./tools/formalcheck check lan-invite --group lifecycle
go run ./tools/formalcheck mutate lan-invite --case lifecycle/publishFirst
go run ./tools/formalcheck probe lan-invite --case lifecycle/fullWitness
```

`list` 无需 Java。`all` 依次运行以下三类用例。单独选择注入或探针时，应先检查同一模型的正常配置。`--group` 和 `--case` 精确匹配，空选集报错。

| 模式 | 0078 数量 | 预期结果 |
|---|---:|---|
| check | 21 | PASS。TLC 正常完成，至少两个不同状态，队列清空，无违例 |
| mutate | 83 | TRACE。通过配置启用模型内的故障，必须命中指定性质并产生轨迹 |
| probe | 26 | TRACE。故意挑战更强的假设或否定一个可达状态，用反例说明边界或给出见证 |

模型组包括 [negotiation](lan-invite/negotiation/README.md)、[basic](lan-invite/README.md)、[distributed](lan-invite/distributed/README.md)、[recovery](lan-invite/recovery/README.md)、[lifecycle](lan-invite/lifecycle/README.md)、[asymmetric](lan-invite/asymmetric/README.md)、[pending](lan-invite/pending/README.md)。查看组内说明了解状态上限、公平性、故障和排除项。

每个用例独立运行 TLC，单 worker、种子 1、固定指纹多项式（`-fp 0`）、Java 堆上限 1400 MiB。仅固定种子时，TLC 仍会随机选择指纹多项式，可能返回另一条时序反例。默认每例 240 秒，可用 `--timeout 秒数` 调整。`-deadlock` 只在套件声明允许终态时关闭死锁检查。时序反例只配置一个时序目标，必须有回边或停顿。反例搜索可提前终止，剩余队列允许非零。预期错误未出现、命中其他性质、超时或轨迹缺失都判 FAIL。退出码 0 表示全部符合预期，1 表示验证失败，2 表示参数、输入或环境错误。

## 保存与重放

首行打印本次目录 `.artifacts/formalcheck/<域>/<UTC 时间戳及随机后缀>/`。保留整个目录。`report.md` 提供可点击的概览，`report.json` 包含 Git HEAD、运行器与套件摘要、配置、状态数、耗时和各项结果。未提交改动以实际保存的模型及配置为准。`summary.txt` 随每例完成追加，缺少最终报告时不能认定整批通过。

每例目录保存 `.tla`、`.cfg`、`tlc.log` 和 `result.json`。有状态轨迹时另存 `trace.json`，含动作、状态值及循环信息。用实际时间戳替换下例中的 RUN，传入用例目录。

```sh
go run ./tools/formalcheck replay .artifacts/formalcheck/lan-invite/RUN/lifecycle/publishFirst
```

仅重放可信本地产物。摘要用于发现改动，无法认证来源。当前套件须保留该用例及匹配的期望和运行选项。工具核对输入、轨迹和 JAR 摘要，从快照重新运行 TLC，在新目录比较退出码、错误、完整状态序列和回边。`reproduced=true` 表示复现相同反例。正常用例的意外违例即使复现也仍是 FAIL。TRACE 仅确认命中目标且有轨迹，仍须人工确认预期的因果步骤。排查时先看第一次偏离预期的动作，再把事件顺序转成 Go 回归测试，并按验收计划核对 E2E 观测。模型重放不会操作设备。

## 检查验证追踪矩阵

[0078 矩阵](lan-invite/matrix.yaml)沿用[验收表](../docs/exec/0078-lan-invite-review.md)的 T01 至 T11。`matrix` 读取已有证据，不启动 TLC、Go 测试或设备。0078 通过 Python 3 运行已有的 E2E 清单出口 `e2e/invitations.py`，不需要 PyYAML。TLC 运行和反例重放无需 Python。只运行第一条命令可盘点关联和缺口，缺少的运行记录均显示 NOT_RUN。

```sh
go run ./tools/formalcheck matrix lan-invite
go run ./tools/formalcheck matrix lan-invite --snapshot
```

第二条命令打印工作区快照路径。在运行受影响的测试前保存快照，保留对应产物。用 `go run ./tools/formalcheck all lan-invite` 生成 TLC 报告。按[已有重放计划](../docs/exec/0078-lan-invite-review.md)执行允许的 E2E，使用各次输出的 `result.json`。下面的文件名用实际路径替换。多个互不重叠的选择可以重复传 `--e2e`，每项真机验收单独传入。

```sh
go run ./tools/formalcheck matrix lan-invite --sources sources.sha256 --tlc report.json --e2e protocol/result.json --e2e engines/result.json
```

输出在 `.artifacts/formalcheck/lan-invite/matrix-<UTC 时间戳及随机后缀>/`。`matrix.md` 按保证列出缺口及落点。`matrix.json` 保留原声明、证据摘要、每个用例的状态、注入目标、`missing_mutations`、行级 `gaps` 和未关联清单。退出码 0 表示声明的证据齐全，1 表示存在缺口，2 表示输入错误，包括重复 ID、缺失整条保证或重复提交同一用例。独立协议评审和是否放行仍需人工确认。

| 关联 | 检查方式 |
|---|---|
| `contract`、`implementation` | 检查契约标题锚点，用 Go AST 和类型信息核对文件、函数、方法接收者与 `calls` 调用关系 |
| `checks`、`mutations`、`probes` | 校验正常配置确实检查所列性质。按同一保证、模型组及性质匹配直接注入。探针和动作不会补足注入。不同场景的公平性、反例因果步骤仍须评审 |
| `selectors`、`regression`、`engines`、`physical` | 比对套件目录和 Go 选择器，检查测试声明、父子用例、各端事件、回执及唤醒时间。协议、双 Engine 与真机分别计数 |
| 证据有效性 | 校验 Git 修订、运行器和输入摘要，重新解析 TLC 日志并比对轨迹。E2E 工作区有改动时需提供测试前的快照，覆盖 Go、根模块文件与 E2E Python 改动。本机套件排除不加载的移动驱动和 Python 自测 |

`STALE` 表示输入或修订不匹配，`INVALID` 表示证据损坏或缺少必要观测。`TRACE` 仅用于预期反例。缺少结果为 `NOT_RUN`。重复运行须分别核对，保留首次失败。只读取可信本地产物，快照依赖本机时间和文件修改时间，不能证明运行中未发生临时改动，也不覆盖外部设备构建来源。真机证据仍需按平台和角色人工复核。

### 检查 Go 实现与测试

`matrix` 按当前 GOOS、GOARCH 和 Go 工具链加载声明涉及的包。需要能正常执行 `go list` 并解析项目依赖。普通实现和回归测试使用默认构建条件。双进程与双 Engine 测试按已有套件启用 `unic_e2e`。包加载或类型检查错误会阻止结果为 COMPLETE。

在 `implementation` 中写入仓库相对路径和精确符号。普通函数用 `file.go#function`，指针方法用 `file.go#(*Type).Method`，值方法用 `file.go#Type.Method`。同一行内符号必须唯一。`calls` 用该行的实现符号或已登记的测试选择项作为调用方。以下为 T06 的部分配置。

```yaml
implementation:
  - engine/internal/devices/invite.go#(*Service).reviewAutomatic
  - internal/store/lan_invite.go#(*Store).SaveLANReview
  - engine/internal/devices/invite.go#inviteStream.send
calls:
  - from: (*Service).reviewAutomatic
    to: (*Store).SaveLANReview
    before: inviteStream.send
    first_arg: final
  - from: invite-protocol/store
    to: (*Store).SaveLANReview
```

- 调用目标按包及接收者类型解析。生产代码只计入函数体内同步的静态直接调用。测试还检查回调和 goroutine 中的调用。接口动态分派、间接函数变量和跨函数传递路径不自动推断。
- `before` 要求控制流图中每条到达指定调用的路径先经过直接调用语句或赋值。`first_arg` 用字符串常量筛选受保护的调用。此检查不推断短路条件、数据库提交成功或真实网络发送结果。出现 `CALL_ORDER` 时检查是否有绕行分支。
- Go 测试必须是无接收者、无类型参数、无返回值、唯一参数类型为 `*testing.T` 的测试函数。支持导入别名和类型别名。子测试识别直接字符串常量及遍历字面量列表的 `t.Run`。无法静态确认的名称保留缺口。运行证据仍须证明所选子测试真的执行。

首次报告把文件、位置、接收者、签名和格式化声明的 SHA-256 写入 `declarations`，把静态调用位置和判定写入 `call_checks`。改动前保留这份报告，改动后用同一域、同一决策的 AST 报告作比较。可以与 `--sources`、`--tlc` 和 `--e2e` 同用。

```sh
go run ./tools/formalcheck matrix lan-invite --baseline PATH/TO/previous/matrix.json
```

`--baseline` 比较声明绑定、签名、函数体摘要和删除的调用规则。纯注释、缩进和行号变化不会单独触发缺口。改动提示需评审，不能直接判定业务存在缺陷。未传基线时只核对当前配置及其证据。

## 接入新的域

1. 在 `formal/<domain>/` 放入模型和假设说明。域名以小写字母开头，可包含小写字母、数字和短横线。
2. 参照 [0078 套件](lan-invite/suite.yaml) 编写 `suite.yaml`。每组列出 `modules`，路径相对于域目录，省略扩展名。主模块排在第一位，复制后文件名不能冲突。用例 ID 由组名和 `name` 组成。
3. `config: |` 保存完整的 TLC 配置，包括常量、边界、要检查的性质及故障。只有允许终态时设置 `allow_terminal: true`。正常检查省略 `target`，其余用例写入 TLC 预期错误正文，省略句号。时序反例使用 `Temporal properties were violated` 和唯一的 `PROPERTY Name`。
4. 运行 `go run ./tools/formalcheck list DOMAIN` 和 `all DOMAIN`。接入验证矩阵时添加 `matrix.yaml`，在 [Go 矩阵检查器](../tools/formalcheck/matrix.go) 和[证据核对逻辑](../tools/formalcheck/evidence.go)注册该域的保证清单、选择器和原始观测。现已注册 0078 的 `lan-invite`。
5. 修改工具后运行 `go test -count=1 ./tools/formalcheck`，再用真实 TLC 和已有 E2E 套件验证。CLI 选项放在域或用例目录后。需要直接消费退出码时先 `go build -o formalcheck ./tools/formalcheck`，`go run` 会将子进程的非零退出码转为 1。

### 配置校验

工具从仓库根读取 [suite.schema.json](schema/suite.schema.json) 和 [matrix.schema.json](schema/matrix.schema.json)，按 JSON Schema 2020-12 校验 YAML。配置首行也为支持 YAML Language Server 的编辑器指向同一份 Schema。拒绝重复键、多文档、合并键、锚点、未知字段和类型错误。编号如 `"0078"` 保持字符串。`list` 检查套件，`matrix` 在读取报告前检查两份配置。缺失的证据用空列表或空映射明确表示，不要删除保证行。

<a id="pr-ci"></a>
## DevLoop 与 PR CI 门禁

在仓库根目录配置上文的 JAR、Java、Go 和 Python。将 `BASE` 换成任务开始时的提交或 PR 合并基点。

```sh
python3 -B tools/ci/pr_formal.py --base BASE --plan-only
python3 -B tools/ci/pr_formal.py --base BASE
```

本地检查包括未跟踪且未忽略的文件，并保留重命名两端。不传 `--base` 时强制全量运行。仅在获准使用私有 LAN 接口的实验环境设置 `UNIC_LAN_E2E=1`。缺少授权时仍检查模型和协议，双 Engine 记录为 NOT_RUN 并阻止机器门禁通过。

[PR 选择器](../tools/ci/pr_changes.py)复用原始 PR 和合并预览的完整路径。路径或计数不一致时全量运行，无法验证事件身份时检测失败。当前注册的验证单位为 0078 的 `lan-invite`。模型、工具、契约、Engine、会话、存储、协议和 E2E 输入等命中时，计划列出直接关联组。共享模块包括导入方，宽泛或无法细分的输入标为 `*`。例如修改 Recovery.tla 会列出 lifecycle 和 recovery。为保证跨组证据齐全，每次命中都执行整个套件。普通独立页面文案无需运行。

[CI 编排](../tools/ci/pr_formal.py)调用 Go formalcheck 保存源码快照、执行正常检查、错误注入及探针，逐条重放 TRACE 并核对轨迹。随后从现有 E2E 目录读取协议和双 Engine 选择项，执行后用矩阵核对实现、调用、测试、结果和版本。PR 使用独立的 Ubuntu runner 和 Java 17，JAR 由 Go 工具校验固定摘要。DevLoop 已要求 PR checks，独立的 Formal verification 任务校验事件并记录选择计划，执行失败使工作流失败。

查看 `.artifacts/formalcheck/gate-*/gate.json` 中的 `machine_pass` 和 `complete`。只有矩阵明确列出的真机项可以保留 NOT_RUN。其他缺口、过期证据、反例不一致或运行失败都会阻断。提前失败时检查命令退出码与已有运行目录。`replays.jsonl` 记录各反例的重放目录。CI 在 `formal-0078-<attempt>` 中保留报告和复现输入 14 天。真机验收及 F3 独立评审仍需单独完成。
