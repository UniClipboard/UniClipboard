# 用 formalcheck 验证 TLA+ 模型

按[项目分级与验证流程](../docs/guidelines/formal-verification.md)选择需要验证的性质。在仓库根目录运行，使用仓库根目录 go.mod 指定的 Go 工具链、Git、Java 17 以及 [TLA+ Tools 1.7.4](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.4) 的 `tla2tools.jar`。工具检查 JAR 的 SHA-256 为 `936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88`，不自动下载。

## 运行 0078

预期时序反例使用 `-lncheck final`。TLC 在完整状态图上检查时序性质，避免按时间触发的中途检查因机器负载不同而选中不同轨迹。重放仍逐状态核对反例和回边。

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
| 证据有效性 | 校验 Git 修订、运行器和输入摘要，重新解析 TLC 日志并比对轨迹。E2E 工作区有改动时需提供测试前的快照，覆盖 Go、根模块文件与 E2E Python 改动。各域统一核对完整快照，移动驱动和 Python 自测发生改动后也应重取证据 |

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
4. 在 [registry.yaml](registry.yaml) 的 `domains` 下加入域名、风险等级、验证方式和额外依赖。选择 `model` 时只需模型与套件。选择 `matrix` 时再提供 `matrix.yaml`，关联已有计划、契约、实现和测试。
5. 运行 `go run ./tools/formalcheck domains`、`list DOMAIN` 和 `verify DOMAIN`。CLI 选项放在域名之后。直接消费退出码时先编译，`go run` 会把非零退出码转为 1。

以下为两个独立的注册示例，实际注册前请先准备对应目录。

```yaml
version: 1
domains:
  sample:
    mode: model
    risk: F1
    inputs: [examples/]
  queue:
    mode: matrix
    risk: F1
    regression: unit
```

- `model` 只证明已声明的模型性质。至少需要一个正常检查，F2 和 F3 还需要变异用例。模型通过不能替代实现、设备和评审证据。
- `matrix` 的 `risk` 必须与矩阵一致。计划表首列使用 `T01` 等保证编号。没有 `catalog` 时，`regression` 是本域 Go 回归套件名。将矩阵 `selectors` 中的 `unit/cancel` 等键映射到 `["./包路径", "TestName"]`，在行内 `regression` 列出 `cancel`，未使用的 `engines` 和 `physical` 写空列表。`verify` 用 `go test -race -count=1 -json` 检查父测试和指定子测试均实际通过，输出保存在本次运行目录。
- 使用已有 E2E 时，`catalog` 指向仓库 `e2e/` 下的 Python 清单入口。无参数时输出套件名、用例名到 Go 选择项或 null 的映射，`--check-receipt PATH` 离线核对原始观测，成功仅输出 `true`，失败返回非零。`regression`、`engines`、`physical` 绑定清单中的套件。`tagged` 列出需要 `unic_e2e` 构建标签的顶层测试。`engines` 必须声明授权环境变量 `permission`，值为 1 才允许使用已准备好的实验环境。`physical` 只核对手工提供的收据，绝不自动启动设备。新业务若需要全新观测，仍须由对应 E2E 套件实现断言。
- `shared` 影响所有域，`inputs` 补充域内依赖。路径相对仓库根，尾部 `/` 表示目录，尾部 `*` 表示前缀，其余精确匹配。模型文件命中所有声明该模块的组。实现文件和契约命中引用它的全部矩阵行，取检查、变异、探针和动作所在组的并集。组内用例全部执行。共享输入、清单、计划、套件、矩阵、无法细分的域内路径或缺少独立正反例的组都会扩大到整个相关域。直接运行 `verify 域名` 仍检查整个域。
- 注册表、套件和矩阵分别按 [registry.schema.json](schema/registry.schema.json)、[suite.schema.json](schema/suite.schema.json) 和 [matrix.schema.json](schema/matrix.schema.json) 校验。拒绝重复键、多文档、合并键、锚点、未知字段和未注册的套件。编号如 `"0078"` 保持字符串。

<a id="pr-ci"></a>
## DevLoop 与 PR CI 门禁

在仓库根目录配置上文的 JAR、Java 和 Go。接入 E2E 时还需要 Python。将 `BASE` 换成任务开始时的提交或 PR 合并基点。

```sh
go run ./tools/formalcheck affected --base BASE
go run ./tools/formalcheck verify --affected --base BASE
go run ./tools/formalcheck verify lan-invite
```

本地包含未跟踪且未忽略的文件，保留重命名两端。不传基点时 `--affected` 选择所有域。0078 仅在获准使用私有 LAN 接口时设置 `UNIC_LAN_E2E=1`，否则仍检查模型和协议，双 Engine 记录 NOT_RUN 并阻止机器门禁通过。

[PR 事件适配](../tools/ci/pr_formal.py)复用仓库的原始 PR 与合并预览检查，输出路径和 Git 身份。路径或数量不一致时全选，身份错误时失败。[PR checks](../.github/workflows/pr-checks.yml) 以整轮 120 秒为目标。0078 保留 4 个双 Engine 任务和 1 个协议任务。每个 TLC 分片最多同时运行 4 个独立 JVM，按用例顺序写报告，在同一任务内重放每个预期反例。本地 `verify` 默认最多 2 个 JVM，可用 `--jobs 1` 至 `--jobs 4` 调整。

CI 只复用工具和编译依赖。每轮重新选择范围，完整审计矩阵定义和 Go 回归。范围外的 TLC 证据显示 `OUT_OF_SCOPE`，对应行最多为 `PARTIAL`，整域 `complete` 为假。选中用例缺失仍阻止通过。手工 `matrix` 没有选择计划，缺失仍为 `NOT_RUN`。

初始耗时取自 [51959664821](https://github.com/UniClipboard/UniClipboard/actions/runs/51959664821) 的搜索和重放报告，按毫秒保存在 [timings.json](timings.json)。成功汇总后将本轮样本与旧值等权平均，供下次选择使用。没有记录时，正常用例按 3 秒估计，带重放的用例按 6 秒估计。分片和汇总共用本轮冻结的估值。所有域的选中用例按预计耗时降序放入当前总量最小的分片，同值按完整 ID 排序。每 96 个 JVM 工作秒分配一片，最多 14 片。分片内优先启动慢搜索，按本轮实测耗时安排重放。

`plan.json` 的 `assignment` 列出每个用例的分片，`estimated_worker_ms` 是各片的累计工作量。比较实际耗时还要算上最长单例、排队、启动和汇总。达到上限后工作量仍会增加，检查最慢用例和模型边界，保留全部选中用例。默认分支的[预热任务](../.github/workflows/formal-cache.yml)只编译依赖。冷启动、运行器紧张或单例超长时仍可能超过目标。

分片只提供证据。最终任务核对提交、工具、套件、各分片的用例集合和重放轨迹，再用完整报告和回执检查矩阵。缺失或重复用例均会阻止通过。查看 `formal-plan` 中的选择结果、`formal-part-*` 中的原始日志与重放记录，以及 `formal-reports-<attempt>` 中的汇总报告。产物保留 14 天。

查看 `.artifacts/formalcheck/<域>/gate-*/gate.json` 的 `scope` 与 `machine_pass`。矩阵模式另列 `complete`，只有明确声明的真机 NOT_RUN 可以延后。检查 `tlc/report.json`、`replays.jsonl` 和 `matrix/matrix.json` 了解细项。提前失败时检查退出码与已有产物。F3 真机验收及独立评审仍需单独完成。
