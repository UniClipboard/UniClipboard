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

| Component | Start here |
|---|---|
| `engine/api`, lifecycle and dependency checks | [Engine state ownership](#engine-state-ownership) · [Invariants](#不变量) · [Code map](#代码地图) |
| `unic-desktop`, BoardUI, Quick Panel | [Main window composition](#live-desktop-composition) · [Desktop processes and workspace](desktop-runtime.md) · [Panel demo](#desktop-quick-panel-demo) |
| Native clients, `bindings/mobile`, Android `:sync` | [Host processes](#mobile-clients-and-in-process-engine) · [Mobile UI and data](../contracts/mobile-client-contract.md) |
| iOS app, keyboard and Share Extension | [App Group lock and background sends](../contracts/ios-extensions-contract.md#app-group-ownership-and-background-sends) · [Shared sender](../contracts/ios-extensions-contract.md#shared-extension-sender) |
| CI, PRs and releases | [Check boundaries](releases.md#pr-check-trigger-boundaries) · [Builds and releases](releases.md) · [iOS upload retries and artifact verification](../contracts/release-mobile-contract.md#testflight-upload-and-retry) |
| HarmonyOS | [ArkUI and the Go bridge](#native-harmonyos-client) |

## 现状

- 根 `go.mod` 的模块路径为 `github.com/uniclipboard/unic`。移动端的 Go `gomobile` 绑定作为嵌套子模块位于 [`bindings/`](../../bindings/go.mod)（`bindings/mobile`，使用本地 `replace github.com/uniclipboard/unic => ..` 而不检查入库 `go.work`）；根模块 `go test -race ./...` 仅覆盖核心、插件和桌面端的 Go 测试。
- `engine/` 是公开 Go SDK，管理生命周期、设备信任、历史、处理流水线与同步调度；根 `internal/` 放核心实现及内置插件。`plugin/` 提供独立进程插件 SDK、RPC 和设置 Schema 工具，`plugins/` 放插件示例及开发说明。
- The root module and mobile bindings use Go 1.27.5 and the same Tailscale revision. During Tailcat client shutdown on Windows, the network monitor releases its mutex before waiting for system callbacks. This lets callbacks finish while an incoming identity handshake waits to read the local address.
- The Tailscale fork used by both modules delivers incoming TCP for an assigned Tailcat address in the 4via6 range to the local listener. Existing credentials and addresses remain valid, and forwarding to non-local 4via6 addresses retains the IPv4 target checks.
- Root `internal/v1migration/` provides old-history migration through the in-process `unic migrate` command. It includes desktop profile discovery and platform credential reads, such as macOS Security.framework. Engine does not import it. There is no separate migration program. CLI and Desktop setup share `Source.Run`, including automatic safe tag and color completion on every migration run.
- `app/service/` contains the UI-free CLI and service. `app/desktop/` contains the `unic-desktop` launcher and window roles, the resident `unic-helper`, reusable native BoardUI controls, application composition and native integration. Shared local protocol, configuration, paths and content conversion live in root `internal/local*` packages.
- `engine.Settings.Validate` validates Engine business settings. `internal/localconfig.Config.Validate` validates host settings and calls it. Engine does not parse TOML or watch configuration files.
- `app/mac/` 是独立的 Swift Package，保留 SwiftUI 界面与插件设置表单的实验代码，尚未连接 daemon；该客户端路线已取消，停止推进服务接入，现有实验画面不作为最终界面规格。
- The [Android app](#native-android-application) uses Kotlin and Compose. The [iOS app](../contracts/mobile-client-contract.md#native-ios-application) owns its Xcode project and native extensions. Both use [the mobile binding](../../bindings/mobile/engine.go).
- [Development builds](../../app/android/README.md) keep generated projects and installed binding copies local to each worktree. The [binding cache](../../bindings/scripts/mobile-cache.py) keys private builds by the selected Go sources, embedded files, module metadata, build recipe, tool versions and target architectures. It verifies the files before reuse. Production builds bypass this cache. The [iOS build settings](../../app/ios/Config/App.xcconfig) default to the development identity.
- Before starting the Engine, the Android host registers a Java network interface provider through the mobile binding. Tailcat reads a fresh interface snapshot from this provider because the Android app sandbox restricts Go's direct interface enumeration.
- The [E2E catalog](../../e2e/CASES.md) routes behavior changes to the owning test suites. [Test plans](../guidelines/e2e-development.md#handoff-template) record coverage and replay evidence. Repository docs checks validate suite links and script membership. The runners own behavioral assertions.
- [Local Git hooks](../../CONTRIBUTING.md) verify each pushed branch tip in a detached checkout. After a commit, documentation checks run alongside formatting of changed Go files and incremental lint of their owning packages. For TypeScript, JavaScript, Swift, Kotlin, Python and shell scripts, installed linters check only changed files. Missing tools produce warnings. Pre-push can consume one matching success for the same base and tip within ten minutes. Otherwise it checks the actual push range before sending the branch.
- The [PR checks workflow](releases.md#pr-check-trigger-boundaries) runs Linux fast checks, repository docs verification, React Doctor, docs-site, fast Go lint and SQLite schema verification for PRs and merge groups. Matching release paths also trigger an independent Linux metadata and branch check on PRs. Neither workflow runs macOS jobs on PRs.
- [Formal verification](../../formal/README.md#pr-ci) runs during development for modeled F1 and all F2 and F3 changes. Git hooks and PR checks do not run TLC.
- [Ten merged PRs](releases.md#ten-merged-prs) runs release acceptance for every ten PRs merged into `main`. A daily fallback checks the exact main SHA unless a verified full run already passed for it. Daily success or verified reuse resets the ten-PR count at the checked SHA. Acceptance covers all registered formal models and local protocol regressions, Go race tests, Desktop smoke, full Desktop DesignSpec, packaging and mobile acceptance. Desktop and iOS releases require their own pixel evidence even when reusing prior checks. CLI releases verify packaging and headless operation independently. Nightly and manual Full checks independently run diagnostics including DesignSpec and [memory and latency checks](desktop-benchmark.md#fixed-native-memory-checks). Before release, the gate runs packaging checks for the requested products unless verified results already cover the candidate and products. Release preparation pins that source. Builds and upgrades use the checked release PR head, so later merges into `main` stay out of the release. The full report compares planned and observed checks.
  During a partial rerun, GitHub can list a successful dependency again with a new creation time. The [receipt check](../../tools/ci/pr_comparison.py) uses the earlier attempt only when both successful records have the same job name, start and finish, and the execution finished before the later record was created. It counts that work once. A new execution requires its own receipt.
  The [local PR preflight](../../tools/docscheck/pr-preflight.sh) takes the [final PR description](../../CONTRIBUTING.md#submit-a-change) from a file, checks the working tree and whitespace, and fetches `main`. It passes the body to docscheck via `DOCSCHECK_PR_BODY` and the fetched commit via `-pr-tip-base`. The checker compares the tip and its review trailers against a temporary merge tree without changing the checkout.
  The [merged PR audit](../../.agents/skills/unic-pr-checks-audit/SKILL.md) reviews CI evidence independently of the full matrix.
  The repository docs check compares each reviewed page and its tracked paths between the PR branch tip and the merge preview. When `main` changes a tracked path, update the PR branch, review the page again, and wait for the new check before merging, even if the page text is unchanged. After a two-parent merge, the push check accepts the branch tip's verification only if the page and its tracked paths match the merged tree. See the [architecture verification procedure](README.md#verification).
- The [isolated macOS build](../../.github/workflows/macbook.yml) checks the guest account and network before building a temporary CLI on manual dispatch. The controller verifies the caller, event, revision, run, attempt and job before provisioning a disposable Apple silicon VM.
- The [release workflows](releases.md) and [Desktop benchmarks](desktop-benchmark.md) use the VM for selected ARM64 jobs, including packaging and update rollback in the [batch workflow](../../.github/workflows/batch-checks.yml) and memory checks in manual Full checks runs. iOS Simulator builds and tests use dedicated guests with `UNIC_MACBOOK_IOS=on`. Alpha IPA signing and TestFlight upload use separate guests with `UNIC_MACBOOK_IOS_SIGNING=on`. Only the signing job imports the distribution identity. Signing Desktop Alpha and its bundled programs on the MacBook requires a separate `UNIC_MACBOOK_SIGNING=on` opt-in and dedicated disposable guests. Set the repository variable `UNIC_MACBOOK=off` to send new jobs back to GitHub-hosted runners. Cancel already queued jobs separately. The manual diagnostic remains available.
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
| `tools/bench/` | Engine, Service, Desktop, Mobile and Sync measurements through `./bench`, including [Desktop sampling and Parallels orchestration](desktop-benchmark.md), [mobile startup, memory and interactions](mobile-benchmark.md) and [offline release size and press reports](mobile-benchmark.md#offline-press-export) |

## 规格与背景

- SDK boundaries include the [public Engine API](../contracts/engine-contract.md) and [extension types](../contracts/sdk-extension-contract.md).
- Host integration follows the [backend migration contract](../contracts/backend-migration-contract.md).
- See [pipeline and local history](pipeline.md), [device identity, trust and pairing](identity-and-trust.md) and [Windows and macOS resource benchmarks](desktop-benchmark.md).
- Application guides cover [Desktop](../../app/desktop/README.md), [macOS preview](../../app/mac/README.md), [Android](../../app/android/README.md) and [iOS](../../app/ios/README.md).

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
list and detail navigation below 760 DIP. See [online plugin marketplace](../contracts/desktop-devices-plugins-contract.md#online-plugin-marketplace).

The sidebar scroll body reserves space for its overlay scrollbar. Standard
navigation uses 30-DIP rows, 13-DIP `body-2` typography, 16-DIP icons and
8-DIP tag swatches. Section commands align with row counts. The More row
uses a trailing chevron. Built-in content tags default off in the sidebar.
Users can show them from the tag manager. Sidebar tag labels omit redundant
`#` prefixes.

See the [history toolbar and detail views](../contracts/desktop-history-contract.md#history-toolbar-and-detail-views)
for `desktopkit.ToolbarLayout`, search and filter tokens, zoom thresholds,
`GroupedList`, `GroupedGrid` and `SplitViewProps.Drawer`.
The history tag registry is shared by sidebar visibility, search candidates, list/detail badges and assignment. The management table preserves filtering, sorting and fixed-column behavior. Column growth remains bounded by the viewport and keeps a flexible trailing column where needed. Application modals/sheets use mygo focus scopes and source-bound surfaces; they are product compositions, not claims of the source-unavailable generic BoardUI Modal API.

Below 900 DIP (`desktopkit.SidebarOverlayWidth`) the sidebar collapses into an overlay drawer with layered depth enter/exit motion and gentle canvas recede matching the floating detail drawer (respecting `ReduceMotion`, with transparent light-dismiss and Escape handling). Below 760 DIP history list/detail share one pane. Device management opens as a full-window page. The approval queue entry scrolls with the roster. The sync channel status card stays in the sidebar footer. Selecting a row opens its details in a centered workspace up to 780 DIP wide. Below 760 DIP the roster and workspace share one pane. The pairing sheet handles invitations and pairing. Escape closes the active menu, sheet, dialog, or inline rename first. In single-pane mode Escape returns from the details to the roster. Otherwise Escape returns to history even when no control has focus. Compare the complete fingerprint before accepting a pending device. See [pairing cat traits](identity-and-trust.md#pairing-cat-traits). The animated sidebar viewport owns clipping while its inner body owns padding, so collapse does not leave a final padding jump.

Application scroll, list and grid factories share the indicator policy in `desktopkit/scroll_indicator.go`. Scrolling shows a 4-DIP indicator. Moving the pointer within 16 DIP of an overflowing edge reveals a 6-DIP thumb without wheel input. The full 12-DIP lane accepts presses. Pressing the thumb increases contrast without shifting or widening it. The indicator stays visible while the pointer is near the edge or the scrollbar is held. After 600 ms of inactivity away from the edge it fades out. Width and opacity transitions take 110 ms and respect reduced motion. Each scroll state has its own indicator. The History results pane owns the list or grid indicator and its idle timer. Updating a preview at the same scroll position preserves the fade deadline. History keeps the list or grid mounted during a scrollbar press and applies pending row updates after mygo presents the final drag position.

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
Selected single-image files use the same image frame and Quick Look as image records, with their filename and actual dimensions. File previews retain their stored kind, type filters and file-copy semantics. They follow the [history image preview limits](../contracts/desktop-history-contract.md#history-previews). Unsupported, corrupt, oversized and multi-file payloads retain the file list.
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
The main window and Quick Panel each own a [history session](../../app/desktop/internal/desktopapp/history/session.go) and a [search editor](../contracts/desktop-history-contract.md#search-reads). They share filter and browsing rules. Each session owns its queries, counts, selected ID, cursor window and recovery deadline. Both require every unquoted term and every selected tag in the same history item. Each [browser](../../app/desktop/internal/desktopui/internal/browse/view.go) projects its own results. The [main list](../../app/desktop/internal/desktopui/internal/history/live_history.go) and [panel](../../app/desktop/internal/desktopui/panel/live.go) apply selection separately.
The main window's Favorites scope and the Quick Panel's Favorites toggle both combine with the active search filters. See the [Desktop search contract](../contracts/history-search-contract.md#desktop).
In Desktop History, Send To sends the selected history item to a paired device and updates delivery status on the original item. See [Send from Desktop history](../contracts/desktop-history-contract.md#send-from-desktop-history).
The GUI, tray menu and global shortcut request the same independent real-data quick-panel process. Copy/delete call the existing service. OS paste follows the [quick-panel system contract](../contracts/desktop-quick-panel-contract.md) and requires separate native acceptance. Semantic classifiers, global tag rename/merge/deletion and standalone empty-tag creation, and richer device policies/status remain gaps.
The normal UI never falls back to fixture data or simulated effects.
See the [execution receipt](../exec/desktop-live-data.md) for nonvisual process acceptance and native limits.

In History list and grid views, an open item context menu suppresses the background cards' hover styling and quick actions. Closing the menu restores pointer-driven hover states.
The context menu for a single file or folder entry can reveal its saved location through [the desktop host's Quick Open action](../contracts/desktop-history-contract.md#file-ownership).
After a confirmed deletion of the selected result, the main History window selects the next remaining result in the same view. If the deleted result was last, it selects the previous result. The detail pane and keyboard navigation follow the new selection. An empty view clears the selection.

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
On macOS and Windows, the panel frame clock drives [preview transitions](../contracts/desktop-workspace-contract.md#main-window-decoration).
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

## Desktop acceptance

The canonical Desktop acceptance entry is `make desktop-e2e`. It runs the declarative catalogue under `app/desktop/e2e`, including native-window evidence, production-process contracts and all migrated software-view scenarios. Original Desktop test entries and standalone scripts are removed. CI uses the same command under Xvfb and retains its report. The running-window captures establish content rendering and app-scoped interaction; OS focus and cross-application paste remain separate. See the [Desktop E2E contract](../contracts/desktop-e2e-contract.md).

### Tag controls and colors

Desktop lists Text, Images, Files, Folders, Code, Links, Email addresses, Color, Version number, UUID, IPv4 address, File path, JSON, Tabular text, IPv6 address and Date as protected built-in tags, including in an empty library. The labels use the selected interface language. Search, history, assignment and cleanup use stable built-in tag IDs. Text and Links default to blue, Images to green, Files to orange and Code to purple. The other built-in tags default to gray. Text, Images and Files appear in the sidebar by default, including in an empty library. The tag manager saves sidebar visibility for built-in and custom tags. Migration fills unset visibility for tags present in the v1 layout or tag catalogue. Persisted color overrides apply to built-in and custom tags, including v1 migration colors. Built-in tags cannot be manually assigned, removed, renamed or merged in the manager. Custom tags retain their literal labels. The [pipeline](pipeline.md#built-in-content-tags) defines automatic classification and the no-backfill boundary.

The detail view uses BoardUI-backed application tag chips and an inline assignment composition. Add Tag or T opens the native editor. Suggestions put Create first for a new nonempty name, followed by unattached matching tags or frequent tags. Names are trimmed, limited to 64 Unicode scalars and matched without case for duplicate prevention. Built-in names/IDs cannot become new custom tags. Creation colors remain orange, blue, green, purple and gray. Clicking a swatch keeps editor focus. Arrows select, Return attaches, Tab/Shift+Tab cycle creation colors and Escape cancels. Changing focus or the selected record cancels the editor. Removing a custom chip detaches the tag from that record and keeps the registry.

The management modal uses a compact task Sheet with a separated controls bar (search, sort, inline creation bar with color picker) and a grouped list separating My Tags from protected System Types, with clickable inline color pickers, hover/selection quick actions, sidebar toggles and in-window context actions. Select one of five palette colors using the row swatch or context menu for a built-in or custom tag. Saved colors update the shared sidebar, search, list and detail registry. Chip background/ink use canonical BoardUI status/chip resources, with explicit caller-owned custom colors. Production supports filtering, sorting, Show Entries, sidebar visibility and color changes. Standalone empty-tag creation and global rename/merge/deletion remain preview operations until the service supports them; production hides/disables those actions. Sidebar visibility survives service refresh in the current Desktop session.

Tag color overrides are local desktop presentation settings in `desktop.tag_colors`, saved through the existing service configuration API and revision check. Keys are lowercase SHA-256 digests of tag IDs, so no raw tag names are added to configuration. Values accept the five palette names or `#rrggbb`; the map is limited to 4096 overrides. New tag creation saves the color configuration before revision-checked history assignment. These writes do not share a transaction: a failed history assignment can leave an unused color override, while the UI reports failure and reconciles authoritative history. Recoloring publishes no optimistic color before a successful save. Refresh and desktop reopen reload saved colors. Invalid configuration preserves the last valid settings; stale saves preserve concurrent settings and report failure. Overrides do not sync between devices. See the [execution receipt](../exec/tag-controls-v1-parity.md) for evidence and native acceptance limits.

Run `make desktop-e2e CASE=production-boundary` to build both desktop commands and verify production excludes demo dependencies. See the [module separation receipt](../exec/desktop-module-separation.md).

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

## Directory content

Desktop and CLI share the Engine-owned [directory content model](../contracts/directory-contract.md). Directory automatic sync defaults off. Desktop sends an existing history item to selected devices and shows progress, cancellation, and per-target delivery details in the History detail panel. See [Send from Desktop history](../contracts/desktop-history-contract.md#send-from-desktop-history). Directory references, snapshots, storage ownership and native acceptance limits are described in [pipeline](pipeline.md) and [desktop runtime](desktop-runtime.md).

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

The separate [Share diagnostic report](observability.md#harmonyos-support-reports)
action opens a bottom sheet over Diagnostics. The same sheet previews the
filtered snapshot, accepts confirmation and displays the returned report ID.

Settings → Diagnostics → Share diagnostic bundle calls the mobile binding's
`ExportDiagnosticArchive` on the native worker. The host supplies the installed
bundle ID, version, build and OS version. Only the ZIP URI goes to the system
share panel while the requesting page is active. The binding prunes expired
exports because the receiving app can still read after the panel closes.
Opening the panel does not confirm delivery. Demo never stages a file.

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

[HomeContent](../../app/android/src/main/java/HomeContent.kt) uses Material
[Fade Through](https://m3.material.io/styles/motion/transitions/transition-patterns)
between top-level destinations. The outgoing tab fades out before the new tab
fades in. The navigation bar stays mounted. When switching root tabs, the previous
body stays visible during loading only if the destination has no snapshot
and no error. A retained snapshot lets the transition start immediately. The outgoing
tab releases its preview subscriptions and stops dispatching actions. Each
outgoing card keeps its last displayed preview in the composition until the
card leaves the screen. The preview store can release the live result immediately.

During scrolling, the navigation pill reads its animated inset during measurement.
The tab content stays 48 dp high. The selection indicator reads its position
and width during drawing, so its movement does not resize the tab labels.
[Grid cards](../../app/android/src/main/java/HistoryCards.kt)
render the type and time in a separate header so a text preview can update
without recomposing unchanged labels. An empty body reserves space without
laying out a blank line. A single draw modifier paints the shared checkerboard
tile behind the thumbnail and both contrast gradients above it. The tile is
unnecessary when an opaque thumbnail covers the entire card.

[Page motion](../../app/android/src/main/java/PageMotion.kt) uses the horizontal
shared axis for search, details, the word picker and settings subpages. Back
reverses the direction. The underlying history and detail views stay mounted
while a full-screen overlay covers them.

[NavigationBar](../../app/android/src/main/java/NavigationBar.kt) uses the Material 3
`FloatingActionButtonMenu` for the clipboard tab. The menu handles item layout,
scrolling and animation. A local expressive motion scheme keeps the menu springs
independent of page transitions. The button switches between filled Material
icons halfway through its color and size animation.
Opening the menu leaves the page undimmed and the navigation bar interactive.
An outside tap dismisses the menu without activating a history item. Selecting
a tab dismisses the menu and handles the same gesture as navigation.
The app owns compact sizing and the send shortcut. When a send is tracked, the button reopens its panel.

The [word picker](../../app/android/src/main/java/WordPicker.kt) keeps the
detail page visible while it waits for the text preview and prepares word and
character tokens off the main thread. The transition starts with the result or
an error. The transparent loading surface blocks touches on the history and
navigation bar when selection starts from a card menu. Back cancels a pending
request. Reopening starts a fresh selection.

The [Storage page](../../app/android/src/main/java/StorageSettings.kt) shows
received files, the database, cache, the app and remaining data. The
[host](../../app/android/host/src/main/java/app/uniclipboard/engine/AndroidEngineRpc.kt)
adds app and data bytes for its own UID. Data already includes cache.
If Android cannot report these statistics, the page shows the binding’s
local data total and marks app size as unknown.

While the home activity is resumed, [HomeRoute](../../app/android/src/main/java/HomeRoute.kt)
samples main-thread `Choreographer` intervals at the display refresh rate.
[SmoothnessMonitor](../../app/android/src/main/java/SmoothnessMonitor.kt) belongs
to the settings controller and survives configuration changes. Developer options
shows a snapshot on entry and on explicit refresh. Passive settings updates keep
the snapshot stable. Reset clears all pages and the previous timestamp.

<a id="native-ios-application"></a>

## Mobile clients and in-process Engine

See the [native iOS application](../contracts/mobile-client-contract.md#native-ios-application), [mobile client contract](../contracts/mobile-client-contract.md) and [iOS extensions](../contracts/ios-extensions-contract.md) for UI, clipboard access and App Group ownership.

Both clients embed the Go Engine through `bindings/mobile`. The iOS host
links `UnicCore.xcframework` directly, scans pairing codes in Swift and
segments text with `NLTokenizer`. The Android module loads `libgojni.so`
from `unic-engine.aar`, uses Camera2 and ZXing Core for pairing and uses
`android.icu.text.BreakIterator` for text selection. The clients keep
fingerprint approval and setup decisions in the Engine.

Android first-run setup runs inside HomeRoute using the active Material color
scheme with Material 3 Expressive controls and motion. The pager drives AndroidX
path interpolation and text transforms in both directions. Setup delegates privacy
and pairing to the existing section controller and reads host permissions again
after returning from system UI. Completing the summary records a local flag.
An external share can enter the send flow without completing setup.
Developer settings can replay setup in the current session without clearing that
flag. The same secure Nearby window spans tab selection, startup and discovery.
Cross-network setup lists only requests awaiting approval. The Devices tab owns
the list of paired devices.

The iOS app and keyboard publish a bounded App Group snapshot. Long text
uses a separate file in the existing media cache. The keyboard loads and
checks that file on demand before insertion or word selection. See
[keyboard text limits](../contracts/ios-extensions-contract.md#keyboard-extension).
The iPhone and iPad detail views share [preview statistics](../contracts/mobile-client-contract.md#native-ios-application).

The iOS history view reserves a noninteractive placeholder for each confirmed
Photos selection while the host stages and commits the file. After commit,
the first history page matches the submission's history ID to a saved record.
The skeleton stays visible until the thumbnail loads or the decoder falls
back to the file details. Cancellation adds nothing, and a failed import
removes only its own placeholder.

### Android sync process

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
When Android suspends the Engine, the host retires the clipboard epoch and
discards pending reads from that monitor generation. When the user relies
on foreground capture alone, returning to the app still admits a new copy
made while away. When background sending was paused, a copy at
or before the resume time, or an initial snapshot without a timestamp, only
establishes the new baseline. A newer first copy can enter history immediately.
The host confirms sequence advances after Engine acknowledgement. If the
result is uncertain, it attempts one baseline with the same content without
resubmitting the change. If that baseline also fails, a subsequent active
receive retries it before requesting a ticket. Capture suppresses replay of
the unconfirmed copy by version or, if unavailable, fingerprint. A distinct
fresh copy can establish an empty baseline and then submit its change.
Automatic writes still require the live clipboard
version check. After three consecutive background failures the host requests
a separate clipboard alert. Shizuku poll errors and inaccessible image
sources count only for a current read. Receiving alone keeps the alert
active until recovery, suspension or both directions being disabled.
The Android host marks the screen non-interactive on screen-off. It checks
power and keyguard state again on screen-on and user-present. On Android 13
and later the receiver is exported for these three protected broadcasts
because SystemUI can send the unlock notification from a separate UID.
Android release builds use R8 to reduce the code mapped by the background
process.

The native Android project requires Android 10 (API 29) or newer. Its [pixel gate](../../app/android/README.md#android-pixel-gate) exercises Compose routes in both themes.

When Home stops outside a configuration change, the native UI drops its
2 MiB history preview cache, cancels pending loads and releases preview results
except full text in an open overlay. On reconnect it reloads missing results
for remaining observers. Cards observe their own result, and cache entries
are keyed by record, revision and presentation. The cache reserves 128 KiB
for text and file names and 1920 KiB for previews with bitmaps. Cards read
cached previews during their first composition without starting a worker.
The first grid subscriber takes a cached bitmap out of the image budget.
The last subscriber returns the loaded thumbnail to the cache. Deleting the
record, clearing the cache or ending the foreground session prevents a later
unsubscribe from restoring the invalidated thumbnail.
On a miss, workers check cancellation after export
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

### Host subscription and clipboard ownership

Android 和 iOS 主应用通过事件订阅使用与桌面服务相同的[空闲回收策略](headless.md)。
The memory check counts Go heap objects, idle space in active pages and unreleased idle pages. It excludes native UI.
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

### Native builds and verification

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

## 缺口

Native iOS device signing, hardware extensions, account sessions and peer
delivery have separate acceptance requirements. Simulator evidence alone
does not prove those release checks.

- The [Engine verification record](../exec/archive/0066/0066-engine-verification.md#working-tree-follow-up) tracks outstanding complexity, performance, and external acceptance evidence.
- The adopted demo supplies desktop composition and interaction. Native visual acceptance and the remaining live capabilities are recorded in the [execution receipt](../exec/desktop-live-data.md).
- Mobile physical-device synchronization, system credential prompts and Store rollout have separate acceptance gates. See the [mobile completion plan](../exec/0031-mobile-completion-plan.md) and [release architecture](../contracts/release-mobile-contract.md#mobile-candidates).
