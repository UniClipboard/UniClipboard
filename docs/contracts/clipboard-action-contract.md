# 剪贴板 Action 契约 v0.1

- Built-in, external Go and Lua plugins can expose Actions. [Action declarations](#2-声明与列表) determine which history items each Action accepts. Desktop queries the running service and uses the same Action endpoint as the CLI. A `commit_text` Action creates a [new text history item](history-contract.md#5-历史接收列表与使用) and can ask the active Desktop adapter to apply it. Other effects return validated host intents without creating history.
- 日期：2026-11-08。
- 依据：[0004](../decisions/proposed/0004-clipboard-pipeline-lua.md)、[Engine 契约](engine-contract.md)、[提交契约](pipeline-contract.md)、[历史契约](history-contract.md)、[插件契约](plugin-contract.md)、[SDK 扩展类型契约](sdk-extension-contract.md)。

## 1. 含义与取舍

Action 是插件声明、由用户在界面上**主动触发**的内容变换，例如“转大写”“去除格式”。它取代早期的“插件自动改写并写回系统剪贴板”：复制的是 A、粘贴出来变成 B，用户无从预期，所以自动阶段（captured/received 处理器）只能打标签、设过期、设 persist/sync，不能改正文，内容原样入历史、原样同步。

Action 从不订阅事件，只有 `RunAction` 才会调用它。Engine 从不写系统剪贴板；写入由宿主在用户动作之后经既有 `BeginApplyHistory` 完成。因此不需要写回 guard、待办任务、自动化深度、插件来源链和回声推断；唯一的回声抑制仍是应用票据的 AppliedToken。

## 2. 声明与列表

插件在静态 Spec 中声明 `Actions []ActionSpec{ID, Title, Icon, Accepts, Effect, Placements, PostActions, Cue, TimeoutMS}`（规则见[插件契约 §1](plugin-contract.md#1-标识能力与入口)）：

- 全限定键 `Key = pluginID + "/" + actionID`，实例内唯一；ID 为 `[a-z][a-z0-9_-]*`、最多 64 字节；Title 为纯 UTF-8、1..64 字节，不含控制字符。
- Go Action 的 `Accepts` 是 `{text, image, files, directory}` 的非空子集，不能重复。可声明 `directory`，不可声明 `directory_reference`。Lua Action 仅接受 `text`。
- 执行时，所选历史条目的类型必须在 `Accepts` 中。只有 `commit_text` 产生文本结果，其他效果返回下文定义的宿主意图。
- `Placements` (`placements` in manifests, Lua and RPC) is a **required**, non-empty unique subset of `{history.item_menu, history.context_menu, history.toolbar, history.actionbar_more, quick_panel, cue}`. Omitting `placements` or declaring unknown or duplicate values is rejected as `invalid_config`. Semantic placements are shared across platforms and mapped by each host to its native entry point:
  - `history.item_menu`: history item context menu "动作" submenu (Desktop list/grid right-click "动作" submenu; Mobile card long-press context menu).
  - `history.context_menu`: history item top-level context menu (Desktop list/grid right-click menu directly alongside Copy/Pin/Send).
  - `history.toolbar`: legacy history toolbar / detail action bar (mapped to Desktop ActionDock `...` more menu; Mobile history detail action bar).
  - `history.actionbar_more`: detail action bar `...` more menu (Desktop floating ActionDock `...` menu; deduplicated with `history.toolbar` if both are declared).
  - `quick_panel`: quick panel action list (Desktop Quick Panel; ignored on hosts without one).
  - `cue`: ephemeral time-bounded floating prompt (Desktop Cue; ignored on hosts without one). Declaring `cue` requires a valid `Cue` (`cue`) block; declaring `Cue` without `cue` in `Placements` is rejected as `invalid_config`.
  Hosts render only the placements they support and ignore unsupported ones. CLI lists and executes all enabled Actions regardless of UI placement.
- Optional `Icon` (`icon` in manifests, Lua and RPC) accepts the [plugin display glyphs](plugin-contract.md#display-icon) plus `download`. An Action can use `download` even though Desktop does not use it as a plugin display glyph. Hosts fall back to the plugin's icon or a default glyph. Unknown or malformed Action icon names are rejected as `invalid_config`.
- Optional `Effect` (`effect` in manifests, Lua and RPC) selects the result kind. In Go it determines which [`ActionContext` result method](plugin-contract.md#actioncontext-与结果方法) to call.
  - `commit_text` (default when omitted): the plugin calls `SetText(string)` once to commit a new `origin=action` history item.
  - `open_url`: the plugin calls `OpenURL(string)` once (`ctx:open_url(s)` in Lua) to return a validated URL intent without creating a new history item. Engine validates non-empty valid UTF-8, length ≤ 8 KiB, no ASCII control characters or whitespace, and strict `http://`, `https://`, or `mailto:` scheme. Calling the wrong method for `Effect`, calling neither, or calling more than once fails with `invalid_argument`.
  - `notify`: the plugin calls `SetNotice(string)` once (`ctx:set_notice(s)` in Lua) to return a single-line valid UTF-8 status notice (≤ 256 bytes, no control characters) without creating a new history item.
  - `export_file` (Go plugins): the plugin calls `ExportFile(ExportFileSpec)` once to return a validated host-owned file export intent `{PartIndex, SuggestedName, MIME}` for one source history part without creating a new history item or writing to arbitrary host paths. Engine validates `0 ≤ PartIndex < len(parts)`, safe single UTF-8 filename (≤ 255 bytes, no path separators or control characters), and valid MIME type. The host presents a native save dialog and streams the part bytes from history storage to the user-selected destination.
- `PostActions` (`post_actions` in manifests, Lua and RPC):
  - When `Effect` is `commit_text` (or omitted): **required**, non-empty unique subset of `{copy, notify, present, select, none}` (`none` exclusive).
  - When `Effect` is `open_url` or `export_file`: optional (omitted defaults to `["none"]`) and may contain only `none` or `notify` (`none` exclusive); `copy`, `present`, and `select` require a newly committed history item and are rejected as `invalid_config`.
  - When `Effect` is `notify`: optional (omitted defaults to `["none"]`) and may contain only `none`.
  Bounded host follow-up values:
  - `copy`: automatically apply the new history item to the system clipboard (Desktop passes `Apply: true`; CLI keeps explicit `--apply` control).
  - `notify`: show a lightweight completion/status toast visible across layouts.
  - `present`: open a host result modal/sheet displaying the committed result text (read through the bounded history content endpoint, never logged), plugin provenance, clipboard status, copy/view-item buttons, an explicit user-clicked "Open Link" button when the result is a valid `http://` or `https://` URL (no silent automatic browser launch), and—on desktop hosts—a locally generated QR code (expanded by default, never using external services or logging the URL) when that URL is non-loopback and within scannable length bounds.
  - `select`: select and focus the newly created history item.
  - `none`: commit to history only (or execute only the host intent for `open_url`, `notify` or `export_file`), with no clipboard write or extra host follow-up UI.
- Optional `Cue` (`cue` in manifests, Lua and RPC, required iff `placements` contains `cue`): declarative zero-wake matching metadata `{Origins, Priority?, Match?}`:
  - `Origins` (`origins`): required, non-empty unique subset of `{local_system, remote_device, explicit, external}` (`action` is excluded to prevent self-triggering loops). `local_system` triggers remain gated by user config (`desktop.cue.allow_local_copy` / per-plugin `cue_allow_local_copy`, default `false`).
  - `Priority` (`priority`): optional integer in `[-1000, 1000]`, default `0`.
  - `Match` (`match`): optional zero-wake predicate block `{RequiredTags?, Regex?, MinBytes?, MaxBytes?, MIME?}` (at least one narrowing predicate is required for `text`-only Cue actions):
    - `RequiredTags` (`required_tags`): optional unique list of non-empty tags (≤ 32 entries, each ≤ 64 UTF-8 bytes); every listed tag must be present on the persisted item.
    - `Regex` (`regex`): optional linear-time RE2 pattern (≤ 512 bytes UTF-8) compiled at registration and evaluated against the first 64 KiB of text.
    - `MinBytes` / `MaxBytes` (`min_bytes`, `max_bytes`): optional non-negative payload size bounds.
    - `MIME` (`mime`): optional unique list (≤ 16 entries) of exact MIME types or prefixes ending in `/` (e.g. `"image/"`).
  After a **persisted** history item commits (`Persist=false` items such as `builtin.security` blocks and deduplicated receipts never trigger Cue), Engine matches enabled `cue` Actions purely in memory without waking any plugin, sorted by `Priority` descending → `plugins.order` → `Key` ascending. `unicd` merges matched plugin Actions with enabled host-owned Quick Open actions (`desktop.quick_open.*`) into a single 3-action Cue slot (plugin actions rank ahead of host Quick Open on equal priority).
- Optional `TimeoutMS` (`timeout_ms` in manifests and RPC) is 0..300000. Zero uses 10 seconds. Positive values select a bounded Go invocation deadline, including plugin gate wait. Lua budgets remain unchanged.
- 无参数。需要参数的变换首版不提供。

`ListActions(ctx) ([]api.ActionInfo, error)` 返回当前已启动且具备 action 能力的插件声明（Key、PluginID、ID、Title、Icon、Accepts、Effect、Placements、PostActions、Cue），按 Key 排序。Engine 运行中可用；列表随插件启用状态变化，无需事件，宿主需要时重新查询。

## 3. RunAction

```go
func (e *Engine) RunAction(ctx context.Context, req api.RunActionRequest) (ActionResult, error)
```

`RunActionRequest{RequestID, Key, HistoryID, CancelOnContext}`，字段类型见[SDK 扩展类型契约](sdk-extension-contract.md)。`ActionResult{ItemID, HistoryID, Phase, SyncDisposition, OperationID, BackendResults, SyncError, Effect}`，`Effect *ActionEffect` is populated for `open_url` (`Kind`, `URL`), `notify` (`Kind`, `Notice`) and `export_file` (`Kind`, `Export`); these results leave `ItemID`/`HistoryID` empty, create no history and trigger no sync；其余字段与 SubmissionResult 同义：结果条目的提交与同步各自独立表达，网络失败不使 action 失败。

**来源校验**：HistoryID 必须是仍存在、未过期的历史条目，类型匹配 Accepts；不存在为 not_found，类型不匹配为 unsupported。来源条目在整个过程中保持不变，包括标签和过期。

**Execution**: Read the selected source and invoke the plugin through `Run`（Go 经 `plugin.run_action`，Lua 经 `plugin:run_action`）。同一插件实例的 action 与处理器共用串行门；Go uses the declared timeout (10 seconds by default, at most 5 minutes). Lua 沿用[Lua 运行时契约](lua-runtime-contract.md)预算。ActionContext 提供只读 Item 快照（含 Text）、`SetText`、`OpenURL`、`SetNotice`、`ExportFile`、`Host.Notify`，没有标签/策略方法。每次调用必须按声明的 `Effect` 恰好调用一次对应方法（`commit_text` 调 `SetText`，`open_url` 调 `OpenURL`，`notify` 调 `SetNotice`，`export_file` 调 `ExportFile`）：未调用、调用错方法、重复调用、非 UTF-8、空串、非法 URL 或超出限制，均为失败（`invalid_argument` 或 `limit_exceeded`）。

**结果落地**：
- `commit_text`：成功时 Engine 以返回文本建立**新条目**，来源类型 `action`（PluginID 为该插件），经与显式提交相同的流水线 commit：
  - captured 处理器照常运行（它们只标注，不会形成循环）。
  - action 结果总是入历史，处理器设置 persist=false 对它无效，否则宿主无法应用。
  - 同步按普通显式提交的策略与各后端设置决定，等同用户自己复制了一份。
  - 发出该条目的 history 事件；没有新的事件类型。
- `open_url`：不创建历史条目、不触发同步、不发 history 事件；校验通过的 URL 仅通过本次 `RunAction` 的同步返回值 `ActionResult.Effect.URL` 返回给触发方，绝不写入事件、Cue 槽位、日志或遥测。`open_url` 仅在显式用户触发 `RunAction` 时产生，自动 `captured`/`received` 阶段绝不静默打开 URL。
- `notify` and `export_file`: return the validated notice or source-part export intent defined in §2 through `ActionResult.Effect`, without creating history, triggering sync or emitting history events. The triggering host owns the follow-up.

Engine 不写剪贴板。宿主拿到 HistoryID 后调用 BeginApplyHistory 写入系统剪贴板，回读并报告结果；回声由 AppliedToken 抑制，不产生第二条历史。

## 4. 失败与幂等

插件失败、超时、panic、取消或结果非法时，不创建条目，不写历史，不发送，不影响来源。外部副作用不能回滚。处理器的 `on_error` 策略不适用于 Action。

调用方按[所在层的错误码](sdk-extension-contract.md#5-统一错误分类)处理失败。内置 Go Action 回调 panic 时，[Engine 返回 `internal`](../../engine/action_test.go)。`plugin_panic` 是[进程间 RPC 错误码](../../plugin/rpc/messages.go)。错误不得包含插件消息或正文。

RequestID 与 CommitContent 同一幂等命名空间：同键同参返回原结果，不再次调用插件；参数（Key、HistoryID）不同返回 conflict。结果条目一经 commit，其后的同步失败进入 SyncError/后端状态，不改变 action 已成功。结果缓存被驱逐后，通过 HistoryID 仍可查询并应用该条目。

## 5. 生命周期与隐私

仅 running/active 且插件已启动时可用；Stop/挂起中的在途 action 被取消，不留条目。全局 sync.enabled=false、无后端或断网不影响 action 与本机应用，只影响其结果的同步。

事件、日志和错误不含正文、路径或票据；Title 之外的 action 数据不进入状态。来源与结果正文只通过插件调用的短期流传递，普通 processor 看不到 action 的输入输出。

## 6. 待实现的契约测试

The following remains a planned contract-test checklist, not a statement of existing test coverage.

- Spec validation: cover unique keys, ID/Title bounds, Go inputs from text/image/files, text-only Lua input, all six `Placements`, `Icon`, `Effect`, effect-dependent `PostActions` and the `Cue` requirements in §2. Reject missing, unsupported, incompatible or duplicate values as specified there. Verify ListActions ordering and plugin lifecycle.
- Source validation: cover missing/expired history and types outside the declared `Accepts`; preserve the source item.
- Result validation: require exactly one method matching `Effect` (`SetText`, `OpenURL`, `SetNotice` or `ExportFile`), with the bounds in §2; invalid, missing or repeated results create no history. Verify that non-history effects return validated host intents without committing history or triggering sync.
- 超时、panic、取消不留条目；Stop/挂起取消在途调用；Lua 预算超限为失败。
- `commit_text` 新条目来源为 action，经 captured 处理器标注；persist=false 被忽略；同步按普通显式提交，网络失败不使 action 失败。
- RequestID 幂等：同键不重复调用插件，换参数 conflict。
- `commit_text` 宿主 BeginApplyHistory 应用结果，AppliedToken 回声不产生第二条历史；同步关闭时本机 action 与应用可用。
- 事件/日志/错误不含正文与路径。

## Local headless host

The [local service contract](local-service-contract.md) defines explicit submissions, transient Received reads,
independent Action application and exclusive desktop adapter generations.
A missing clipboard adapter does not restrict Engine import, commit, receive, history reads or export.
Service restart invalidates local sessions and content leases.

## Go Action source content

Go `ActionContext` also implements `plugin.ActionSource`. `Parts()` returns
ordered `{MIME, File, Name, Size}` metadata for the selected content. Names are
display names, never host paths. `OpenPart(ctx, index)` opens one indexed part at
most once per invocation. External processes may hold at most four open parts.
The existing RPC windows and stream budget apply; file bytes do not enter JSON
control frames. Empty parts return an empty reader without a binary stream.

Engine retains the selected content until invocation completion. Each reader
retains its own reference. Callers close readers; invocation completion,
cancellation, timeout and Engine shutdown revoke outstanding readers. Late opens
fail. Changed or unreadable sources fail the Action. Mid-stream source failure
terminates the external RPC session so a partial stream cannot appear complete.
Source paths and file-reference tokens never cross the Action RPC boundary.

`CancelOnContext` defaults false: caller cancellation stops waiting for admitted
work. True cancels that admitted invocation when the caller context ends. This
matches explicit commit cancellation. CLI and Desktop opt in for user-triggered
Actions. Deduplicated RequestIDs keep the existing result/failure; this does not
promise exactly-once external effects across eviction or service restart.

Only the plugin owns provider-specific upload behavior. A share Action returns
the confirmed public download URL through exactly one `SetText` call. Failed
uploads never create a success history item. A provider effect may survive local
cancellation or a later local commit failure.

Source-open failures and non-cancellation source-read failures are latched in
invocation state, including premature EOF. An Actor cannot turn them into success
by swallowing the error or returning text. The Engine checks that state before
importing a result. Deliberate early part release and invocation cancellation are
cleanup paths, not incomplete-source failures.

Closing an unread or partially read Go source reader uses nested
`action.close_part`; the response confirms that its host reader and live-part
slot are released. Full reads still finish with END. See the
[RPC release contract](plugin-rpc-contract.md#early-release-of-an-action-source-part).
