---
paths:
  - go.mod
  - engine
  - internal
  - plugin
  - plugins
  - app/desktop/boardui
  - app/desktop/cmd
  - app/desktop/e2e
  - app/desktop/internal
  - app/service
  - bindings
  - tools/dev/run-ios.sh
  - app/harmonyos
  - e2e/mobile/harmony.py
  - e2e/mobile/harmony_peer.py
  - e2e/mobile/harmony_scenes.py
  - app/android
  - app/ios
  - app/mobile
  - app/mac/Package.swift
  - app/mac/Sources
  - .github/workflows
  - e2e/cli
  - tools/bench
  - tools/docscheck
  - tools/hooks/pre-push.sh
  - tools/hooks/lint-files.sh
  - tools/hooks/pre-commit-lint.sh
  - tools/hooks/golangci-lint.sh
  - lefthook.yml
  - tools/enginecheck
---
# 仓库布局与依赖边界

unic 使用 monorepo：平台无关的 Go 核心位于根目录，各端宿主位于 `app/<平台>/`，由宿主装配核心并负责系统集成。

## 现状

- 根 `go.mod` 的模块路径为 `github.com/uniclipboard/unic`。移动端的 Go `gomobile` 绑定作为嵌套子模块位于 [`bindings/`](../../bindings/go.mod)（`bindings/mobile`，使用本地 `replace github.com/uniclipboard/unic => ..` 而不检查入库 `go.work`）；根模块 `go test -race ./...` 仅覆盖核心、插件和桌面端的 Go 测试。
- `engine/` 是公开 Go SDK，管理生命周期、设备信任、历史、处理流水线与同步调度；根 `internal/` 放核心实现及内置插件。`plugin/` 提供独立进程插件 SDK、RPC 和设置 Schema 工具，`plugins/` 放插件示例及开发说明。
- The root module and mobile bindings use Go 1.27.5 and the same Tailscale revision. During Tailcat client shutdown on Windows, the network monitor releases its mutex before waiting for system callbacks. This lets callbacks finish while an incoming identity handshake waits to read the local address.
- The Tailscale fork used by both modules delivers incoming TCP for an assigned Tailcat address in the 4via6 range to the local listener. Existing credentials and addresses remain valid, and forwarding to non-local 4via6 addresses retains the IPv4 target checks.
- Root `internal/v1migration/` provides old-history migration through the in-process `unic migrate` command. It includes desktop profile discovery and platform credential reads, such as macOS Security.framework. Engine does not import it. There is no separate migration program. CLI and Desktop setup share `Source.Run`, including automatic safe tag and color completion on every migration run.
- `app/service/` contains the UI-free CLI and service. `app/desktop/` contains the `unic-desktop` launcher and window roles, the resident `unic-helper`, reusable native BoardUI controls, application composition and native integration. Shared local protocol, configuration, paths and content conversion live in root `internal/local*` packages.
- `engine.Settings.Validate` validates Engine business settings. `internal/localconfig.Config.Validate` validates host settings and calls it. Engine does not parse TOML or watch configuration files.
- `app/mac/` 是独立的 Swift Package，保留 SwiftUI 界面与插件设置表单的实验代码，尚未连接 daemon；该客户端路线已取消，停止推进服务接入，现有实验画面不作为最终界面规格。
- The [Android app](#native-android-application) uses Kotlin and Compose. The [iOS app](#native-ios-application) owns its Xcode project and native extensions. Both use [the mobile binding](../../bindings/mobile/engine.go).
- [Development builds](../../app/android/README.md) keep generated projects and installed binding copies local to each worktree. The [binding cache](../../bindings/scripts/mobile-cache.py) keys private builds by the selected Go sources, embedded files, module metadata, build recipe, tool versions and target architectures. It verifies the files before reuse. Production builds bypass this cache. The [iOS build settings](../../app/ios/Config/App.xcconfig) default to the development identity.
- Before starting the Engine, the Android host registers a Java network interface provider through the mobile binding. Tailcat reads a fresh interface snapshot from this provider because the Android app sandbox restricts Go's direct interface enumeration.
- The [E2E catalog](../../e2e/CASES.md) routes behavior changes to the owning test suites. [Test plans](../guidelines/e2e-development.md#handoff-template) record coverage and replay evidence. Repository docs checks validate suite links and script membership. The runners own behavioral assertions.
- [Local Git hooks](../../CONTRIBUTING.md) verify each pushed branch tip in a detached checkout. After a commit, documentation checks run alongside formatting of changed Go files and incremental lint of their owning packages. For TypeScript, JavaScript, Swift, Kotlin, Python and shell scripts, installed linters check only changed files. Missing tools produce warnings. Pre-push can consume one matching success for the same base and tip within ten minutes. Otherwise it checks the actual push range before sending the branch.
- The [PR checks workflow](releases.md#pr-check-trigger-boundaries) runs Linux fast checks, repository docs verification, React Doctor, docs-site, fast Go lint and SQLite schema verification for PRs and merge groups. Matching release paths also trigger an independent Linux metadata and branch check on PRs. Neither workflow runs macOS jobs on PRs.
- [Formal verification](../../formal/README.md#pr-ci) runs during development for modeled F1 and all F2 and F3 changes. Git hooks and PR checks do not run TLC.
- [Ten merged PRs](releases.md#ten-merged-prs) runs release acceptance for every ten PRs merged into `main`. A daily fallback checks the exact main SHA unless a verified full run already passed for it. Daily success or verified reuse resets the ten-PR count at the checked SHA. Acceptance covers all registered formal models and local protocol regressions, Go race tests, Desktop smoke, full Desktop DesignSpec, packaging and mobile acceptance. Desktop and CLI releases require successful pixel checks even when reusing prior evidence. Nightly and manual Full checks independently run diagnostics including DesignSpec and [memory and latency checks](desktop-benchmark.md#fixed-native-memory-checks). Before release, the gate runs packaging checks for the requested products unless verified results already cover the candidate and products. Release preparation pins that source. Builds and upgrades use the checked release PR head, so later merges into `main` stay out of the release. The full report compares planned and observed checks.
  During a partial rerun, GitHub can list a successful dependency again with a new creation time. The [receipt check](../../tools/ci/pr_comparison.py) uses the earlier attempt only when both successful records have the same job name, start and finish, and the execution finished before the later record was created. It counts that work once. A new execution requires its own receipt.
  The [local PR preflight](../../tools/docscheck/pr-preflight.sh) takes the [final PR description](../../CONTRIBUTING.md#submit-a-change) from a file, checks the working tree and whitespace, and fetches `main`. It passes the body to docscheck via `DOCSCHECK_PR_BODY` and the fetched commit via `-pr-tip-base`. The checker compares the tip and its review trailers against a temporary merge tree without changing the checkout.
  The [merged PR audit](../../.agents/skills/unic-pr-checks-audit/SKILL.md) reviews CI evidence independently of the full matrix.
  The repository docs check compares each reviewed page and its tracked paths between the PR branch tip and the merge preview. When `main` changes a tracked path, update the PR branch, review the page again, and wait for the new check before merging, even if the page text is unchanged. After a two-parent merge, the push check accepts the branch tip's verification only if the page and its tracked paths match the merged tree. See the [architecture verification procedure](README.md#verification).
- The [isolated macOS build](../../.github/workflows/macbook.yml) checks the guest account and network before building a temporary CLI on manual dispatch. The controller verifies the caller, event, revision, run, attempt and job before provisioning a disposable Apple silicon VM.
- The [release workflows](releases.md) and [Desktop benchmarks](desktop-benchmark.md) use the VM for selected ARM64 jobs, including packaging and update rollback in the [batch workflow](../../.github/workflows/batch-checks.yml) and memory checks in manual Full checks runs. iOS Simulator builds and tests use dedicated guests with `UNIC_MACBOOK_IOS=on`. Alpha IPA signing and TestFlight upload use separate guests with `UNIC_MACBOOK_IOS_SIGNING=on`. Only the signing job imports the distribution identity. Joint Desktop and CLI Alpha signing requires a separate `UNIC_MACBOOK_SIGNING=on` opt-in and dedicated disposable guests. Set the repository variable `UNIC_MACBOOK=off` to send new jobs back to GitHub-hosted runners. Cancel already queued jobs separately. The manual diagnostic remains available.
- [Mobile build and acceptance](../../.github/workflows/check-mobile.yml) verifies the bindings and exercises native Android and iOS builds. The [mobile E2E runner](../../e2e/mobile/README.md) records build and test receipts.
  The Android CI demo build isolates its Metro transform cache from the native build. The iOS live history flow retries the Auto-send copied step once if the off-state assertion fails. Each attempt taps only while the switch is on. With Auto-send copied off, the flow grants Paste from Other Apps in the disposable simulator's Settings and verifies that only an explicit read adds the next clipboard value to history.
  The [physical paste case](../../e2e/mobile-to-desktop/README.md#physical-mac-and-android) uses a separate Android clipboard fixture. Its receiver accepts only a platform paste and reports a match without exporting clipboard data. The optional permission control targets the dedicated test UID.
  The iOS controller prepares the live suite with a fresh shell installation, an empty pasteboard, and a health check of the XCTest runner before the mobile engine opens the shell. Android requires an initial driver snapshot and the setup control before recording. Both platforms use the same device session as the single worker and leave the first assertion to the flow. The iOS live suite allows 60 seconds per driver action, including foreground requests. First-run taps are sent at most once. During the iOS transition to Settings, only the foreground request may repeat once on ACTION_FAILED. The mobile runner exports driver preparation timings, step durations, poll counts and accessibility node counts without arguments or screen text. It keeps sanitized failure traces and validated failed-attempt video for opted-in synthetic flows. It collects captures before checking JUnit counts, including separate run-level errors. Interactive stepping and MCP observation use a disposable device outside CI. The live and migration suites launch the standalone clipboard fixture with a synthetic sample or an empty pasteboard and verify the per-launch write marker and pasteboard read-back before driving Unic. The fixture may repeat a failed simulator inventory check once before launch. Both the controller and the flow report fixed fixture error codes. The fixture writes from a separate app, so the history flow still exercises iOS paste permissions.
- Desktop batch smoke runs the curated suite and affected isolated cases in four duration-balanced shards. The smoke and nightly suites each verify one shared build across their shards. [Nightly Desktop acceptance](../../.github/workflows/desktop-e2e-nightly.yml) runs the full isolated catalogue in six shards, full DesignSpec and six-target native acceptance on Windows, macOS and Linux. Both Ubuntu workflows share a five-minute package bootstrap step that restricts APT to Ubuntu sources. It checks for installed dependencies and a matching package cache. On a miss it tries the Azure Ubuntu archive first, falls back to the official Ubuntu archive if the download fails, and installs from the downloaded packages without further network requests. See the [Desktop E2E contract](../contracts/desktop-e2e-contract.md).
  The `settings-cloud-relay` case starts its short credential expiry window after the first authenticated relay request, so daemon startup cannot consume that window.
  The case publishes simulated fixture changes to the retained view before sampling rendered controls. It checks the switch's disabled state and fixed bounds while provisioning is held.

### Engine state ownership

`engine.New` assembles the services directly. The plugin pipeline processes both captures and receipts and publishes eligible cues. Receive imports LAN roots through Content directly. Submission completes the result
of a local request. The operations request index retains it. Delivery tracks
dispatch targets and attempts. Receive owns inbound installation and decides when to acknowledge a transfer.
Transport selects link evidence and sends acknowledgements. The relay manager
owns fleet replacement and draining. Receive checks mailbox identity against
the active fleet. Devices supplies session authority. The originating LAN
coordinator rechecks policy at publication. Clipboard
tracks host application tickets and reports. A local commit need not create a dispatch. A receipt does not
prove a host write. History retention and content lease lifetime are
separate. See the [pipeline](pipeline.md) and [Engine contract](../contracts/engine-contract.md).

Clipboard constructs one `PeerState` before Receive and Submission. Receive
uses its checkpoint, application slot and recent fingerprints. Clipboard
checks for matching receipts before it admits a submission. Clipboard sends paste notifications directly to the plugin chain.
Devices owns both the pairing offer and candidate retry timers.

Runtime coordinates the owners under the lifecycle lock. History owns its
expiry timer. Clipboard invalidates pending applications and observations on
suspension. Runtime retires the generation before it cancels work, drains
commits and stops the relay and enrichment workers. Stop waits for workers
before stopping timers. Once stopping begins, the publication lock prevents
runtime mode changes and submission cancellation. Plugin edits require
configuration admission. Retained submissions remain readable until Close.
Close drains admitted calls and holds the plugin
change lock through teardown. The plugin manager releases directory locks after
storage closes. Runtime releases the profile lock last.

The [public data contracts](../contracts/engine-contract.md#public-data-contracts)
live in `engine/api`. Hosts and Engine services import this package directly for shared types and constants. The root SDK exposes operations and manages resource lifetimes.
The SDK and services share host capability interfaces for file sources,
tracing and relay authentication. Hosts own the implementations. The SDK
adapts callbacks that cross the public error boundary.
Device operations, content imports, clipboard writes and history queries use the same public inputs
as callers. The SDK and policy service attach their own validation methods
to the field layout defined by `api.Settings`. The SDK translates internal
errors. Each event reader copies queued object references before delivery.

A subscription registers its reader at the revision captured under the runtime
lock. Operations detaches mutable data before unlock. The SDK then sorts and
projects those operations, oldest first in state and newest first in lists.
Each call to `Snapshot` returns an independent copy of the initial state.

Delivery builds a fresh backend list under the runtime
lock. The SDK returns that list directly. Receive validates the declared parts
before admission and owns staging. On completion it copies representation
bytes and records file metadata and paths. The SDK retains the inbox
methods and translates internal errors.

## 不变量

- 应用依赖核心，根 `engine/`、`internal/`、`plugin/` 不得依赖任何 `app/*`。
- Share a data type when the SDK and service agree on its semantics and representation. Keep separate models for distinct lifetimes, protocols, or error visibility. Keep `engine/api` independent of Engine runtime and services. Its direct repository imports are `sourceapp`, `plugin` and `engine/api/directory`. The directory package owns the manifest, decoding and validation rules and has no repository dependencies.
- `make arch-check BASE=<commit>` compares the public SDK, named type identity and internal dependencies under the default and `unic_e2e` builds. A03 rejects new one-to-one copies of exported `*Request` values from `engine` or `engine/api` into untagged scalar structs with no methods and one internal parameter use. It matches direct conversions and field copies, including named scalar conversions. Existing matches are listed separately. A04 (single-use mappings), A05 (private delegates) and A06 (collection copies followed by allocations sized from the same field) prompt review only. These checks cover the loaded Go files and do not measure runtime cost.
- Application-specific Desktop packages live in `app/desktop/internal/`. The reusable native control package is `app/desktop/boardui`; it has no Engine or service ownership. Core packages and UI-free commands must not depend on either UI path. Cross-platform business capabilities use the public SDK or protocol. The existing migration exception is root `internal/v1migration/`.
- `engine` 的传递依赖不得包含应用包、mygo、fsnotify、TOML 解析器、tailcat 会话层 `internal/session` 或传输层 `internal/tcnet`。`engine/boundary_test.go` 检查这条边界；内置后端由宿主显式装配。
- 系统剪贴板、托盘、GUI、本机 HTTP/socket 服务和配置文件管理属于宿主；核心只接收类型化设置和宿主通过 SDK 提交的观察、应用结果。
- 根核心包不依赖 `bindings/` 或 `app/*`。`bindings/` 作为嵌套 Go 模块封装 `engine/`、`builtin.tailcat`、`builtin.classify`、`builtin.preview` 与 `internal/v1migration/` 供移动端调用；构建脚本用 `GOWORK=off`（不提交常驻 `go.work`）。
- 每个应用维护自己的 README 与 AGENTS.md，根文档维护总览和跨端约束。

## 代码地图

| 路径 | 职责 |
|---|---|
| [`engine/api/`](../../engine/api/) | Shared IDs, codes, runtime state, settings, operations, clipboard, content, history, actions, plugin configuration and observability data |
| [`engine/api/devices.go`](../../engine/api/devices.go) | Device snapshots, binding policies, approval inputs, candidates, channels and pairing values |
| [`engine/api/transfers.go`](../../engine/api/transfers.go) | Plugin instance ID, transport and target enums, backend status, and temporary transfer data |
| `engine/engine.go`、`types.go`、`options.go` | 公开 SDK 入口、类型转换与各领域服务直接装配 |
| `engine/internal/`（`runtime`、`events`、`policy`、`operations`、`content`、`observability`、`plugins`、`history`、`devices`、`delivery`、`submission`、`clipboard`、`receive`、`transport`、`transport/{lan,relay}`、`fault`、`ids`） | 单向无环的 Engine 内部单所有者领域模块（由 `tools/enginecheck` 守卫） |
| `engine/boundary_test.go` | 公开 Engine 的传递依赖边界测试 |
| [`tools/enginecheck/`](../../tools/enginecheck/) | Compares Engine source trees and reports changes in SDK compatibility, dependencies and redundant request mappings. |
| `internal/store/`、`identity/`、`wire/`、`clip/` | SQLite、设备身份、线协议与内容模型 |
| `internal/session/`、`tcnet/`、`rendezvous/`、`plugins/tailcat/` | 内置 tailcat 后端的会话、传输、配对码与装配 |
| `internal/plugins/`, `internal/luavm/`, `internal/luaplugin/`, `internal/pluginproc/`, `internal/peerbackend/` | Built-in plugins, Lua runtime and plugin adapters |
| `internal/localapi/`, `localconfig/`, `localpaths/`, `localcontent/` | Shared local protocol, configuration, paths and content conversion |
| `internal/clipboardintegration/`, `servicelifecycle/` | UI-independent clipboard state machine and service generation control |
| `internal/observability/` | Service-owned logs, metrics, analytics and deployment binding |
| `internal/v1migration/` | Old-history migration for `unic migrate`, including platform credential reads |
| `internal/servicelaunch/`, `webtransfer/`, `syncdiag/` | Shared unicd launch primitives; temporary-transfer web protocol; sync diagnostics records |
| `plugin/`、`plugins/` | 插件 SDK、RPC、设置 Schema 与示例 |
| `app/service/cmd/`, `app/service/internal/` | UI-free CLI, service entry point and host assembly |
| `app/desktop/cmd/`、`app/desktop/internal/` | Go 桌面命令入口与宿主实现 |
| `app/mac/` | 停止推进的 SwiftUI 实验原型与设置表单样例 |
| `bindings/` | Nested Go module exposing `gomobile`-compatible Engine & setup/v1 migration bindings (`UnicCore.xcframework` / `unic-engine.aar`) |
| `app/ios/` | SwiftUI application, independent Xcode project and native extension targets |
| [Android 原生首页](../../app/android/README.md) | 独立的 Compose 工程，拥有 [Kotlin 宿主](../../app/android/host/src/main/java/app/uniclipboard/engine)、私有 Binder 和 Go AAR 构建输出。实验包只在专用空白模拟器初始化，默认开发包不含样本。置顶、标签和删除均检查记录版本。选区保留在 UI 进程。[HomeRoute](../../app/android/src/main/java/HomeRoute.kt) 连接系统事件和发送协调器。[HomeContent](../../app/android/src/main/java/HomeContent.kt) 读取首页状态并上报操作。[HomeViewModel](../../app/android/src/main/java/HomeViewModel.kt) 在配置变化时保留查询、历史页、选择和发送面板。设备和设置根页重复选中当前栏目时保留现有内容，不触发刷新。搜索进出使用页面转场，编辑和筛选仅更新局部动效，旧查询退出时释放预览订阅。长按预览内置顶时保留遮罩，按记录 ID 移动网格卡片。标签写入成功后保留旧列表直到重新读取完成。发送面板关闭后合并积压的历史通知，保留可见卡片直到新快照就绪。分页结果按请求归属应用，预览缓存按记录版本和展示模式区分，容量上限 2 MiB。系统分享使用临时只读 URI。拍照、选图及文档选择走宿主的文件导入通道，显式读取剪贴板走观察通道。设备发送沿用 Engine 的信任、提交和回执规则。多选时禁止无目标的剪贴板读取。历史重发按设备取消，草稿提交按批次取消。[SectionController](../../app/android/src/main/java/SectionController.kt) 管理底栏、设备详情、设置导航与前台请求。[SectionRepository](../../app/android/src/main/java/SectionRepository.kt) 复用 Binder 读取设备和设置，按各自版本提交更改并刷新。开发包通过已有 Engine 接口处理扫码、配对码、普通跨网连接的显式批准和取消配对。绑定后台设置并根据前台事件刷新。系统重启或更新后，[恢复接收器](../../app/android/host/src/main/java/app/uniclipboard/engine/BootRecoveryReceiver.kt) 仅在已开启后台同步、常驻通知可用且没有主动停止或暂停记录时请求恢复。实验包的配对入口只提供说明。直装、Play 和 F-Droid 均从本工程构建。 |
| `e2e/cli/`、`tools/docscheck/` | CLI 多进程端到端验证与文档/知识闭环检查（含 `LESSONS.md` 格式、容量与晋升阈值校验） |
| `e2e/real/` | Node-configured real-machine CLI testing over local processes and SSH; see [architecture](real-machine-testing.md) |
| `tools/bench/` | Engine, Service, Desktop and Sync measurements through `./bench`, including native Desktop sampling and Parallels orchestration. See [architecture](desktop-benchmark.md) |

## 规格与背景

## Desktop layout demo

`unic-desktop-demo` opens the native desktop layouts with in-memory fixtures.
`app/desktop/internal/desktopdemo` owns preview startup and fixture builders. `app/desktop/internal/desktopui` composes the main window. Its five workspaces own their controls. `desktopui/panel` composes Quick Panel independently. The host supplies application sessions for both entries. The independent `unic-desktop-demo` command runs the production workspace and Quick Panel views against an in-process local API handler. The production dependency graph excludes demo packages. See the [Desktop workspace demo](desktop-runtime.md#desktop-workspace-demo).
Manually dispatched [Desktop PR previews](../../.github/workflows/ui-preview.yml) also use `unic-desktop-demo` to open frameless Action Cue, Receive Cue, Floating Stack control bar, and cursor-card windows. These surfaces reuse the production Cue and Stack views with synthetic state. The preview planner selects them for directly affected paths, including when the LLM is unavailable. Stack control-bar navigation updates the preview selection in memory. Native process and system integration require separate acceptance evidence. See the [AI UI preview guide](../../tools/uipreview/README.md).
Scheduled runs and manual dry runs of the preview seed harvest both validate the merged candidate baseline in the CI checkout. Dry runs skip branch pushes, harvest PR creation and updates, and source PR relabeling.
The public native `boardui` package supplies shared controls and source-generated semantic resources. `internal/desktopkit` supplies application-only compositions over those controls and mature mygo behavior primitives. Main GUI, setup, Quick Panel, preview and component demo use one BoardUI content presentation on Windows, macOS and Linux. The former three-skin package, token snapshots and skin selector are removed. Color mode still supports system/light/dark. See [native BoardUI presentation](#native-boardui-presentation).

The main demo opens the shared workspaces in a 1100×720 window. Desktop history uses the outlined Remix star for the Favorites sidebar, commands and item indicators. The demo keeps synthetic favorites in memory. The production binding persists them in Engine history. Native window decoration, Linux session capability adaptation (`SessionCaps`), rounded ordinary contours with maximized/tiled edge straightening, and reserved caption areas belong to `internal/windowchrome` and the OS host. On macOS, History and Settings own one unified toolbar/traffic-light band at the window top. On Windows and Linux (with `desktop.system_window_frame = false`), History, Settings, and Devices share the same unified single-row Unic application toolbar without an extra title strip, placing fixed trailing controls on Windows and session-adapted host window controls per desktop button layout on Linux. There is no separate application-name title row on ordinary pages. Real system traffic lights remain on macOS; the sidebar and collapsed toolbar clear their native safe area. Setup extends its panel backgrounds to the top; startup retains a padded fallback drag region; native title-bar presentation is hidden by default. Content controls no longer select platform glass surfaces, stroke widths, typography or system-menu styling. In-content Select/action/context menus use the BoardUI presentation; tray/system menus remain native.

Application-owned Desktop windows are created through `internal/windowchrome`. On Linux, the custom main window, Quick Panel list and its preview and Actions flyout share surface setup and clipping. The panel uses a frameless, fixed-size window. mygo owns the flyout's parent, placement and focus behavior. The Update window uses the system frame.

Sidebar navigation keeps one caller-owned selection. Navigation rows and the
full-width More button draw keyboard focus rings inside their bounds. The scroll
viewport preserves all four edges when the control is fully visible. Standard
selected rows use a quiet neutral surface and an accent leading icon. The
34-DIP marketplace row uses an accent selection surface. Plugin rows can show
the plugin's own image or glyph.

The main Desktop shell keeps workspace switching in a 48-DIP Activity Rail
(`38×38` buttons, 17-DIP icons) beside a 196-DIP contextual sidebar (244-DIP
merged ultra-narrow drawer) across macOS, Windows, and Linux
(`desktopkit.DefaultShellChrome`). Below 540 DIP of zoom-adjusted window
width, workspace buttons move into the sidebar overlay. In both layouts, the
selection indicator animates between History, Devices, Plugins, and Audit Log
when reduced motion is off. It moves immediately when entering or leaving
Settings. The rail shows pending device approvals, plugin updates and settings
warnings. The quiet 28-DIP toolbar button toggles the contextual sidebar.
Escape dismisses the active
overlay or detail before workspace navigation. The plugin marketplace uses
list and detail navigation below 760 DIP. See [online plugin marketplace](desktop-runtime.md#online-plugin-marketplace).

The sidebar scroll body reserves space for its overlay scrollbar. Standard
navigation uses 30-DIP rows, 13-DIP `body-2` typography, 16-DIP icons and
8-DIP tag swatches. Section commands align with row counts. The More row
uses a trailing chevron. Built-in content tags default off in the sidebar.
Users can show them from the tag manager. Sidebar tag labels omit redundant
`#` prefixes.

The history toolbar retains command hit targets, search disclosure and list/grid switching. The search model in `desktopui/internal/browse/editor.go` handles @ devices, # tags, / types, on: time and ext: extensions; candidates, counts, badges, keyboard completion, literal fallback and caret-preserving edits share the existing filter state. One Escape clears the search text and conditions and dismisses open candidates. Escape in an empty focused search returns focus to the history area in the wide toolbar. In the narrow toolbar, it collapses search and focuses the search trigger. Badge removal resets its dimension; Backspace in an empty query removes the last badge while preserving other dimensions. Native modifiers remain host-specific.

The inline search slot requests 456 DIP before the toolbar distributes spare width to the surrounding spacers. The slot shrinks when the heading, history commands or host caption controls need room. The search field fits full condition badges or their short labels into the measured slot while budgeting 120 DIP for query text and reserving space for the clear button. If short labels do not fit, the filter button retains the active count and its popover lists the active conditions with individual removal controls. Resizing retains the query and selected conditions.

The history tag registry is shared by sidebar visibility, search candidates, list/detail badges and assignment. The management table preserves filtering, sorting and fixed-column behavior. Column growth remains bounded by the viewport and keeps a flexible trailing column where needed. Application modals/sheets use mygo focus scopes and source-bound surfaces; they are product compositions, not claims of the source-unavailable generic BoardUI Modal API.

Below 900 DIP (`desktopkit.SidebarOverlayWidth`) the sidebar collapses into an overlay drawer with layered depth enter/exit motion and gentle canvas recede matching the floating detail drawer (respecting `ReduceMotion`, with transparent light-dismiss and Escape handling). Below 760 DIP history list/detail share one pane. Device management opens as a full-window page. The approval queue entry scrolls with the roster. The sync channel status card stays in the sidebar footer. Selecting a row opens its details in a centered workspace up to 780 DIP wide. Below 760 DIP the roster and workspace share one pane. The pairing sheet handles invitations and pairing. Escape closes the active menu, sheet, dialog, or inline rename first. In single-pane mode Escape returns from the details to the roster. Otherwise Escape returns to history even when no control has focus. Compare the complete fingerprint before accepting a pending device. See [pairing cat traits](identity-and-trust.md#pairing-cat-traits). The animated sidebar viewport owns clipping while its inner body owns padding, so collapse does not leave a final padding jump.

Application scroll, list and grid factories share the indicator policy in `desktopkit/scroll_indicator.go`. Scrolling shows a 4-DIP indicator. Moving the pointer within 16 DIP of an overflowing edge reveals a 6-DIP thumb without wheel input. The full 12-DIP lane accepts presses. Pressing the thumb increases contrast without shifting or widening it. The indicator stays visible while the pointer is near the edge or the scrollbar is held. After 600 ms of inactivity away from the edge it fades out. Width and opacity transitions take 110 ms and respect reduced motion. Each scroll state has its own indicator. The History results pane owns the list or grid indicator and its idle timer. Updating a preview at the same scroll position preserves the fade deadline. History keeps the list or grid mounted during a scrollbar press and applies pending row updates after mygo presents the final drag position.

History list/grid retain a scrollbar gutter, stable IDs and viewport reporting. The unified 44-DIP history toolbar (with 30-DIP host caption buttons on Windows/Linux, 10-DIP leading inset aligned to the 48-DIP rail, and `(14, 14)`-DIP traffic lights on macOS) integrates a centered unified search-and-filter omnibar (`SplitViewProps.SearchCentered`, `TokenSearchFieldProps.Unified`) combining live token search (`#`, `@`, `/`, `on:`, `ext:`), inline removable condition chips and a built-in filter funnel popover with live prospective counts, replacing the former standalone second filter row. Toolbar density adapts deterministically to effective available content width (`desktopkit.ToolbarLayout`, accounting for docked sidebar, zoom scale, macOS traffic-light clearance and Windows host caption buttons): compact widths (`< 600` DIP) tighten spacing, hide decorative shortcut pills and compact the single-pane back button; narrow widths (`< 480` DIP) collapse idle search to a compact trigger (or accent active-condition badge) leaving draggable titlebar space, and expand into a full-width search takeover with a collapse button (`收起搜索`) on click, `⌘F`/`Ctrl+F` or filter interaction while preserving host caption controls and collapsing cleanly on empty Escape or outside blur without discarding active filters; ultra-narrow zoomed widths (`< 360` DIP) fold secondary history commands into the overflow menu. Switching between list and grid plays a directional horizontal slide (`±28` DIP, respecting `ReduceMotion`) while smoothly revealing/hiding the compact grid card-size slider. In history list mode, `GroupedList` renders inset rounded rows (`ItemListItem.CardRow`) with soft blue tinted border selection, source application icons with content-kind corner badges (or image thumbnails), deduplicated single-line excerpts, user tags and hover quick copy, paired with a detail pane that shares the semantic link card, 3-column facts strip, subtle micro-slide switch and floating pill dock. In history grid mode, `GroupedGrid` renders semantic cards (origin application icon/name or content-kind fallback where applicable, deduplicated short text, inset code and file previews, enriched link and video metadata cards, full-bleed image thumbnails, user tags, pinned mark and hover quick actions), and clicking a card opens a floating inset full-height detail card (`8` DIP margin, `12` DIP radius) covering the trailing titlebar band (`SplitViewProps.Drawer`) with layered depth enter/exit motion (exit-retained slide + gentle canvas recede, respecting `ReduceMotion`), a 48-DIP integrated top bar, pager, direction-aware micro-slide content switching, semantic preview, compact facts, tags, delivery status and the floating pill action dock.

The demo contains History, Devices, Audit, Plugins and Settings. It connects the production local API client to an in-memory handler. The demo host disables native clipboard writes and global shortcut registration. Build success alone establishes no native visual or interaction acceptance. See the [demo guide](../../app/desktop/UI-DEMO.md), [component contract](../contracts/boardui-native-contract.md) and [production migration receipt](../exec/boardui-production-migration.md).

## Live desktop composition

A fresh Desktop profile opens the first-install setup in the independent GUI process before starting the tray-owned service or clipboard adapter. This gate applies to both normal and lightweight startup. Onboarding presents a 7-page full-bleed 13px pixel-matrix tour culminating in “开始使用”; if v1 data is detected, a confirmation dialog prompts the user to either open the single-screen offline v1 migration view (left step rail + right status pane showing directory/scope confirmation, passphrase fallback, importing, verification, and complete/partial/cancelled/failed results) or skip straight into history without a post-onboarding preparing hold. Setup and history reuse one native window at 1100 × 720 (with compact responsive layouts below 700 DIP). After setup completion, the normal desktop opens the shared history composition directly. It has no recurring unlock gate.
`internal/climigration` owns the profile initialization receipt and the shared
offline migration transaction. Desktop and CLI use the same initialization
outcome. The Desktop setup screen uses BoardUI, and `session_gui.go` coordinates
setup, runtime startup, and later migration. A first-run import still opens the
setup screen until the user completes or explicitly skips it. A successful
import allows the current Desktop result screen to remain visible until the user
chooses to enter history.

`desktop-setup.json` keeps Desktop preferences. The shared receipt recognizes
the legacy Desktop completion flag and preserves any pending import. A regular,
nonempty database with neither receipt still identifies a historical Desktop
profile. A pending first import takes precedence over database presence.

See the [setup execution receipt](../exec/0026-first-install-setup.md) for acceptance limits.
Quit uses a window-scoped platform command-Q shortcut, including when no view control has focus.
The main window uses Command+1/2/3/4 on macOS and Ctrl+1/2/3/4 on Windows and Linux to open History, Devices, Plugins, and Audit Logs in that order. Command/Ctrl+Shift+F opens Favorites in History. The shortcut settings allow users to override these defaults.
The role entry point binds `desktopapp/window` to `desktopui.NewDesktop`.
Each opening owns its worker queue, event subscription and cancellation.
Feature sessions schedule service reads. The serial owner applies replies.
The renderer uses `desktopmodel/window` to observe display values and send
actions. It keeps interaction state and render resources. A Quick Panel
opening has no main-window workspace. See [window ownership](desktop-runtime.md#window-ownership).
The [wake owner](../../app/desktop/internal/desktopui/internal/wake/owner.go)
holds a weak mygo context and combines pending posts for one opening.
The view thread applies worker results. The [shared binding](../../app/desktop/internal/desktopui/internal/opening/deadlines.go)
schedules recovery, page retries and loading indicators. Only the main
window contributes [workspace deadlines](../../app/desktop/internal/desktopui/live_wake.go),
including invitation expiry. Cancelling a session stops its wake timer.
The panel handles search debounce, blur and delayed previews separately.
`desktopapp/history` owns pagination, reconciliation, bounded previews and history changes. `desktopapp/delivery` tracks submissions, retries and operation receipts.
The event stream requests fresh snapshots; an independent 30-second revision check also covers lost events without a frame heartbeat.
Initial reads and changed queries show loading. Timer/event reconciliation and pagination keep existing history visible without adding a loading row. The quick panel uses the same foreground-loading state. Cancellation and completion clear only the matching read generation.
The history list has no manual refresh button; event updates and periodic reconciliation refresh it automatically.
History delivery details and stored sync-channel details start collapsed. Explicit disclosure stays open as the displayed operation updates for the same history entry. A device send with an unavailable outcome uses neutral styling. Its row shows Offline when the current device snapshot reports a disconnection, or Not delivered otherwise. A device send blocked by local sync policy before transfer starts shows a neutral status that says sync was paused on this device and the content was not sent. Desktop uses the recorded target error and transfer progress for this status. Device retry remains available. A completed local write awaiting a receipt retains its unconfirmed status, and explicit transfer errors retain their error styling.
Selected single-image files use the same image frame and Quick Look as image records, with their filename and actual dimensions. File previews retain their stored kind, type filters and file-copy semantics. They follow the [history image preview limits](desktop-runtime.md#history-previews). Unsupported, corrupt, oversized and multi-file payloads retain the file list.
Refresh preserves loaded page depth. Query changes discard results for obsolete filters.
The Devices page owns selection, approvals and invitation controls.
The window binds its actions to the device session and shared write queue.
The Plugins page owns the selected instance, form display and icon cache.
The window shares its name and icon lookups with Devices and History.
The [Settings page](../../app/desktop/internal/desktopui/internal/settings/page.go) owns section navigation, drafts and About. The window binds native actions and submits host configuration edits through its revision-checked writer.
Helper watches the login preference. On Linux and Windows it asks the verified launcher to register itself. macOS uses the application bundle.

Notification settings place the permission status pill and a subtle refresh action in the group header, with dedicated settings rows for opening OS notification settings and sending a test notification. While the page is open, a view-owned timer wakes it for the next passive permission read five seconds after the previous result is applied. Initial reads withhold the unknown badge below 120 ms, and subsequent reads keep the last permission result visible during reads and after read errors. Passive reads leave the controls unchanged while pending. Manual refresh and explicit host actions guard re-entry immediately and show in-place busy feedback after 120 ms while preserving button bounds. Opening system settings uses primary emphasis only while permission is denied. Test notification delivery and opening system settings require explicit actions.

### Desktop languages

The shared desktop composition supports Simplified Chinese (`zh-CN`), English (`en`), Japanese (`ja`), Brazilian Portuguese (`pt-BR`), Russian (`ru`) and German (`de`). General settings provides a language selector with native language names. When `desktop.language` is empty or unset, the desktop chooses the first supported language matching the OS preferred languages (`mygo.App.PreferredLanguages()`), falling back to `en` when the OS list contains no supported language (or `zh-CN` when no OS language list is available, such as headless tests). Unsupported nonempty language codes fail configuration validation.

`desktop.language` persists through the existing revision-checked configuration API. A successful save updates the main window and quick panel through the normal configuration refresh, without a process restart. When the resolved language changes, the main window recomposes its workspace so controls such as the History search field follow the profile as soon as its configuration loads. The tray watches the same file to rebuild its labels. Device notifications use the current configured language. The demo keeps its selection in memory.

`app/desktop/internal/i18n/i18n.go` resolves application-owned source strings from embedded `locales.json`. Navigation, settings, device sheets, history controls, quick-panel controls and actions share the catalogues. Action result dialogs and progress, cancellation, failure and completion notifications use the same catalogues, including clipboard-copy outcomes and link controls. Source strings are stable catalogue IDs; internal filter values and query syntax remain unchanged. Content, filenames, device names and user tags bypass translation. Service-generated history titles carry an explicit marker so they can be translated without translating user text. Missing catalogue text falls back to the Chinese source. No translation request leaves the device. Standard numeric/ISO timestamps remain unchanged; Today and Yesterday headings are translated.

Desktop language codes and native names are registered together in `app/desktop/internal/i18n/resolve.go`. The independent configuration validator and catalogue checker must accept the same codes.

The translation package depends only on the standard library. Production UI, tray/notifications and isolated previews share it. The catalogue is embedded from `app/desktop/internal/i18n/locales.json` for direct Go builds and tests, where Simplified Chinese returns source strings directly without decoding JSON and non-Chinese languages lazily decode only the active language table. Release and split builds generated by `app/desktop/build` replace `i18n/i18n.go` via a temporary Go overlay with read-only per-language switch tables for both `unic-desktop` and `unic-helper`, keeping inactive languages off the heap and out of faulted code pages. No demo package owns production translations.

Run `make desktop-e2e CASE=i18n` for six-language, light/dark software-view acceptance of the shared BoardUI composition. OS host selection is separate from presentation and does not create alternative skins. The `data-binding` case verifies persistence with a real isolated service and a newly created desktop binding. See the [i18n receipt](../exec/desktop-i18n.md). Native tray, notification delivery, OS focus and platform visual acceptance require separate native evidence.
The service lifecycle, exclusive clipboard adapter, tray and normal/lightweight modes remain defined by the [headless architecture](headless.md).
Global literal text/file-name search, rich-text classification, extension/source/tag/time filters, paged candidates and exact prospective counts use the Engine-owned [search interface](../contracts/history-search-contract.md).
The main window and Quick Panel each own a [history session](../../app/desktop/internal/desktopapp/history/session.go) and a [search editor](desktop-runtime.md#search-reads). They share filter and browsing rules. Each session owns its queries, counts, selected ID, cursor window and recovery deadline. Both require every unquoted term and every selected tag in the same history item. Each [browser](../../app/desktop/internal/desktopui/internal/browse/view.go) projects its own results. The [main list](../../app/desktop/internal/desktopui/internal/history/live_history.go) and [panel](../../app/desktop/internal/desktopui/panel/live.go) apply selection separately.
The main window's Favorites scope and the Quick Panel's Favorites toggle both combine with the active search filters. See the [Desktop search contract](../contracts/history-search-contract.md#desktop).
In Desktop History, Send To sends the selected history item to a paired device and updates delivery status on the original item. See [Send from Desktop history](desktop-runtime.md#send-from-desktop-history).
The GUI, tray menu and global shortcut request the same independent real-data quick-panel process. Copy/delete call the existing service. OS paste follows the [quick-panel system contract](../contracts/desktop-quick-panel-contract.md) and requires separate native acceptance. Semantic classifiers, global tag rename/merge/deletion and standalone empty-tag creation, and richer device policies/status remain gaps.
The normal UI never falls back to fixture data or simulated effects.
See the [execution receipt](../exec/desktop-live-data.md) for nonvisual process acceptance and native limits.

In History list and grid views, an open item context menu suppresses the background cards' hover styling and quick actions. Closing the menu restores pointer-driven hover states.
The context menu for a single file or folder entry can reveal its saved location through [the desktop host's Quick Open action](desktop-runtime.md#file-ownership).
After a confirmed deletion of the selected result, the main History window selects the next remaining result in the same view. If the deleted result was last, it selects the previous result. The detail pane and keyboard navigation follow the new selection. An empty view clears the selection.

### History detail prefetch

Each window owns a [detail scheduler and content cache](../../app/desktop/internal/desktopapp/history/details.go). The history list, grid and search results in that window share it. The application list/grid composition supplies inclusive item indices through `ListState.VisibleRange`, excluding group headers and accounting for grid columns. Every visible item and ten loaded items on each side enter the prefetch window. Near the loaded tail, the main list requests the next result page so the lower buffer can fill. The quick panel uses intersecting row bounds, or its nine displayed image cells, with the same buffer.

The selected detail has first priority, followed by visible entries and then buffer entries. At most four content reads run concurrently. Repeated frames reuse cached content and in-flight reads. Selecting a ready entry displays its cached detail in the same frame. An image first displays its cached thumbnail while a separate read loads the selected preview. Annotation revisions refresh [Smart Preview metadata](desktop-runtime.md#history-previews) through that cache. An initial read, fast scrolling ahead of prefetch, or unavailable content can still show the existing loading/error state.

Leaving the window cancels obsolete reads and clears payload references from both the cache and entry projections. The currently selected detail retains one additional payload while its row is outside the window. Switching selection releases that exception. Canceled reads retain their slot until completion. Late results cannot repopulate an obsolete window or query. A change to kind, size or parts invalidates content. A metadata revision retries failed reads and refreshes eligible annotations. Otherwise unchanged background reconciliation preserves them. Neighbor images retain thumbnails with an edge of at most 256 pixels. A 32 MiB conservative reservation for thumbnail CPU pixels, mip levels and encoded reconstruction data determines a smaller power-of-two edge for larger windows. The existing original-resolution selected path is bounded by 32 MiB of encoded data and 16 million pixels. Changing selection downgrades the previous preview; stale tier completions cannot replace the current tier.

The GUI and Quick Panel use the same [history image preview](desktop-runtime.md#history-previews) logic for image representations and single-image files. It supports PNG, JPEG, TIFF, WebP, GIF, HEIC, and HEIF, and retains BMP file previews. Animated GIF and WebP previews show the first frame. The image preview keeps the oriented original dimensions for labels. The Quick Panel offers actual-size display when the preview retains those dimensions. Copy and export use the history item and its original representation. An unavailable preview leaves the image record and its original export usable.

The [preview binding](../../app/desktop/internal/desktopui/internal/browse/details.go) retains only render resources alongside the content cache. The [bitmap owner](../../app/desktop/internal/desktopui/internal/browse/images.go) follows a picture across projections and retained selection. The GUI list, grid, detail pane and Quick Look share the Quick Panel's bitmap paint callback. It schedules mygo `Bitmap.ReleasePixels` after an accelerated paint. A preview drawn in software keeps its decoded pixels while the view owns it. The bitmap retains its encoded reconstruction data for lost GPU textures. Undrawn thumbnails keep their small CPU raster. No recurring rendering timer is added. Each UI process owns a cancellation-aware image request/decode slot through response close, decoding, scaling and re-encoding; the four-content-read limit still applies. The independent GUI and quick-panel processes reuse this code with separate queues. Existing per-entry text and manifest bounds remain in effect. Failed previews stay cached for the current window and can be retried after leaving and reentering it. This cache is local to the desktop session and does not change Engine history or transfer ownership.

Run `make desktop-e2e CASE=search-contract` for real-service viewport scheduling, immediate cached selection, eviction, reverse scrolling, query replacement and quick-panel process evidence. This process scenario supplies viewport indices directly and does not establish native scrolling or visual timing. Run `make desktop-e2e CASE=image-previews` for real-service thumbnail and selection, the shared format matrix, original-byte export, EXIF and serial image reads. See the [prefetch receipt](../exec/history-detail-prefetch.md) and [memory receipt](../exec/desktop-memory.md). Normal GUI close terminates its process. The independent quick panel drops its windows and history binding between activations. After window teardown, it clears the cancelled history binding and projected rows from the old view, so retained window callbacks cannot keep those history payloads alive. Historical selected-original input allocation and native costs are recorded in the [quick-panel receipt](../exec/quick-panel-memory.md).

<a id="gpui-quick-panel-fixture"></a>

## Desktop Quick Panel demo

`unic-desktop-demo --page quick-panel` uses the same native BoardUI palette,
typography and glyphs as the main interface.
`desktopdemo/fixtures` supplies synthetic history to the demo local API handler. The Quick Panel demo and launcher both use the [independent panel entry](../../app/desktop/internal/desktopui/panel/process.go). The demo reads that history through the production client.
`desktopui/panel/view.go` owns the 380 × 366 history composition, filter suggestions, 3 × 3 image grid, empty states and action list.
`desktopui/panel/shortcuts.go` resolves panel actions and their visible key labels from the same profile settings each time the panel opens.
`desktopui/panel/image.go` owns image fit, actual-size and bounded pan.
`desktopui/panel/window.go` creates the frameless history window and a parent-owned nonfocusable mygo Flyout.
The preview is 400 points wide. Actions use the same satellite at 380 points wide.
On macOS and Windows, the panel frame clock drives [preview transitions](desktop-runtime.md#main-window-decoration).
The satellite follows the active result with an 8-point gap and delegates edge flipping to mygo.
Search waits 300 ms. The first preview waits 500 ms. Subsequent native previews
on macOS and Windows wait 16 ms for keyboard selection or 50 ms for pointer
selection. Linux retains the 120 ms delay.
Keyboard selection clamps at list boundaries. Hover changes the active preview without changing the keyboard selection.
Deleting the active result selects the next result in the current view. If the deleted result was last, selection moves to the preceding result. An empty view has no active result.
The history input handles panel commands through mygo OnTextKey, preserving input-method composition and normal copying of selected query text.
Actions replace preview content and retain keyboard handling in the history window. Their cursor wraps over enabled rows.
The fixture accepts filters explicitly, combines values with OR within a dimension and AND across dimensions, and offers independent relaxation proposals after empty searches.
The standalone demo uses the production local API client for copy, history queries and mutations. Its in-memory handler stores request results, and the demo host provides stand-ins for native clipboard and target handling.
The standalone entry can start in history, disconnected or empty state with `--quick-state`.
The standalone demo uses isolated fixtures. The production quick-panel role uses the independent `panel.NewProcessPanel` entry. Each opening creates a session through `panelhost.Host.NewSession` and `window.NewPanel`, with its own history binding, history window and satellite. It uses the daemon clipboard adapter on macOS, Windows and Linux. Linux permits a local explicit-copy fallback only when background clipboard capability is explicitly refused. The tray owns global shortcuts, including the optional Windows Win+V binding. On macOS and Windows, the panel can open near the text caret. The Desktop host samples the external target before it creates the panel window. The shared placement code uses the display work area to flip and clamp the window. See the [Quick Panel contract](../contracts/desktop-quick-panel-contract.md).
On Windows the tray pumps Win+V callbacks on a dedicated thread. It monitors that thread and compares keyboard activity notifications with callback activity while the binding is enabled. The tray keeps the OS clipboard history settings unchanged.
The [quick panel acceptance guide](../../app/desktop/QUICK-PANEL-DEMO.md) records the source map, reproduction steps, artifact format and differences.
The explicit `quick-panel-screenshots` export composes separately rendered history and satellite rasters at 2x scale and records source and image hashes.
View-level E2E verifies mygo input and layout without opening a native app. Native focus, multi-monitor placement, icon/font rendering and one-to-one visual acceptance remain unverified.

## 缺口

Native iOS device signing, hardware extensions, account sessions and peer
delivery have separate acceptance requirements. Simulator evidence alone
does not prove those release checks.


- The [Engine verification record](../exec/archive/0066/0066-engine-verification.md#working-tree-follow-up) tracks outstanding complexity, performance, and external acceptance evidence.
- The adopted demo supplies desktop composition and interaction. Native visual acceptance and the remaining live capabilities are recorded in the [execution receipt](../exec/desktop-live-data.md).
- Mobile physical-device synchronization, system credential prompts and Store rollout have separate acceptance gates. See the [mobile completion plan](../exec/0031-mobile-completion-plan.md) and [release architecture](releases.md#mobile-candidates).

## Independent release programs

The current service application is `app/service/`. Its `unic` and `unicd` programs have no UI dependency.
The desktop application is `app/desktop/`, with the `unic-desktop` program and native clipboard integration.
Shared local protocol, configuration, paths and snapshot conversion live in root `internal/local*` packages.
`internal/clipboardintegration` contains a UI-independent host state machine; Engine does not import it.
The tray adopts a same-profile standalone service without taking ownership, or creates a desktop-owned service through a parent pipe. Manual launch always opens the GUI. Normal GUI close exits only the GUI process and retains the tray and service. Lightweight GUI close exits GUI, tray and quick panel, leaving only unicd with its enabled native clipboard adapter and no Desktop global hotkeys. Explicit background entry keeps the Helper and service in normal mode and only unicd in lightweight mode. Normal login uses `desktop.start_in_background` to choose whether to open the GUI. Lightweight login keeps only unicd. The preference never suppresses manual activation. Fresh or pending setup always opens the GUI first.

In normal mode, a new local copy asynchronously prewarms Quick Panel. A copy
that prewarms the role, an activation, or a completed dismissal renews its
60-second idle window. The process exits after that window once its view and
clipboard obligations have ended.

Explicit application Quit closes Desktop roles and stops only its owned service. Lightweight close transfers an owned service to standalone through the strict owner-pipe release plus EOF protocol and confirms the same generation and PID through the existing service API without restarting the service.
`app/desktop/internal/lifecycle` owns service acquisition and login intent; `internal/servicelifecycle` owns generation-scoped stop and owner EOF handling. `app/desktop/internal/desktopprocess` owns profile-scoped role locks, private IPC with OS peer executable checks, and [Unix role socket recovery](desktop-runtime.md). The [process design](../exec/desktop-process-design.md) records role lifetimes and failure policy.
CLI command requirements live in `app/service/cmd/unic/requirements.go`. The CLI acquires a generation-bound usage lease lazily, reuses a running service, or launches the sibling `unicd --cli-temporary`. The last usage release retires a CLI-temporary service.
`internal/servicelaunch` provides shared launch primitives and the profile transition lock. Desktop and CLI launch policy remain in their respective applications.
In a terminal, `unic send` opens a menu for choosing content and destinations. `unic send -i "hello"` opens just the destination menu. `unic send --to all` or `--to DEVICE` commits and sends to paired devices. Direct or piped input without a destination or `-i` creates a temporary code/link transfer. `unic recv` accepts a transfer code or link. Device management lives under `unic device`; development commands live under `unic dev`.
`app/service/internal/host/transfer.go` owns temporary sessions through `internal/tcnet` and `internal/webtransfer`. Engine admits received transfers through `Engine.AdmitTransfer` in `engine/transfers.go`, then uses the receive pipeline without storing a device or channel.
`internal/observability` exports service telemetry, including tailcat session diagnostics through `internal/syncdiag`; the desktop adapter forwards no analytics identifier.
The development archive builder reuses identical headless binaries in the optional desktop archive. The CLI publishes to npm. Desktop, Android, and iOS publish product-specific GitHub Releases. A successful Android stable promotion can submit the same source revision to F-Droid for review. The iOS release also uploads its signed IPA to TestFlight. See the [release architecture](releases.md).
See [headless service and desktop integration](headless.md) for the process and distribution contract.

Search condition chips can shrink within the available field width. Their values stay on one line and expose the full value in a tooltip. Their remove buttons retain a fixed hit target, including with long tag names.

## Desktop acceptance

The canonical Desktop acceptance entry is `make desktop-e2e`. It runs the declarative catalogue under `app/desktop/e2e`, including native-window evidence, production-process contracts and all migrated software-view scenarios. Original Desktop test entries and standalone scripts are removed. CI uses the same command under Xvfb and retains its report. The running-window captures establish content rendering and app-scoped interaction; OS focus and cross-application paste remain separate. See the [Desktop E2E contract](../contracts/desktop-e2e-contract.md).

### Tag controls and colors

Desktop lists Text, Images, Files, Folders, Code, Links, Email addresses, Color, Version number, UUID, IPv4 address, File path, JSON, Tabular text, IPv6 address and Date as protected built-in tags, including in an empty library. The labels use the selected interface language. Search, history, assignment and cleanup use stable built-in tag IDs. Text and Links default to blue, Images to green, Files to orange and Code to purple. The other built-in tags default to gray. Text, Images and Files appear in the sidebar by default, including in an empty library. The tag manager saves sidebar visibility for built-in and custom tags. Migration fills unset visibility for tags present in the v1 layout or tag catalogue. Persisted color overrides apply to built-in and custom tags, including v1 migration colors. Built-in tags cannot be manually assigned, removed, renamed or merged in the manager. Custom tags retain their literal labels. The [pipeline](pipeline.md#built-in-content-tags) defines automatic classification and the no-backfill boundary.

The detail view uses BoardUI-backed application tag chips and an inline assignment composition. Add Tag or T opens the native editor. Suggestions put Create first for a new nonempty name, followed by unattached matching tags or frequent tags. Names are trimmed, limited to 64 Unicode scalars and matched without case for duplicate prevention. Built-in names/IDs cannot become new custom tags. Creation colors remain orange, blue, green, purple and gray. Clicking a swatch keeps editor focus. Arrows select, Return attaches, Tab/Shift+Tab cycle creation colors and Escape cancels. Changing focus or the selected record cancels the editor. Removing a custom chip detaches the tag from that record and keeps the registry.

The management modal uses a compact task Sheet with a separated controls bar (search, sort, inline creation bar with color picker) and a grouped list separating My Tags from protected System Types, with clickable inline color pickers, hover/selection quick actions, sidebar toggles and in-window context actions. Select one of five palette colors using the row swatch or context menu for a built-in or custom tag. Saved colors update the shared sidebar, search, list and detail registry. Chip background/ink use canonical BoardUI status/chip resources, with explicit caller-owned custom colors. Production supports filtering, sorting, Show Entries, sidebar visibility and color changes. Standalone empty-tag creation and global rename/merge/deletion remain preview operations until the service supports them; production hides/disables those actions. Sidebar visibility survives service refresh in the current Desktop session.

Tag color overrides are local desktop presentation settings in `desktop.tag_colors`, saved through the existing service configuration API and revision check. Keys are lowercase SHA-256 digests of tag IDs, so no raw tag names are added to configuration. Values accept the five palette names or `#rrggbb`; the map is limited to 4096 overrides. New tag creation saves the color configuration before revision-checked history assignment. These writes do not share a transaction: a failed history assignment can leave an unused color override, while the UI reports failure and reconciles authoritative history. Recoloring publishes no optimistic color before a successful save. Refresh and desktop reopen reload saved colors. Invalid configuration preserves the last valid settings; stale saves preserve concurrent settings and report failure. Overrides do not sync between devices. See the [execution receipt](../exec/tag-controls-v1-parity.md) for evidence and native acceptance limits.

Run `make desktop-e2e CASE=production-boundary` to build both desktop commands and verify production excludes demo dependencies. See the [module separation receipt](../exec/desktop-module-separation.md).

## Directory content

Desktop and CLI share the Engine-owned [directory content model](../contracts/directory-contract.md). Directory automatic sync defaults off. Desktop sends an existing history item to selected devices and shows progress, cancellation, and per-target delivery details in the History detail panel. See [Send from Desktop history](desktop-runtime.md#send-from-desktop-history). Directory references, snapshots, storage ownership and native acceptance limits are described in [pipeline](pipeline.md) and [desktop runtime](desktop-runtime.md).

## Native iOS application

The [native application](../../app/ios/README.md) builds
`Unic.xcodeproj` directly. Its Release configuration uses the isolated
development identity. The app, Keyboard and Share support iOS 16.4.
Live Activity requires iOS 17. The main app embeds one dynamic UnicCore
framework. Keyboard and Share link it from the containing app.

SwiftUI drives the native frontend in `app/ios/Unic`. [EngineHost](../../app/ios/Host/EngineHost.swift) serializes access to the in-process Engine. The same queue owns
startup, the host subscription, foreground restoration and close. Views
request Engine work through that queue. The Engine owns trust decisions
and validates approval revisions. Scanner results start requests only.

The app and keyboard use [the same snapshot builder](../../app/ios/Host/KeyboardSnapshotBuilder.swift)
and [snapshot types](../../app/ios/Host/KeyboardSnapshotModels.swift). Each host
owns its Engine session and checks that it can still publish before saving.

The native app reads the previous AsyncStorage preferences for capture,
automatic application, history layout and appearance on first use. It preserves the
released app's preference store. Setup uses the mobile migration session.
The development App Group retains the existing profile across an in-place upgrade.
Android retains the installed application identity and uses the in-process Go Engine through its native host.
[The shared runner](../../app/mobile/e2e/README.md) checks both platforms.
Its iOS receipt includes the Xcode project digest. Android records the npm lockfile.
Both record the application, source and mobile driver identities.

The iPhone interface retains the existing navigation and gestures. The [Swift shell](../../app/ios/Unic/Chrome.swift)
hosts [the floating tab bar](../../app/ios/Unic/FloatingBar.swift), which owns
minimization, quick actions and the global clipboard prompt. Quick actions
block the underlying page through menu removal. A selection continues after
the removal animation on iOS 17 and later or menu disappearance on iOS 16.
Closing the menu or leaving the active scene cancels a pending choice.
Clipboard, Devices and Settings share a root header.
Search owns its focus across detail navigation. The Swift target reuses
the same UIKit menu and [avatar renderer](../../app/ios/Extensions/share/DeviceCat.swift)
and builds mobile translations from the shared locale files. The app
keeps the native setup screen separate from the three-page welcome flow.

The host publishes changes to the displayed Engine snapshot. A refresh with
equal values still checks for incoming shares and automatic application.
Each history window owns its query, ID lookup and ordered pages. The default
grid inserts new pins after earlier pins. List sections group each added page
once and rebuild on replacement, calendar, locale or day changes.

History cards and rows show local press feedback and recognize a 350 ms hold.
[HistoryTaps](../../app/ios/Unic/HistoryPresentation.swift) defers the detail
action for 180 ms after a tap. A native double tap recognized in this window
cancels the pending action before requesting a single copy. Slower taps can
open the detail. Selection and the default accessibility action bypass the
wait. Tapping a compact search result starts dismissing the keyboard
during this window. In compact windows, the
[detail presentation](../../app/ios/Unic/HistoryPresentation.swift) uses
SwiftUI's native zoom navigation transition on iOS 18 and later. Each card
or row is a transition source keyed by record ID. The system handles Back,
interactive dismissal, cancellation and Reduce Motion. Older systems use
a sliding overlay and skip the slide with Reduce Motion. Larger windows
keep the detail sheet or persistent tablet pane.

[History actions](../../app/ios/Unic/HistoryPage.swift) offer copy for available
plain text within the 4 MiB restore limit and supported image representations.
The binding restores native PNG or an Engine-authorized full-resolution PNG.
Files keep their original save and share actions. Copy and Send require one
selection. Share and Delete use the entire selection. A browser link is
available only after validation of the complete, untruncated detail text
within 2 MiB. The 768-byte card preview supplies styling only.

The Remote filter matches stored remote device and external origins even
after unpairing. The Images filter requests images and files together in
Engine order. Each requested page contains up to 40 candidates. A single
available file of at most 32 MiB needs an image header and a successful
[thumbnail decode](../../app/ios/Unic/HistoryPreview.swift). A bounded cache
reuses successful checks by item and revision. The grid, list and detail show the
decoded image. A file retains its Files filter, original and stored
`builtin:files` tag. The `builtin:image` tag applies to image representations. Load more advances the mixed cursor even if the
current page has no matches. The empty state waits for the last page.

Clipboard access and share favorites use a paged guide with scrollable
instructions and fixed actions. The [keyboard guide](../../app/ios/Unic/KeyboardSetup.swift)
presents one illustrated step at a time. Users can tap a step or swipe the
illustration to learn how to enable Unic, grant optional Full Access for sync,
and try the keyboard in a test field. Browsing steps never grants access or
marks a step complete. The app reads keyboard status on return from Settings.

The native client opens Nearby on the foreground pairing methods screen. It selects a
live handle within the current window and requires explicit fingerprint
review before approval. Settings and Advanced Network can start the system web
authentication session directly. The account page also supports reauthorization.
The app checks the callback URL and pending state before the binding exchanges
the temporary grant. Only the Advanced Network relay switch requests relay
activation during sign-in. The account page shows monthly usage for the official
relay and keeps account management separate from network configuration. External access re-reads status on foreground admission and
clears any displayed token when the scene becomes inactive.

The [release workflow](../../.github/workflows/release-ios.yml) resolves the production
identity from the release manifest. It signs one Swift application and three
extensions. The [tablet workspace](../../app/ios/Unic/TabletWorkspace.swift)
uses the window width to choose compact navigation, a detail sheet or a
persistent detail pane. An inactive window uses the same foreground and
clipboard admission rules after focus returns.

## Native HarmonyOS client

[Unic for HarmonyOS](../../app/harmonyos/README.md) targets arm64 and HarmonyOS 6.1.1.
The [Stage ability](../../app/harmonyos/entry/src/main/ets/entryability/EntryAbility.ets)
loads the shared [ArkUI page](../../app/harmonyos/entry/src/main/ets/pages/Index.ets).
The page and its children use [UnicEngineRuntime](../../app/harmonyos/entry/src/main/ets/Engine.ets).
The [native provider](../../app/harmonyos/entry/src/main/ets/Provider.ets) delegates to
the [ArkTS adapter](../../app/harmonyos/entry/src/main/ets/native/Bridge.ets)
and [Node-API bridge](../../app/harmonyos/entry/src/main/cpp/bridge.cpp).
Its worker invokes the [private Go adapter](../../bindings/harmony/main.go)
and the same [mobile binding](../../bindings/mobile/engine.go) as Android and iOS.
One process owns the profile. The ArkTS queue orders ordinary commands and
reserves an invitation before dispatching its cancellable request separately.
Suspending, closing or cancelling retires that reservation. A late response
cannot publish an invitation to a replacement session. Saving an individual file
stages only the selected part under one lease and opens its source descriptor
before releasing Engine resources or truncating the destination. Picker writes and flushes can finish independently of profile
shutdown. Closing the profile waits for outstanding Engine calls.

Engine events invalidate the snapshot. The visible
page polls the dirty flag once per second and requests another subscription
after event overflow. Backgrounding requests network suspension. Destruction
requests close. The OS can terminate the process before asynchronous work finishes.

ArkUI Tabs retain the history scroll position. The app keeps the settings
route history and the origin of a nested Send view. The system sheet owns
drag and dismissal. The host keeps its content until the closing transition
finishes. Back returns from Send to the originating detail or draft. Dismissing
a review does not submit a decision.

The [history collection](../../app/harmonyos/entry/src/main/ets/Cards.ets) defaults
to a two-column grid. An anchored menu offers the grid, day-grouped list and
compact list. The choice persists locally per application. All three use one
LazyForEach feed keyed by record ID and request the next page at the end.
Pulling down on the normal history view refreshes the current snapshot and records.
Page appends preserve existing identities. Selecting history records hides
navigation. Selection covers loaded items. Copy and Send require one record.
The outbound system chooser accepts combinations of text, images and files.
The host joins complete text records in feed order, rejects truncated or
oversized text, and stages original media in the mobile export cache.
The system batch mode requires file URIs, so a mixed batch writes the
joined text to Unic.txt in the same private export directory as the first
attachment. Text-only shares use plain text. Directories cannot enter the chooser. The host checks the selection and
revisions before presentation. Cancelling leaves the selection intact.
Deletion uses the selected record revisions and removes completed IDs
from the selection.

[History search](../../app/harmonyos/entry/src/main/ets/HistorySearch.ets) keeps
the home collection mounted behind an independent results feed. Only the
active feed supplies selection and batch actions. The keyboard resizes the
search layer. A top pull uses the same dismissal distance as Expo. The host
restores the previous keyboard policy on exit.

Each search generation owns its input, local calendar bounds and cursor.
The native provider reads Engine search hits and the tag catalogue. The Demo
provider evaluates the same conditions on the shared scene records. The UI
narrows web links and file groups from bounded previews and part metadata.
The remote filter includes retained records from unpaired devices and external sources.
Search snippets stay on result rows. Detail and copy still use the record ID.
Changing the query, leaving search or suspending invalidates outstanding reads.
The count labels loaded results and indicates when the cursor can advance.

The [floating navigation bar](../../app/harmonyos/entry/src/main/ets/HistoryDock.ets)
uses Expo's scroll thresholds. Scroll down to minimize it, scroll up or tap
the current tab to expand it. Drag across the expanded bar to switch tabs on
release. Opening the quick actions hides navigation and the transfer summary.
Camera, photo and document choices enter the existing composer. Sync and
clipboard entry retain the system paste grant and explicit destination choice.
The Demo provider uses the shared scene media and never opens system pickers.

The page caches up to 32 short previews by record revision and feeds the
bridge one speculative read at a time. Opening details can request
the full text or missing media immediately. The active selection and detail
version guard late results. Backgrounding clears the preview cache.

[RecordView](../../app/harmonyos/entry/src/main/ets/RecordView.ets) owns the
full-screen destination and the long-press preview. The home tab stays mounted.
The host suppresses background input and navigation during either presentation.
Detail uses a leading-edge return gesture. A preview uses a vertical handle,
an expandable action area and a timed, inline delete confirmation. Closing the
send sheet returns to the underlying detail. A preview action that opens a send
sheet waits for preview dismissal. A late read cannot replace a later presentation.

Both views use [RecordContent](../../app/harmonyos/entry/src/main/ets/RecordContent.ets).
The private HarmonyOS bridge reuses mobile binding calls for tag revision checks,
directory enumeration and original-byte staging for the system share and album
panels. The favorite action and retention switch both use the reserved `favorite` tag.
Pins remain independent. The native home query combines
the first page and pinned items only at a matching history revision. The Demo
uses the existing Expo fixture entries and keeps changes in its in-memory provider.

[WordPicker](../../app/harmonyos/entry/src/main/ets/WordPicker.ets) opens
from detail or preview. It uses the local system segmenter when available.
The [shared selection code](../../app/harmonyos/shared/wordSelection.ts) aligns
word boundaries, remaps selections between granularities and joins runs.
The picker limits its input to 5,000 UTF-16 code units. A local edit affects
only the output. Copy writes that output to the local clipboard. Share opens
a system panel. Explicit Send uses a separate excerpt and keeps any pending
composer draft. Only an explicit web search passes selected text to a browser.

[Quick actions](../../app/harmonyos/entry/src/main/ets/QuickActions.ets)
store order and visibility per installation for Add, preview shortcuts,
detail and the picker. Each surface intersects these choices with actions
available for the current record. Full preview actions and the detail menu
retain access to hidden shortcuts. Add and the picker retain one action.
Theme and shortcut preferences are separate from revisioned Engine settings.

[Devices](../../app/harmonyos/entry/src/main/ets/Devices.ets) groups pending,
paired and suggested peers. The device sheet uses the selected peer revision
for renaming and the authorized binding revision for each sync switch.
[Settings](../../app/harmonyos/entry/src/main/ets/Preferences.ets) keeps the
root scroll position and collapsed navigation across nested routes. It requests usage and tag lists
on their own routes. History retention, synchronization, network and storage
changes apply to a copy of the current settings with its expected revision.
Clearing previews preserves stored originals. Account usage in the Demo
comes from the shared seed. Cloud sign-in is unavailable in the native build.

The same availability check controls the recipient count and taps. Disabling
sync disables direct and group sends. Multi-select sends only the checked
IDs and requires explicit cancellation to return to direct selection.
Broadcast has its own control. Transfer details show the peer, direction and
Engine state. Retry targets the original record and one original destination.
Suggested devices are informational. They cannot authorize a pairing.

Phones and tablets report their category with unknown OS under the existing
[device contract](../contracts/device-contract.md#peer-device-information).
A pairing code or QR ticket starts fingerprint review. One tap on the
reviewed sheet submits the displayed identity, device revision, connection
revisions and scope. A code approval keeps the sheet in the waiting state
until an authorized path connects or the user closes the sheet. Closing
this view leaves the locally committed pairing intact. As on iOS, one tap
rejects a pending request or cancels a submitted LAN vote. Success closes
the sheet and displays the outcome. A trusted peer keeps its existing
connections. Removing a paired device from its details still requires confirmation.
The approval sheet reserves 560 vp for fingerprint review or 352 vp for a
trusted LAN addition, clamped to the available viewport. Only the middle
section scrolls. An accepted local vote keeps the sheet open. The same
device, fingerprint and live LAN request can advance to the Engine-reported
waiting state even when the peer revision changes. The title, dismissal
and footer keep their slots. Waiting never grants trust or reports delivery.

[Nearby discovery](../../app/harmonyos/entry/src/main/ets/Nearby.ets)
runs in the Add Device sheet above the existing Devices tab. Opening the sheet
starts one foreground discovery window. The scan, code or ticket entry and
local invitation rows stay above the changing results. Stopping discovery
keeps the other methods available. Switching methods retires the window.
Back from a code pane returns to the methods and opens a fresh window.
Dismissal and focus loss retire discovery and invalidate late observations.
The same tall sheet hosts device selection, fingerprint review and waiting.
Only Engine's connected state completes nearby pairing. The Demo uses
[HarmonyOS nearby fixtures](../../app/harmonyos/demo/demoNearby.ts) in memory.

[Clipboard access](../../app/harmonyos/entry/src/main/ets/native/Clipboard.ets) is manual.
The host declares observation unavailable. Before a temporary paste grant,
`copyContent` reports a deferred Engine ticket for history and receipt copies.
The word picker uses `copyDraft` to write the edited text directly, without
an Engine ticket. Both paths skip read-back without a grant. A verified write requires a
stable generation and matching text or encoded PNG on read-back. The PNG
route offers encoded bytes together with a native pixel map. When only pixels
are available, paste creates a separately labeled, bounded PNG draft.
[File intake](../../app/harmonyos/entry/src/main/ets/native/Media.ets) keeps document
selections as files. The separate photo action explicitly imports an image.
The [content adapter](../../bindings/harmony/content.go) duplicates granted
file descriptors and releases content leases. Local saves omit the target
selector. Explicit sends choose a paired device. Resends use the stored record.

The development package has a separate build and uses the public OpenHarmony
test certificate for [emulator acceptance](../../e2e/mobile/README.md#harmonyos).
The host accepts one system share item at a time. It has no background
clipboard monitor. Device signing, physical discovery and store distribution
need separate verification.

The separate [demo build](../../app/harmonyos/scripts/prepare-demo.ts) resolves the
[HarmonyOS inventory](../../app/harmonyos/demo/demoScenes.json) with the same
[fixture merger](../../app/harmonyos/demo/demoSeed.ts) as Android.
Only the demo package includes a catalog, the allowlisted launch parameter
and an [in-memory provider](../../app/harmonyos/demo/Provider.ets). It has
no native Engine library, network permissions or share handler. A fresh scene
owns its own records, device reviews and simulated clipboard. Both packages
use the same grouped list, tab bar, settings, share and fingerprint views.
The [pixel renderer](../../app/harmonyos/shared/catPixels.ts) and
fingerprint mapping live with the HarmonyOS host. The HarmonyOS host includes the main and onboarding stages. It has no older
application profile to import. The account fixture operates only in memory.
The shared page background extends under the system bars. ArkUI reserves
the system insets for controls and text.

## Native Android application

The [Android project](../../app/android/README.md) owns the Compose UI and native
service. The service loads the Go binding from `app/android/host/libs`.
Gradle builds debug, release and instrumentation APKs. The release workflow
and F-Droid use this project directly. Native acceptance runs the Android
instrumentation suite and checks the exact standalone release APK.

## Mobile clients and in-process Engine

Android 和 iOS 主应用通过事件订阅使用与桌面服务相同的[空闲回收策略](headless.md)。
The memory check counts Go heap objects, idle space in active pages and unreleased idle pages. It excludes native UI and the Android JavaScript runtime.
设备、操作、历史、应用和接收事件会重置计时器。收发期间推迟回收，订阅结束时停止计时。
宿主显式指定的 GC 设置优先。扩展模式沿用宿主的独立内存预算。

Only main application hosts use `SubscribeHost` in
[the mobile binding](../../bindings/mobile/external.go). The iOS Engine queue
and Android private sync process dispatch foreground clipboard requests.
The event sink also dispatches clipboard requests without a second native proxy.
After an Engine event overflow, the same host worker replaces its retired reader.
If snapshot creation fails, it retries with a cancellable delay from 100 ms
up to 5 seconds. A successful registration invalidates active SSE replay and
tells the native host to refresh. A failed explicit replacement leaves the
current worker intact. A successful replacement or close cancels its wait.
Healthy subscriptions need no retry timer. External access uses no separate
reader or recovery worker. The host keeps one idle heap worker across reader
recovery and stops it when the subscription ends.

State queries and subscription creation share a cancellable snapshot slot.
It lets a queued caller leave while another snapshot holds the publication
lock for SQLite. The Engine interrupts snapshot reads before taking that
lock on close. The mobile binding also cancels its snapshots on close before
waiting for pending subscription setup, the event worker or relay shutdown.
Cancellation does not release the data directory early. Close still drains
admitted calls before releasing storage.

The binding uses the existing host capability update to stop external access
in the background. Extensions and shortcut Engines use ordinary startup.
The [external clipboard contract](../contracts/external-clipboard-api-contract.md)
defines the HTTP surface. Mobile saves the listener preference alongside
Engine settings and keeps credentials outside that document.
Android Settings → External access uses the existing foreground Binder
session. The [page](../../app/android/src/main/java/ExternalSettings.kt)
confirms exposure on all interfaces and token rotation. It reads the
listener status returned by Engine, retries a failed bind on request and
displays a requested token in a secure dialog. Leaving the page or stopping
the activity discards the secret and invalidates pending results.

Mobile history displays the last persisted occurrence of each record. Content identity and the latest source device come from Engine.

Mobile hosts include the native clipboard generation and available write marker in the local copy identity. Android allows explicit image reads and new image generations through its fingerprint filter. Engine checks the current verified write before admitting a capture.

Android keeps one private digest of the most recent timestamped clipboard
version it observed or verified after a write. When the sync process restarts,
a matching readable snapshot establishes a baseline without automatic capture.
The digest cannot authorize a write or replace a live read. A new copy made
while the process was stopped has its own generation. Explicit reads and
snapshots without an Android timestamp retain the usual capture rules.

For the first new automatic change on Android, the Engine can wait for
an existing independent LAN grant to authenticate when no route is available.
The [startup deadline](../contracts/sync-backend-contract.md) includes time
spent initially suspended. A retained baseline does not count as a change.

Clipboard application and history copy use the same Engine decision as Desktop.
The binding carries `derive_png` in the apply ticket. On authorized writes it
reads the original through the ticket lease and publishes a complete PNG file
for UIKit or the Android content provider. Clipboard generation checks, write
confirmation and original-byte sync remain independent of conversion. See the
[image contract](../contracts/original-image-contract.md).

Swift compiles native string tables from the JSON files, including the iOS-only `settingsIos` namespace.
The compiler fills missing transfer labels from equivalent mobile actions
and delivery states. Swift tries the selected language's plural form, base
key and other form before English. It substitutes arguments once.

Clipboard, Devices, and Settings align their root titles within each platform.
On iOS, Clipboard, Devices, and Settings share the same `RootTitle` component
using a compact `title2` (22pt bold) title on the leading edge aligned to the
16pt content margin and detached 44-by-44-point native Liquid Glass circular
action buttons on the trailing edge of the same row (Search and More on
Clipboard, Refresh on Devices). On iPhone, all three root tabs float this header
over full-bleed scrollable content with a soft top scroll-edge fade veil, and
the More button uses a native UIKit `UIMenu` with a window-level dismiss shield
to prevent outside-tap pass-through. Long titles can wrap within the leading
area. Root headers reserve their rendered height. Body text, labels and actions
follow Dynamic Type. At accessibility sizes the iPad tabs occupy a separate
centered row and dense controls can stack or scroll. Illustrations and glyphs
keep their own geometry. Icon controls reserve at least 44 points inside
their button labels on the pairing, detail, context, send and clipboard prompts. See Apple's guidance on
[toolbars](https://developer.apple.com/design/human-interface-guidelines/toolbars)
and [buttons](https://developer.apple.com/design/human-interface-guidelines/buttons).
At window widths of 600 points or more on iPad, [TabletTabs](../../app/ios/Unic/TabletWorkspace.swift)
centers the three root destinations in the header. Tap or drag across the text
labels to switch sections. The clipboard title reflects the selected type.
Add stays at the lower left. Search and selection replace the root controls.
On iPhone and narrow iPad windows, bottom navigation uses an icon-only Liquid Glass floating capsule paired
with a detached trailing `+` circle (62pt expanded, collapsing symmetrically to
48pt circles on downward scroll and expanding on upward scroll, tap of the
minimized active-tab circle, tab switch, or return from sub-pages). Tapping `+`
rotates it into a close button, tucks the tab capsule and Home floating dock,
and expands a staggered stack of Liquid Glass action pills.
While Unic Cloud reports `reauth_required`, the Settings icon shows a yellow
dot and exposes the localized status to VoiceOver. The dot stays on Settings
when the capsule collapses with that tab selected. Signing in again or signing
out clears it.
Android uses the tab navigator header. Clipboard search and selection use
their own controls. Tab changes use a brief fade and respect the platform's
Reduce Motion preference. In windows narrower than 600 dp, Android uses the
same scroll thresholds as iPhone on Clipboard, Devices and Settings.
Downward scrolling collapses the bar to the active tab and shrinks the idle
Clipboard FAB to a matching 48 dp circle. Tapping the tab, scrolling up or
returning to the tab expands the bar. The FAB still opens its menu directly.
At 600 dp and above, the navigation rail stays fixed. In compact windows,
opening the add menu hides the floating navigation bar.
Choosing an add action closes the menu and clears the bar's
hidden state before a native picker opens.

On iPhone, the history detail page hides the tab bar while open. Dismissing
the send sheet leaves the detail page visible. The native entry animation
slides the page into place and fades in the backdrop. SwiftUI owns the navigation stack and interactive back gesture.

On iOS, the account page opens with Danger Zone collapsed. Expand
the row to see the account deletion action and its explanation. Starting
account deletion requires two confirmations.

On iOS and Android, both the Add Device sheet (`Devices.swift`,
`PairingNearbySheet.tsx`) and Onboarding pairing step (`NearbyPairingSection.tsx`)
anchor the static pairing methods (QR scan, 6-digit code/ticket entry, and local
code/QR) at the top and place dynamic LAN Nearby discovery below them so
discovery transitions (probing, scanning, discovered peers, duplicate labels,
timeout, or unavailable LAN) never shift primary controls vertically. The heading
points users to these methods if they cannot find a nearby device. The pairing code sheet opens at the large detent.

Android 在 `AppBottomSheet` 首次测得有效高度后才开始入场。键盘关闭时，弹窗根视图至少占满窗口高度，避免原生窗口首次测量偏小时面板悬空。已配对设备详情使用 `0.88` 的固定高度比例，为 Compose 开关和按钮预留空间，内容可滚动。保存按钮所在的原生容器完成布局后，详情面板才开始展示。关闭时保留设备内容至退场结束，期间不再更新面板位移所用的高度。Android CI 在同一段 `shell` 录像中检查五次打开，拦截遮罩前提前露出的面板和入场回跳。参见[设备详情动效验收](../../app/mobile/e2e/README.md#android-device-sheet)。

Long-pressing a history card opens a three-zone context overlay in `HistoryItem.swift` (Liquid Glass) and
`CardContextOverlay.android.tsx` (Material 3 Expressive). A top rail shows the
source device, relative time, tag entry, pin toggle, and close control; the
centered preview card supports vertical scrolling, a detail shortcut, and
drag-to-dismiss; the bottom action dock pairs primary Copy/Send actions and an
inline timed delete confirmation with a horizontally scrollable secondary chip
rail that expands into a bounded two-column grid so long action lists never
overflow the viewport. Android's back action steps through cancelling delete
confirmation, collapsing the grid, and closing the overlay.

In direct Android builds, the main navigator owns the new-version dialog and APK download
state. The daily startup check and the manual check in About open the same
dialog when a newer version is available. The dialog shows the installed and
available versions, release notes when present, and the R2 and GitHub download
options. Both downloads use the APK selected from the same FlareRelease
build in the device's preferred ABI order (`arm64-v8a`, `armeabi-v7a` or `x86_64`).
Choosing either source switches the same dialog to download progress. The
indicator starts indeterminate, shows progress when available and switches
to installation preparation at completion. Dismissing the dialog leaves the
download running. About shows progress and lets the user cancel the download.

Both clients embed the Go Engine through `bindings/mobile`. The iOS host
links `UnicCore.xcframework` directly, scans pairing codes in Swift and
segments text with `NLTokenizer`. The Android module loads `libgojni.so`
from `unic-engine.aar`, uses Camera2 and ZXing Core for pairing and uses
`android.icu.text.BreakIterator` for text selection. The clients keep
fingerprint approval and setup decisions in the Engine.

Android's `:sync` process owns the Engine, profile setup and migration, sync
preferences, and the native clipboard controllers. The foreground service and
boot/SMS receivers run in that process. The foreground service retains its own
start, pause, and stop lifecycle. A separate, app-private bound service maps
the Compose app's requests and events to the existing host and Engine.
Binder passes large JSON messages through owned file descriptors. Foreground
image and document bytes use the Android content resolver or app-private files.
The Shizuku UserService reads its current clipboard URI through a shell-attributed
Provider Binder and bounds the stream at 128 MiB. The UI
process owns Activity-only permission and picker flows, and reports window
focus to the Engine owner. The main Activity and the pairing scanner share
foreground network access. The UI reports background only after both
Activities stop. Opening the scanner or cancelling a scan keeps existing
sessions active. Pressing Home from the scanner applies the usual background
sync policy. The main Activity still handles share intents before foreground
activation and waits for resume before committing picker results.
Neither Android process loads React Native.
A cold background start enables the selected clipboard monitor. The overlay
uses a one-pixel software surface. The Shizuku clipboard worker starts when
the selected access method or an explicit permission request needs it.
The [background page](../../app/android/src/main/java/BackgroundSettings.kt)
uses the host's status for clipboard monitoring, service notification,
battery exemption and recent tasks. Enabling sync requires confirmation
and notification permission for a foreground service. Resuming a temporary
pause preserves the selected directions and notification preference.
Background upload and download also require their corresponding automatic
clipboard directions. The user can limit sync to Wi-Fi, choose overlay
polling, ADB events or Shizuku and separately opt into SMS code capture.
The background page groups receive and send controls in a bottom sheet.
Network, SMS and system settings have separate sheets. The shared
[method picker](../../app/android/src/main/java/BackgroundSheets.kt)
keeps a tentative choice local until confirmation. Selecting a method does
not grant access. When the host requests ADB setup, the page offers the
host-provided command and a status refresh. The setup sheet closes when
that step no longer applies.
The host reapplies the recent-task preference on foreground entry.
Android background settings show Shizuku as ready only when the authorized
clipboard service is connected. While the first bind is pending, the page
shows a connecting state. A failed or timed-out bind prompts the user to
restart Shizuku. The warning persists across retries. Native state events
refresh the open page on failure and reconnection without polling.
While monitoring remains enabled, foreground and background transitions keep
the Shizuku polling baseline so a copy made during the transition can be
observed by the next poll.
The Android host marks the screen non-interactive on screen-off. It checks
power and keyguard state again on screen-on and user-present. On Android 13
and later the receiver is exported for these three protected broadcasts
because SystemUI can send the unlock notification from a separate UID.
Android release builds use R8 to reduce the code mapped by the background
process.

The native Android project requires Android 10 (API 29) or newer. Its [pixel gate](../../app/android/README.md#android-pixel-gate) exercises Compose routes in both themes.

Android and iOS include both `remote_device` and `external` in **Other devices** with or without a keyword. The [source filter](../contracts/history-search-contract.md) uses stored origins, so unpairing a device leaves its retained history searchable. Android also offers **External source** alone. Its search shortcuts and source menu share the same options, and results and counts use the same query.

When Home stops outside a configuration change, the native UI drops its
2 MiB history preview cache, cancels pending loads and releases preview results
except full text in an open overlay. On reconnect it reloads missing results
for remaining observers. Cards observe their own result, and cache entries
are keyed by record, revision and presentation. The cache reserves 128 KiB
for text and file names and 1920 KiB for previews with bitmaps. A cache hit
skips the worker queue. On a miss, workers check cancellation after export
and decode, then prepare thumbnails for drawing. Grid previews fit within
384 pixels, list icons use a centered 52 dp crop and compact rows skip image
decoding. Detail and send views still request the original preview.
A late decode cannot populate a subsequent foreground session. Neither
process is terminated for memory reclamation. When the Android host successfully
suspends networking in the background, it schedules one Go heap release after
three seconds. The host checks the same Engine is still suspended, background
sync is still disallowed and every retained operation has finished. Resuming
or shutting down cancels pending work. Releases are at least 25 seconds
apart. The [Android binding build](../../bindings/scripts/bind-android.py) sets
Go's `madvdontneed=1` default so scavenged pages can leave the resident set
without waiting for memory pressure. The active foreground service retains
its existing sync policy.

The app's steady-state target on the reference Xiaomi
14 is at most 69 MiB of total resident PSS across its processes, both after
boot recovery and after opening History and pressing Home. The acceptance
procedure records the unchanged foreground-service identity and samples
resident PSS separately from proportional swap.

The development app, Share and Keyboard use the same [variant-specific
App Group](../contracts/device-contract.md#mobile-nearby-pairing) on iOS devices
and Simulator. The host resolves the Engine profile, incoming shares and
keyboard snapshots from that container. The production legacy import group
is separate from the active production profile.

The keyboard guide treats the system keyboard list as an installation hint.
Only the extension checks current Full Access. A trial can report a writable
App Group heartbeat from this visit for up to one minute. Backgrounding
invalidates the observation. Focus and input mode changes trigger checks.
Typing does not reload preferences or send keystrokes.

The iOS Keyboard Extension targets iOS 16.4, matching the host app.
Without Full Access, it reads text and links from the
local App Group snapshot and inserts them through the active text input.
The keyboard tracks consecutive text and space insertions for undo. Before
deleting, it checks the document identity, empty selection and fingerprints
of the expected text on both sides of the cursor. A mismatch, cursor scrub
or keyboard dismissal discards the stack. This includes cases where the
host truncates the expected context. Replacing a selection or joining
an existing character also clears undo history.
Full Access enables image clipboard actions, changes to pins, and live sync.
The app and keyboard both fetch up to 50 recent records and 25 pinned records
independently. The snapshot keeps their union in recent-first order, storing
each ID once. Both windows share the 20-image limit. The pinned tab and its
badge show at most 25 pins after local changes.

Each keyboard history row shows a single tail-truncated line. Tapping a text
row inserts its message, including the surrounding message for a verification
code. Up to two local suggestions insert just the selected field. The keyboard
uses contextual patterns on the first 320 characters for these shortcuts.
A left swipe or the More button reveals row actions. Opening another row or
scrolling closes the previous one. Text rows offer word selection by swipe
or long press. Long-pressing an image opens its preview.

The picker uses the system tokenizer and preserves source offsets across
word and character modes. VoiceOver exposes each token as a button with
its selection state. Activation uses the same selection as a tap.
A tap toggles a token, horizontal dragging paints
a selection and vertical dragging scrolls. Long messages use pages of 1,000
characters. Select All covers every page. The picker also checks the first
2,000 characters for additional fields and named entities on the device.
Insertion uses the same undo checks as a text row.

With Full Access, Send To lists trusted devices in two columns. Icons use
the reported device kind. The keyboard updates the status on existing peer
refreshes. The status reflects connections on enabled, authorized bindings.
A tap selects a retained history ID and one trusted device. A sync summary
can advance the revision of the same record. It must not block a second
recipient or a retry. The panel checks that the history row still exists.
Engine validates the retained content on submission.
The panel stays open. Each device button tracks its own attempt. Other
devices remain selectable. Only a retryable result allows a retry on that
button. An attempt can update only its original row and device. Closing the
panel clears completed results. Active attempts survive history window
changes and continue after dismissal until completion or keyboard shutdown.
An attempt that finishes offscreen leaves the button available on the next visit.

Both extensions use the Swift sender in
`app/ios/Host/Extensions/`. It reads the selected device's
enabled routes and submits the existing history ID on the host's Engine
queue or actor. If that device has an approved LAN binding but no usable
connection or Relay route, the picker waits before the first submission.
It checks readiness every 500 ms for at most 30 seconds. A changed LAN grant
or loss of trust ends the wait. Only a committed `no_targets` without an
operation can trigger another submission after a route becomes available.
No queued or ambiguous request is replayed.

Each active operation has its own event observer with a 750 ms fallback.
Observations expire after 30 seconds without progress. The sender matches
the request, operation, history when present, and target before applying a
result. The ring uses reported byte counts. Finishing a write or entering
the queue does not establish delivery. Only a remote receipt confirms
delivery. Relay storage means waiting for reception. A discarded target,
an unconfirmed result and a retryable failure have separate labels.
An explicit target superseded in the waiting slot before any receipt
is retryable. An interrupted send or an unconfirmed local write still
requires a receipt check before resending.
Manual sends never enter the automatic capture batch or its retry queue.

The iOS main app and keyboard take turns holding the Engine's App Group data
directory lock. The main app admits its normal Engine startup when iOS reports
the app active. It defers a pending initialization until the app becomes active
again. The keyboard admits startup while its view is visible. Lifecycle
callbacks revoke the current startup generation before queuing shutdown.
Engine close attempts storage shutdown before releasing the data directory
lock. An error in either step leaves release unconfirmed.

The main app lets admitted sends, including Relay uploads, run for up to
25 seconds in the background, reserving five seconds of the available time
for Engine release. The iOS host updates the existing Live Activity from
Engine byte counts during this window. It ends the activity when sends
finish or the window closes. The host retains active sends until completion
or Engine release. The foreground transfer center reads operation snapshots
on registration, operation events, resync and activation. It consumes the
last background snapshots before retiring them. A new Engine never looks up
an old operation. Without a terminal receipt, release leaves the delivery
unconfirmed. Resetting the profile or terminating the process clears this state.

Keyboard snapshot refreshes run while the app is
active. During handoff, a pending refresh checks the short snapshot budget
between items and before publishing. The last complete snapshot remains
available if the refresh cannot finish. The keyboard releases its Engine under
a scoped system activity after its view closes. The Shortcuts background entry
requests execution time before opening an independent Engine. It leaves time
for release and keeps its work budget separate from normal foreground startup.
[Shortcut target selection and delivery](pipeline.md#current-behavior) use the shared
profile. An unavailable App Group cannot select a different profile.

The iOS host records Engine close success or failure in the local system log.
A host that cannot confirm a close keeps ownership of that instance and stops
opening replacement instances through the same entry point.
See the [Engine lifecycle contract](../contracts/engine-contract.md#4-生命周期).

The iOS Keyboard Extension places its dismiss button immediately after Delete
in the edit row. The dismiss button remains visible when history is empty or
Full Access is off. The edit row uses an icon-only undo key with the same width
as the category sidebar. The space key fills the remaining width and narrows
as the keyboard narrows. A separate globe row appears only when iOS requires it.
On iPhone, the extension sizes the keyboard from the height of its current
display in points. It uses bounded portrait and landscape ratios and a smaller
height without Full Access. The category sidebar stays to the left of the
history. A tap selects a category directly. Each downward swipe inside the
sidebar selects the next available category. Each upward swipe selects the
previous category. The highlight moves to the selected category, and the
sidebar scrolls to bring that category fully into view when needed. The Sync
button stays in the sidebar footer and responds to taps.
The extension recalculates during layout and stores no display dimensions.
Before the display is available, it uses the fixed fallback height. iPad keeps
its fixed height.

The iOS main app and Keyboard Extension use local-only pasteboard writes for
received content and history application. They relate a successful write to its
native snapshot and share the observation state through the App Group. See the
[clipboard observation and application contract](../contracts/engine-contract.md#8-剪贴板观察应用与防回环).
The shared Engine compares automatic captures with recent authenticated
paired-device receipts, including when a host deferred the clipboard write. See the
[clipboard pipeline](pipeline.md#current-behavior).

The iOS Keyboard Extension observes captures through the Engine and keeps a
bounded send queue while it is open. A capture retained as local only stays out
of that queue. For the current capture, the keyboard
resends the existing history item once to each peer whose initial relay send
failed with a retryable error and whose peer session is now connected. It
checks both operation and device events, so either event can arrive first.
A manual retry uses up that peer's automatic retry. Closing the keyboard clears
the queue.

On iOS, Settings → About opens the published iOS privacy policy in the
system browser.

The iOS and Android product onboarding ends with an optional telemetry choice.
Both actions save the choice before entering the app. The settings preview
shows the same page without changing the saved preference. Settings → Privacy
can change the choice after onboarding. The consent page opens the iOS privacy
policy on iOS and shows a local privacy explanation on Android. The F-Droid
Android distribution completes onboarding with uploads disabled and omits the
consent page and telemetry settings. Its local diagnostic capture and export
remain available. Google Play and F-Droid builds delegate Android updates
to their stores. Only direct builds expose the APK updater. See the
[Android release workflow](releases.md) for distribution settings.

Live settings use the Engine's revision-checked settings API. The mobile
binding saves user-facing Engine settings in `mobile-settings.json` and manual
self-hosted relay keys separately in owner-only `mobile-relay-secret` (mode
`0600`, target-bound `{"target", "access_key"}` JSON). Each file is replaced
independently via temp-file write/sync/rename; if persistence fails on
`UpdateSettings`, the binding attempts best-effort restoration of the prior
secret file and in-memory Engine settings state (ignoring restore errors). On
startup, `loadRelaySecretForTarget` admits a persisted key only when its
recorded canonical target matches the loaded `sync.relay.url`; unattributed
legacy records, target mismatches, or malformed records are rejected and
scheduled for removal before networking starts. Only the owner of the
profile lock can remove an invalid record or correct `has_access_key`.
Before writing a repair, the binding checks that the settings and credential
still match its startup reads. A competing app or extension leaves both
files untouched and can retry after the owner releases the profile.
An extension defers startup cleanup and validates its snapshot under
the lock before starting. This prevents a stale retention policy from
evicting history during an ownership change. While cleanup is deferred,
the extension can still receive files within the available storage budget.
Existing cache files remain held and provide no credit for new reservations.
The binding also manages Unic Cloud PKCE session exchange,
`cloud-session.json` persistence, scoped relay device credential rotation,
HTTPS-only advertised `relay_url` binding, non-blocking admission via
`engine.Options.RelayAuth`, and authoritative revocation inside the in-process Go
runtime shared with headless background services and the iOS Keyboard Extension.
The shared Cloud manager saves a private request ID beside the old refresh
token before dispatch. A started refresh can finish after its caller leaves
the foreground, bounded by the original deadline and eight seconds. If the
reply or local write fails, the next owner reloads the same operation under
the profile lock. Cloud can return its still-current successor without
rotating twice. See [Cloud session recovery](../contracts/hybrid-relay-contract.md#cloud-session-recovery).
The mobile binding reports the stored Relay setting separately from the
effective setting. The Engine uses the stored setting to distinguish profile
withdrawal from a temporary credential hold. See the
[clipboard pipeline](pipeline.md#current-behavior).

On iOS and Android, Settings > Advanced network > Hybrid Relay includes a
**Self-hosting guide** link below the server address controls. The link opens
the guide in the browser even when Relay is off. The guide is in Chinese
when the app uses Chinese and in English for all other app languages.

In Developer Options, the transport section subscribes to the policy fields,
settings availability and relay enablement. Switches show pending edits locally.
The active route reflects confirmed settings. The settings queue applies each
edit to the latest revision. A failed edit rolls back without disabling unrelated
switches or refreshing the smoothness monitor. On iOS, the route reserves space
for the localized three-channel summary so wrapping does not move the switches.
On Android, the summary uses at least two lines of supporting text below the
title. See the [outbound policy](../contracts/engine-contract.md#developer-outbound-transport-policy).

The existing mobile Send To sheet selects paired devices for explicit file
sends. The Engine selects LAN Direct for an eligible file batch over the
cross-network limit. Both devices must approve LAN independently. A cross-network
connection cannot carry this file transfer. On Android, a seekable Storage Access Framework file with
a persisted read grant can remain an external history reference. The Engine
reopens its descriptor and reads chunks by offset. Both mobile hosts publish
standalone LAN Direct files and folders in their private inbox and keep references in history.
The mobile binding opts into `internal/privateinbox` at exclusive startup.
It inventories completed roots before receiving new transfers. History removal
and the last content release check remaining references before unlinking a root.
Desktop downloads and external sources keep their original ownership.
See the [mobile private inbox policy](../contracts/history-contract.md#mobile-private-inbox).
Mobile shows a send state while byte counts are unavailable. Once byte counts
arrive, the progress indicator uses the reported bytes and the total. The
delivery state still follows the receipt.

Browser sign-in uses SecRandomCopyBytes on iOS and SecureRandom on Android for the PKCE
verifier and OAuth state, and its native SHA-256 digest for the S256 challenge.
On iOS a callback received in the background waits up to ten seconds for the
host to resume the Engine in the foreground. The host keeps the grant in
memory, exchanges it once after resumption, and discards it on timeout,
shutdown, or resumption failure. The normal background release frees the
shared profile for the Keyboard Extension.
The mobile clients pass only temporary authorization parameters to the
Go binding and receive secret-free status snapshots without retaining tokens or
relay keys in presentation state, while official relay settings hide manual key
controls and self-hosted URLs keep write-only key entry (separate from Cloud web
`/account/api-keys` and `/account/devices` acceptance). The native bridges run
Cloud status and monthly relay usage reads outside the serial Engine queues.
The iOS host checks the Engine, foreground generation and sign-in before
publishing a result. The sign-in includes the account, origin and sign-in time.
Engine shutdown cancels pending usage reads. Cloud serializes token refresh
and revocation with session changes, and performs the usage GET outside the
session lock. The settings cache belongs to the current sign-in.
Replacing the session drops pending usage results, and Engine `operations`
events make cached usage eligible for refresh on the next settings read.
Emulator/simulator UI
and cold-start checks over preset interrupted disk states pass, whereas live
mid-write `SIGKILL` crash injection, exhaustive filesystem error recovery,
native browser PKCE callback redirects, signed App Group / Keyboard Extension
handoff, Android background renewal, and physical-device two-peer sync remain
separate unverified boundaries. The host stores automatic clipboard detection
and automatic application separately. Android observes clipboard changes only
while the app can read the clipboard. iOS offers an explicit read after
detecting a change.

The history views obtain file names through short-lived content leases.
Android history uses the mobile binding for single-image file previews. The mobile binding checks the image header against the file extension
and limits each file preview input to 32 MiB and PNG or JPEG previews to
16 million pixels. For a single HEIC or HEIF file, the history view asks the
local system decoder for a PNG thumbnail with a longest edge of 1,024 pixels.
Android uses its decoder on Android 9 and later when it supports the image.
The binding publishes the validated thumbnail in the private preview cache.
Android checks the file name even when the MIME type is generic. For WebP,
GIF, BMP and AVIF, the [Android host](../../app/android/host/src/main/java/app/uniclipboard/engine/AndroidEngineRpc.kt)
checks a single leased file against the 32 MiB limit and stages it under
an opaque temporary name in app cache. Android ImageDecoder checks the
format and the 16 million pixel limit before decoding a still frame where
supported. The host removes the temporary source after decoding or failure.
File previews
keep the file label and name, including when the grid displays an image.
Detail and long press decode at most 1,024 pixels on the longer side for
these files. The send panel uses the list thumbnail. Compact rows skip decoding.
The file card remains usable if a preview is unavailable. Export and send
use the original file.
The [iOS app](../../app/ios/Unic/HistoryPreview.swift) checks up to 64 KiB
of a single file with Image I/O, regardless of its name or declared MIME type.
The host releases the Engine lease after export. Within a foreground history
snapshot, it reuses up to eight temporary file originals totaling at most
32 MiB, keyed by item and revision. Missing or incomplete files require a
fresh export. History changes, suspension, migration and preview cleanup
discard the cache. A viewer or decoder can finish with an evicted file.
The last reference schedules deletion. Grid, list and detail previews use
the primary image. File preview bitmaps are limited to 16 million pixels. An unsupported
or unavailable image keeps its file card. Filtering, saving, copying and sending
preserve the original file. The iOS Keyboard Extension includes eligible PNG
and JPEG files in both live history and the shared snapshot. It uses the same
thumbnail and image-copy limits as other keyboard images.

The [iOS history grid](../../app/ios/Unic/HistoryItem.swift) keeps visible
thumbnails during tab switches and compact detail transitions. A card reuses
its bitmap when the record revision and pixel width still match. Scrolling
a card off the active grid clears its preview and render key. The card must
decode again on return. Clearing this state does not guarantee immediate
deallocation of the previous image.

The grid and both detail layouts share a
[serial image decoder](../../app/ios/Unic/Media.swift)
outside the main and Engine queues. It reads the preview source at
the display width in pixels and accounts for orientation and square cropping.
The requested long edge is at most twice that width. The full-screen viewer
keeps the current bitmap during a gesture. At the end of a zoom it reuses
the bitmap if its long edge already matches the requested pixel count,
including further zooms beyond the source resolution.

For upright RGB images with 8 or 16 integer bits per component, the viewer
draws directly into a Core Graphics bitmap when the requested long edge
exceeds half the source length. The bitmap keeps the source color space
and component depth. At native resolution the draw uses no interpolation.
Smaller thumbnails, rotated or mirrored images and unsupported bitmap
formats use Image I/O thumbnail generation. Display resizing never rewrites
a stored representation.

An original TIFF representation uses the same private preview cache. The mobile
binding stages the leased bytes on disk and serializes thumbnail generation. It
accepts TIFF supported by the Go codec up to 128 MiB, 20 million pixels and 8,192
pixels along either dimension. The codec performs a full 8-bit decode before
scaling. The binding publishes only a PNG with a longest edge of 1,024 pixels.
A failed preview keeps the image card and the original TIFF export available.

Photo pickers stream the supplied file bytes through the Engine's existing file
submission path. iOS requests the current photo representation from the system.
Android camera capture supplies its JPEG file. The iOS camera uses its file URL
when available and uses a bounded PNG representation when it supplies pixels.
These file submissions follow the existing file sync policy. The photo and
document exporters stream the saved parts with their original bytes. System
sharing uses native share sheets. Directory details show up to 200 entries from
the stored snapshot or the direct children of a live reference.

Android [add actions](../../app/android/src/main/java/AddActions.kt) route
selected content through the host and the Engine. The former Android picker
recovery scenario is still an acceptance requirement. Treat it as unverified
until the original binding, expiry, cancellation and remote receipt cases
have been replayed on the native build.

The client coalesces Engine events by kind. History, device and status reads
run independently. Startup, foreground reconciliation and resync refresh all
collections. Pulling to refresh on the clipboard home screen also requests a
Relay mailbox query and wakes any SSE reconnect backoff. Local refresh finishes
independently of network completion. Later receive events update the history.
See the [Relay receive contract](../contracts/hybrid-relay-contract.md#45-relay-receive-buffer-and-consumption).
When the iOS host reports that it reopened the Engine, the client
adopts the current Engine snapshot before reading the collections again. The
device list refresh includes connection changes made during the transition, and
subsequent device events use the new instance ID. The client discards device
reads superseded by a newer request or an Engine instance change.
Image previews use a private cache limited to 120 files and 100 MiB.
Reconciliation removes previews for deleted or expired history.
Explicit cleanup can partially succeed before returning an error. Regardless of
its result, the client invalidates preview caches and superseded history
requests, clears cached preview URLs, and releases the pagination loading state.
A preview response from an older cache epoch cannot repopulate the cache.
Opening Storage or completing cleanup refreshes the disk estimate. On iOS,
[Storage](../../app/ios/Unic/Preferences.swift) requests a fresh estimate
when the cleanup attempt ends, including after partial removal. It restores
the cleanup action and lets the original error reach the app alert. The binding
measures the profile and cache. Android uses per-UID storage statistics and iOS
counts the application bundle and private containers. The managed storage
limit excludes the private inbox. A save reads the original private file directly.
Android holds an open descriptor during the picker. On iOS the binding creates
a temporary hard link under the export name. The storage estimate counts these
bytes once, under received files while the inbox entry exists and under cache
if only the temporary link remains. The picker or Photos can open it
even after background shutdown releases the Engine lease and the last history
reference expires. Completion or cancellation removes the link. Sharing uses
separate bytes.
The mobile history menu offers photo-library export for a single available image
or video part. Received files can have a generic MIME; the client uses the file
extension to offer the action, and the native host validates the staged original
before saving it to the photo library. Image details also expose the action in
the More menu. Other file exports remain available through the system document picker.
See the [mobile settings and media receipt](../exec/0031-mobile-m2-receipt.md).

The device screen reads pairing operations on Engine operation events,
resync, and foreground reconciliation. Both peers compare the shared
fingerprint for a new identity. The Android and iOS approval sheets use the
same choices as Desktop. Describe the built-in paths by capability (direct
sync on the local network and cross-network sync), without backend names.
For an existing trusted peer they explain the LAN
request without another fingerprint check. An authorized Tailcat path stays
authorized. When both paths are pending, show both as the initial selection.
The Change menu updates the selection without submitting it. Only the primary
button approves the displayed scope. Keep rejection visible. Submission, rejection and cancellation have distinct feedback.
The local device row displays the Engine
device ID. The ticket view clears on close, expiry and backgrounding.
On iOS, Add Device and code entry close the pairing sheet before opening
the native QR scanner. Only a scan request starts the scanner after the
sheet finishes dismissing. The Devices page opens the scanner directly.
On Android, tapping a tab or releasing a drag on the navigation pill switches
pages. All three root pages share one navigation pill so its selection
indicator travels continuously between tabs. Selecting the current Devices
or Settings root again leaves its data and scroll position intact. The
refresh button still reloads the page. Settings waits for its own host snapshot
before displaying Auto-copy received and Auto-send copied. A Devices snapshot
has no host values. During refresh, both switches keep their last appearance
while the rows temporarily block writes. Only the incoming page animates, including when returning from a settings page or device detail. The scanner waits for the activity to regain focus after the pairing sheet closes. The [device card](../../app/android/src/main/java/DeviceStatus.kt)
shows connection status and a scanner shortcut. Refreshing the device list
keeps the Add device and scan buttons active. Edits that depend on a device
revision wait for the refreshed data. Saving still disables both buttons. Add device opens a sheet
with Nearby on supported systems, scanning, code display and code entry.
The sheet closes before opening the selected method. The secure code dialog focuses the input on
open. Selecting a recommendation requires confirmation before sending a
candidate request. It never grants trust.
[Nearby](../../app/android/src/main/java/PairingNearby.kt) uses the
[foreground discovery window](../contracts/device-contract.md#mobile-nearby-pairing)
on Android 14 and later. Available approval buttons name the exact paths.
Android 17 and later require local network permission. Code pairing remains
available independently.
History tags use revision-checked updates and Engine tag queries.

Android SAF copies the selected v1 backup to private cache before passing
it to the existing migration session. Android share intents stage
items for import in the main application. Both platforms cap pending share
payloads at 4 GiB and keep separate item-count limits.

When the iOS app shares diagnostics, history or selected text, it adds an
empty representation specific to its own Share Extension. The matching
extension completes immediately without opening the shared profile. After
the system sheet closes, the host checks the completed activity identifier,
stages its original items and publishes them to the inbox for **Send To**.
Cancellation and other activities leave the inbox unchanged. The marker
alone cannot import data or authorize a send.

For shares from other apps, the iOS 16.4+ Share Extension presents its
SwiftUI device picker in the source app. The picker fills the system extension container. It does not present
a second sheet. Device discovery and input staging run in parallel. While discovery runs, noninteractive placeholders reserve the
first row of device cards. Reduce Motion disables their pulse and fade.
The picker shows devices without displaying the shared content or decoding
image thumbnails. Compact layouts use smaller avatars. The send button stays below the scrolling
content. Local trusted devices are selectable before networking starts.
Send accepts the selection while staging finishes. Dispatch requires a
ready draft, a running Engine and a fresh trust check.

The app, keyboard and share targets link one app-embedded dynamic
`UnicCore.framework`. Only one process can own the initialized App Group
profile at a time. The extension uses the same bounded lock acquisition as
the keyboard. Clipboard observation and application are unavailable. The
extension only requests app activation when the user taps **Unic ↗**. It
never reads clipboard contents.

The app, Shortcuts, keyboard and Share Extension use the same
[iOS format list](../../app/ios/Host/IOSClipboardFormats.swift)
for plain text, HTML, PNG, JPEG, TIFF, WebP, GIF, HEIC and HEIF. The
clipboard and Shortcuts image selectors use the image subset. Native image
write-back remains PNG-only. The Share Extension advertises no write
formats. Its input comes from the source app's item providers. The system
matches a data representation on every attachment so an HTML-only provider
can appear alongside links and files. The extension checks the combined
item count and selects the representation before loading it.

Each presentation privately stages up to 20 text, URL, image, movie or file
providers. It reserves space across active drafts and published items under
a short lock, with a 64-item total and a 256 KiB limit per text item.
File copies use the provider's suggested name or source name and preserve
the bytes. File URLs use the source extension for type inference. A live
directory lock protects each draft from abandoned-draft cleanup.

Selection starts empty. Only Send commits each item locally, checks for a
retained history ID and calls `SendHistory` with the selected trusted devices.
The iOS extension and the app's incoming share sheet mark only that send as
a system share. Android imports supported encoded image streams as images.
The Engine sets `send_intent` to `share` for every content type on this path,
including images shared from Photos or a file manager. The receiver decides
whether to save a file. Later history sends use `explicit`.
Each recipient has a separate ordered queue. The extension reuses one local
history entry per item. The shared extension sender handles readiness and
submission for each recipient. A ready LAN or Relay route can send
independently of P2P. A waiting arc shows
no percentage. Transfer percentages use only Engine byte counts. Only `remote_received` confirms a
remote commit. Relay storage and refusal have separate outcomes. A local
write waits for a receipt and remains unconfirmed if none arrives. Only
retryable pairs reuse the same history ID for a user-requested retry.
Stopping cannot undo a delivery. An unconfirmed close retains the Engine
and prevents another acquisition. Unpublished drafts are released after the
last provider callback. No background delivery is promised.

**Unic ↗** only requests app activation. The extension releases its Engine
before asking its window scene to open the matching app variant. The URL
carries no share data. Opening Unic does not publish the draft, send content,
or request another picker. If iOS declines, the extension stays open and
shows an inline message. It can reacquire the profile to retry failed
targets using the saved history IDs. Successful targets stay complete.
The action is disabled during delivery.
A commit without retained history stops the batch.

The host reads the queue on mount and activation.
The iOS native host defers queue reads and saves while it is in the background
and prompts another scan after it restores the Engine in the foreground.
The host defers unreadable entries until another activation or handoff and
continues scanning later entries. It removes an item only after the app
accepts its decoded history record. If removal fails, the running app retries
cleanup without reopening the sheet. The last dismissal or failed scan
restores the manual clipboard probe.

In the standalone Android Dev build, [HomeActivity](../../app/android/src/main/java/HomeActivity.kt)
routes cold and warm share intents to [ShareCoordinator](../../app/android/src/main/java/ShareCoordinator.kt).
The Binder connection announces the share before foreground activation, including
after reconnect. A private inbox entry retains its request ID across retries.
Only a panel opened from this queue marks a history resend as a system share.
An unsaved draft stays open until dismissed.

For existing inbox entries and Android shares, the main application saves staged content to local Engine history without
requesting network dispatch. Once saved, the item opens in the same device
send sheet as the history action. The first saved item in an incoming batch
advances an open send sheet to the shared item without a manual dismissal.
The host waits for a visible sheet to finish dismissing before it presents the
shared item. Other items in the batch remain queued. Dismissing the sheet keeps
the history record. Both entry points require an explicit device selection and
reuse the stored record when sending. The sheet reads transfer status from the Engine.
The Android [recipient tile](../../app/android/src/main/java/SendAvatar.kt) draws
progress clockwise on a rounded rectangle around the avatar. Its corner badge
distinguishes device type, receipt, relay storage and failure. The history send
sheet keeps the preview and broadcast controls outside the scrolling grid
when the window has enough height.
When local dispatch rejects the send for exceeding a size limit, the sheet
directs the user to Settings → Storage to adjust the single-file or total
content limit.
Each opening of the in-app sheet ranks trusted devices by descending local count of explicit
sends queued from the sheet. Ties use the Engine's device creation order.
The app saves the counts on this device across restarts. The ranking uses the
counts from when the sheet opened. Connection and relay availability update
on the existing cards without changing their order.
The sheet counts connected trusted devices as available. A disconnected
trusted device also counts when it has a ready relay route, Relay is enabled
and the outbound policy allows Cloud. Broadcast targets these devices.
When LAN Direct is allowed but Cloud is unavailable, broadcast preserves
the previous target set of connected trusted devices and trusted devices
with a ready relay binding. The binding limits the scope of the attempt.
It does not establish LAN reachability. Only the Engine knows LAN candidates.
When the attempt includes additional devices, the sheet shows the number
of targets separately from the known available count. Device status and
iOS Live Activity estimates do not infer a LAN route from a relay binding.
Explicit selections still go to the Engine. Broadcast filtering does not
restrict progress tracking for accepted operations. Reported operation
routes take precedence over estimates. The iOS send sheet and Home use the same
rule for a multi-target send, including after the sheet closes. The Live
Activity leaves the route blank while any target route is unknown. Once all
routes are known, it shows the common route or `hybrid` for distinct routes.
Opening the same history item in a new sheet shows only ongoing transfers
from earlier sheets. Completed and failed results stay in the sheet where
the user started the send.
The user can dismiss the sheet during preparation, queueing, transfer, or
confirmation. On iOS and Android, the app continues submitted transfers
after dismissal. Queued transfers start when ready. The user can cancel a
selected transfer with the device tile's cancel action.
The iOS transfer center also follows camera, photo picker, file and clipboard
operations by their Engine targets. A local save alone creates no transfer.
The history menu and the dock open one sheet on the main screen. It stays
open when the last send finishes and the dock disappears.
Retry submits only the failed device with the original history ID and
preserves the system share intent. The Live Activity uses aggregate progress
without exposing names, identifiers or previews.
A late file picker or clipboard result cannot start another send from the
closed sheet. Saved history and completed deliveries keep their results.

When clipboard detection is enabled, the iOS host probes for text or images
after the main screen subscribes and when the application returns to the
foreground. Auto-push reads eligible new content through the Engine clipboard
observation pipeline. With Auto-push off, Home offers a manual read. If an
automatic read cannot obtain the content or the observation fails, Home offers
the same manual read. The automatic observation pipeline follows the Engine
automatic sync policy and suppresses clipboard writes made by the app or its
keyboard. A successful read clears the Home prompt for that clipboard version.
The foreground host reports clipboard reading as available after it reads a
supported payload from outside the app. It keeps that result across Engine
reopens in the same app process and updates it when a supported payload cannot
be read. The paste permission buttons in onboarding and Settings read and
discard the clipboard payload.

The Android foreground service keeps the app-owned Engine active
while the service runs. Clipboard observation still requires the foreground
conditions reported by the host.

For a manual clipboard upload, iOS reads existing HEIC, HEIF, JPEG, or PNG
data from the pasteboard. Android reads encoded image data from the clipboard
URI. The hosts keep the encoded bytes. iOS imports PNG within the Engine
representation limit as a clipboard image. Android selects among seven
advertised image MIME values and streams the selected URI under its format
limit into an image representation. A single clipboard URI with a Provider
`image/*` MIME also enters that path when the clip advertises only
`text/uri-list`; explicit picker and camera files retain File kind. Android
submits manual uploads through its clipboard observation pipeline and
bypasses the recent peer fingerprint comparison for those reads. When iOS receives only pixels,
it renders a standard-range PNG with a longest edge of at most 3072 pixels
and checks the resulting size against the Engine representation limit.

The mobile host detects a system share before it resumes automatic clipboard
work. Send To holds the share session through import and dismissal. While the
session is active, automatic clipboard capture and application pause. Remote
receipts remain available for manual copy. On Android, the UI reports the
share session to the Engine owner before it reports foreground activation.
After dismissal, iOS offers manual capture for the clipboard content that
was already present. The native Share Extension stores the pasteboard
change counter in the App Group before enabling Send. At dismissal it
atomically refreshes that counter. If the refresh fails, the original
counter still protects the earlier copy. Unic requires manual capture for
a matching counter or an unreadable record. A newer copy follows the usual
capture policy after a direct share. After an in-app handoff, the first
probe after dismissal treats the current copy as manual even if its counter
changed during the handoff. Android uses the
next readable clipboard snapshot as a baseline. Subsequent copies use the
ordinary capture path.

Immediately before an automatic write, each mobile host checks for an
unobserved local clipboard change. The host defers the write on a conflict.
It also defers application of a Relay catch-up receipt after a local clipboard
change in the current foreground session. The clipboard and an explicit send
can progress independently of mailbox download and local receipt commit.

Android can capture verification codes from new incoming SMS broadcasts.
The setting defaults off and requires the operating system's incoming SMS
permission. The native receiver accepts only a single unambiguous code. It
submits the code as plain text through the automatic capture pipeline, without
writing to the system clipboard. The Android host applies the existing
background runtime, upload, network and automatic capture gates. Engine
applies its automatic sync and backend text policies. The sender and message
body are discarded after recognition. See the
[Android SMS acceptance procedure](../exec/android-sms-verification-capture.md).

The mobile binding build trims Go source paths and omits Go symbol tables and
DWARF data from the iOS XCFramework and Android AAR. Native packaging retains
its own debug symbol settings. Android uses the NDK-built SQLite driver on
ARM64 and x86-64. The binding build enables FTS5 with the `sqlite_fts5` tag.
The Android host sets `SQLITE_TMPDIR` to the app's private cache directory
before loading the binding. SQLite uses this directory for temporary files
during history deletion and other database operations. The store and backup
reader retain the same schema and connection policies.

The Android development build keeps its isolated shell identity. The production
variant preserves the previous mobile package identities and resolves each
platform's version independently from `release/products.toml`. The Android
shell skips automatic update checks. Developers can still check for updates
manually in Settings. The mobile binding owns its observability controller
and the profile's upload switch.
See [release construction](releases.md) and [observability](observability.md).

Android and iOS build from their checked-in native projects.
`npm run verify` checks source boundaries, TypeScript, design invariants,
Android prebuild and the Android Metro/Hermes bundle. The native live suite covers first install,
history and search, the device page, and diagnostics. Store candidate
construction and physical-device sync soak have separate acceptance evidence.
See [the UI shell receipt](../exec/expo-ui-shell.md),
[the Engine integration receipt](../exec/0031-mobile-engine-integration.md),
and [the mobile release preparation receipt](../exec/0031-mobile-m5-receipt.md).


### Resuming a later Desktop migration

Settings > Storage > Migrate from v1 pauses Desktop integration, closes the
Quick Panel, and stops its owned service before opening migration. An
independently running service keeps its ownership. The shared profile receipt
keeps the later migration intent and, once import begins, the selected source.
Cancellation preserves the intent. Desktop can reopen the migration screen
after restart, and CLI can resume the same import. Successful verification or
an explicit decision to skip clears the pending intent for both.
Previously initialized profiles keep their initialization while this optional
import remains pending. See the [profile initialization contract](../contracts/local-service-config-contract.md#explicit-cli-migration-initialization).


<a id="native-boardui-first-slice"></a>

## Native BoardUI presentation

`app/desktop/boardui` is the reusable native mygo control/resource package. `app/desktop/internal/desktopkit` is the application-only composition layer. Production main/setup/Quick Panel, the full Desktop demo and the separate bounded component demo use this single presentation. Core Engine and UI-free CLI/service dependency graphs remain UI-free.

The fixed visual source is official MIT BoardUI export `ec5c5eb3e29c2441be63b9422cd54f411ef23466`. The current [source lock](../../app/desktop/boardui/assets/source-lock.json) records 111 source-resolved semantic/accent colors per scheme, 52 composite type styles, source geometry/motion and the pinned Inter font. The application uses a bounded functional Remix set with its [own source lock](../../app/desktop/internal/desktopkit/icons-source.json) and independent notice. The public package retains its separate small helper-glyph set. Generated resources have no web runtime dependency. Code-defined immutable light/dark themes use up to twelve base colors per scheme through `boardui.NewPaletteTheme`; component states derive from those bases, while `WithOverrides` applies exact final token replacements. Empty palettes preserve source colors. Public controls, `desktopkit` compositions and native `ui.Theme` share the resolved colors. The [theme guide](../../app/desktop/boardui/README.md#code-defined-color-themes) documents host injection and the complete [color catalogue](../../app/desktop/boardui/COLOR-TOKENS.md). Default source resources remain unchanged.

Desktop dialogs, sheets and Quick Look share a `desktopkit` override for `dialog-backdrop`. The default is translucent cool gray in light mode and translucent black in dark mode. An explicit color theme takes precedence. Sheets use a soft shadow and an inset edge to keep the panel distinct from the workspace.

The public package exposes the implemented native controls and caller-owned state described by the [component contract](../contracts/boardui-native-contract.md). Product lists, navigation, search, tags, schema settings and sheets remain explicit application compositions; they do not imply that every free BoardUI item or a Pro template has been ported. The old skin solution and generator are not a fallback.

Canonical Desktop cases exercise the shared renderer with isolated profiles and synthetic data. The separate actual-React replay compares specific component scenes. Their reports distinguish source/build checks, software geometry/color results, production service behavior and native-platform evidence. Native OS keyboard/IME, platform accessibility, compositor/material output, multi-monitor focus/paste and Windows resource behavior require their own executed evidence. User visual approval remains separate. See the [package guide](../../app/desktop/boardui/README.md), [component receipt](../exec/boardui-mygo-implementation.md) and [production migration receipt](../exec/boardui-production-migration.md).

### Isolated mobile LAN discovery

The [Apple discovery adapter](../../engine/internal/transport/lan/discovery/bonjour_darwin.go)
publishes the same anonymous DNS-SD records on macOS and iOS. On macOS
it also browses for peers. It calls the system DNS-SD library through
the existing Go runtime binding, including in the macOS service built
without cgo. Discovery supplies candidates only. The Engine owns the
listener, peer authentication, admission and data transfer.

The mobile hosts register passive Android NSD and iOS Bonjour factories through
`bindings/mobile`. The [browser contract](../contracts/identity-protocol.md#isolated-mobile-browser)
routes transient observations through `internal/landirect` to the Engine discovery
link. Registration does not start a browser, advertise a service or prompt for
permission. The iOS app, keyboard and Share Extension declare
`_uniclip._tcp` and include the local network usage description. The main app
and keyboard request the multicast entitlement. Both extensions register the
native Bonjour browser before opening their own Engine. A native browser reports
its first terminal status through the sink for [local diagnosis](../contracts/observability-contract.md#41-结构与筛选).
