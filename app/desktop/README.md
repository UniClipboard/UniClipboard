# Desktop application

`unic-desktop` launches the independent `unic-helper` executable on macOS, Linux and Windows. GUI, Quick Panel, Stack and Update use separate on-demand launcher processes. Helper owns global shortcuts, notifications, login registration, and the optional system tray. Helper draws Cue in a temporary native window and releases it on dismissal. A standalone Cue and Stack report their own PIDs to Audit Performance only while running. The Update role owns the independent update window. Desktop enables the native clipboard adapter in unicd on supported macOS, Windows and Linux sessions.
`unicd` runs separately and owns Engine, history, configuration, networking, and Desktop update checks.
The UI-free `unic` CLI and `unicd` live in [the service application](../service/README.md).
See [headless architecture](../../docs/architecture/headless.md) and the [local service contract](../../docs/contracts/local-service-contract.md).

```text
unic -----------+-- local socket -- unicd -- Engine / network / history
                                    +-- opt-in native clipboard adapter
unic-helper --role helper --- adapter IPC --+
     +-- shortcut / notifications
unic-desktop --role gui -------- local IPC -- unicd
unic-desktop --quick-panel / --role quick-panel --+
     +-- target checks / focus / paste through unicd, explicit-copy fallback on Linux
```

| Path | Responsibility |
|---|---|
| `build` | Build the launcher, private Helper and pairing receipt together |
| `cmd/unic-desktop` | Public launcher, GUI, Quick Panel, standalone Cue, Stack and Update roles |
| `cmd/unic-helper` | Private entry point for the installed resident process |
| `internal/helper` | Resident tray and native registration, delivery and role adapters |
| `internal/lifecycle` | Service ownership and supervision |
| `internal/setupflow`, `internal/setuphost`, `internal/setupui` | Setup decisions, platform operations and rendering respectively |
| `internal/desktopapp/{cue,stack,notifications,shortcuts,update}` | Role decisions and service operations without window dependencies |
| `internal/cue`, `internal/stackui`, `internal/desktopui/updatewindow` | Role renderers. Cue and Stack use separate native window subpackages |
| `internal/cuehelper` | Bounded native open effects for confirmed actions |
| `internal/cueview` | Geometry, translated labels and palette for native and standalone Cue |
| `internal/cuenative` | Helper's native Cue window, drawing, input and teardown |
| `internal/resident` | Native event loop, tray, hotkeys, notifications and receive sound |
| `internal/nativekey` | Platform key mapping for shortcut registration, opening-key capture and hold sampling |
| `internal/keycap` | Platform shortcut labels and keycap rendering |
| `internal/appupdates/installer` | Verify a selected download and ask for consent once per installation attempt |
| `internal/desktophost` | Shared role startup, activation payloads, clipboard adapters and resource reporting |
| `internal/display` | Desktop entry ID and live display backend detection for window decoration |
| `internal/desktopprocess` | Profile role locks, private activation IPC and OS peer executable verification |
| `internal/board` | Native clipboard access |
| `boardui` | Public native BoardUI controls and source-bound resources |
| `internal/desktopkit` | Application-only compositions using the shared BoardUI presentation |
| `internal/desktopui` | Main window composition, route changes, shared confirmations, host bindings and retained views |
| `internal/desktopui/panel` | Independent Quick Panel entry, keyboard handling, selection, merge controls and satellites |
| `internal/desktopui/internal/opening` | Per-opening command admission, feedback, write handling and deadlines |
| `internal/desktopui/internal/browse` | Search editing, result projections, tags, source labels and preview resources for one opening |
| `internal/desktopui/internal/wake` | Coalesced posts and one wake timer for one opening |
| `internal/desktopui/internal/frame` | Split-view layout and scoped view revisions |
| `internal/desktopui/internal/audit` | Audit presentation, local filters, timeline, performance charts and dialogs |
| `internal/desktopui/internal/devices` | Device roster and detail, pending reviews, sync channels, nearby discovery controls, invitation codes and fingerprints |
| `internal/desktopui/internal/history` | Main history sidebar, search controls, list and grid, detail drawer, tag assignment, delivery and action dialogs |
| `internal/desktopui/internal/plugins` | Marketplace, compatibility display, installed plugin selection, management dialogs, schema controls, built-in editors and shared icon lookup |
| `internal/desktopui/internal/settings` | Settings navigation, control drafts, permission views, backup review, About and Stack previews |
| `internal/desktopapp/window` | Per-opening work queue, event subscription, cancellation, results and workspace assembly |
| `internal/desktopapp/history` | Search requests, counts, paging, active row, preview scheduling, history edits and event recovery |
| `internal/desktopapp/panel` | Ordered multi-selection, merge submission and failure recovery |
| `internal/panelhost` | Panel session and controller assembly, native adapters, keyboard routing and placement |
| `internal/quickpanel` | Target session, focus checks and paste ordering |
| `internal/previewhost` | Optional native image decoding and private mapped files |
| `internal/desktopapp/settings` | Revision checks, pending edits and saved configuration |
| `internal/desktopapp/delivery` | History sends, retries, operation progress, receipts and Quick Panel queue confirmation |
| `internal/desktopapp/devices` | Peer snapshots, invitations, approval and channel changes |
| `internal/desktopapp/marketplace` | Catalog visits, update eligibility, installation and installed plugin inventory |
| `internal/desktopapp/plugins` | Form reads and saves, management sessions, enablement and pairing decisions |
| `internal/desktopapp/audit` | Visible trace queries, details, performance samples, retention, clear and export |
| `internal/desktopapp/{cloud,about}` | Accounts, relay usage, announcements and sponsor data |
| `internal/desktopapp/{commands,storage}` | CLI actions and storage operations. The host supplies installation and file dialogs |
| `internal/desktopapp/refresh` | Service event routing and scoped reads of configuration, tags, devices and plugins |
| `internal/desktopmodel` | Per-feature display values and action contracts shared by views and application sessions |
| `internal/desktopmodel/window` | Browser, Panel, Workspace and Desktop contracts |
| `internal/desktopmodel/history`, `internal/desktopmodel/plugins` | Filter edits and plugin form drafts with validation |
| `internal/i18n` | Embedded translation catalogue and lookup |
| `internal/desktopdemo` | Independent preview launcher and synthetic fixtures |

For a page change, edit its package under `internal/desktopui/internal`.
The [main window](internal/desktopui/view.go) switches workspaces for the
[activity rail](internal/desktopui/activity_rail.go),
[host requests](internal/desktopui/panel_navigation.go) and
[keyboard commands](internal/desktopui/keyboard_bindings.go).
Use [the panel entry](internal/desktopui/panel/process.go) for Quick Panel.
The [production boundary case](e2e/cases/production-boundary.txtar) checks
the installed programs and the dependencies of renderers and application
packages with the launcher tags and again with `bench_probe`.
Run `make desktop-e2e CASE=production-boundary` from the repository root.

Opening the application icon always shows GUI, including saved lightweight mode and a running unicd. In normal mode, closing GUI keeps tray integration and unicd running. In lightweight mode, closing GUI closes GUI, the Helper and Quick Panel. It releases shortcuts and keeps the same unicd generation with its clipboard adapter. Open the application icon to return to settings. Explicit application Quit closes all UI roles and stops only a still-owned service. An independently started or explicitly detached service remains running.
Pairing requires explicit mutual approval with verified fingerprints. See [identity and trust](../../docs/architecture/identity-and-trust.md).

## 开发

Run the development desktop from the repository root:

```sh
make run-desktop
```

The command rebuilds `unic`, `unicd`, `unic-desktop`, `unic-helper` and `unic-desktop.roles` in `dist/` and starts normal desktop mode.
Run it in a Windows desktop session to open the native Windows UI. Windows uses
`tools/dev/run-desktop.ps1` and uses a short socket path in the Windows temporary directory.
On macOS and Linux, `tools/dev/run-desktop.sh` uses a short socket path in `$TMPDIR`.
The command keeps development data in `.cache/desktop-dev` and ignores inherited `UNIC_SOCK`.
It streams daemon, helper, GUI, Quick Panel and structured event logs into the terminal.
It also prints the environment settings needed to use `unic` from a second shell.
Ctrl-C stops the session: GUI, Quick Panel, tray and the unicd generation the tray owns; an
independently started `unicd` keeps running.
The development profile persists across runs and stays separate from the default profile.
Run the command again after changing code.

### Native layout demo

Run `make run-desktop-demo` from the repository root to open the device map
with five paired devices and one external channel. Use `DEVICES=10` or
`DEVICES=20` to preview a larger map. Closing the window ends the demo.

To build a standalone demo executable, run `go build -o .build/unic-desktop-demo ./app/desktop/cmd/unic-desktop-demo`.
The demo uses the same BoardUI content presentation on every OS. There is no platform-skin selector.
Use `--theme light|dark|system` to select a color mode.
Use `--page history|devices|audit|plugins|settings|quick-panel` to choose the initial page.
Use `--page cue|receive-cue|stack|stack-cursor` to open an isolated floating-window preview with synthetic data.
The demo runs an in-process local API handler. It keeps all changes in memory and supports `--seed <file>` for synthetic history, devices, and Quick Panel entries. See the [Desktop workspace demo](../../docs/architecture/desktop-runtime.md#desktop-workspace-demo).
The normal `unic-desktop` entry uses the same history, device sheet and settings composition with real service data. Fresh profiles show first-install setup and optional offline v1 migration. Completed setup and established v2 profiles open history directly. Settings > Storage > Migrate from v1 permits later import. See [startup and migration behavior](../../docs/architecture/overview.md#live-desktop-composition).
See the [live-data execution receipt](../../docs/exec/desktop-live-data.md) for supported operations, remaining gaps and nonvisual process acceptance.
See [UI-DEMO.md](UI-DEMO.md) for the reference commit, scope, and repeatable acceptance steps.

```sh
go run ./app/desktop/build -out .
go build -o unic ./app/service/cmd/unic
go build -o unicd ./app/service/cmd/unicd
go test -race ./...
UNIC_HOME=/tmp/unicA ./unicd        # 用 UNIC_HOME 在同一台机器上跑第二个节点
```

国内网络下载依赖慢时:`GOPROXY=https://goproxy.cn,direct go mod download`。

The interface uses one native BoardUI presentation. Color mode can follow the system or select light/dark. Native title bars, caption actions, keyboard modifiers, tray menus and clipboard integration remain host-owned. See the [presentation architecture](../../docs/architecture/overview.md#native-boardui-presentation) and [component contract](../../docs/contracts/boardui-native-contract.md).

GUI software-view scenarios export BoardUI light/dark checkpoints, including keyboard focus, empty history and narrow windows. These are not native-platform acceptance:

```sh
make desktop-e2e CASE=gui-navigation
make desktop-e2e CASE=gui-approval-reconnect
make desktop-e2e CASE=gui-empty-layout
```

### 代码检查

使用 [golangci-lint](https://golangci-lint.run/docs/welcome/install/local/)，版本固定在 `.golangci-lint-version`（本地与 CI 保持一致）：

```sh
curl -sSfL https://golangci-lint.run/install.sh | sh -s -- -b ./bin "$(cat .golangci-lint-version)"
./bin/golangci-lint run ./...
./bin/golangci-lint fmt --diff             # 检查格式，非零退出表示需要格式化
./bin/golangci-lint fmt                    # 自动整理 gofmt / imports
```

`.golangci.yml` enables error handling, vet, static analysis, unused-code, spelling, and lint-directive checks. PR checks run lint and formatting checks, parallel Go race tests, and the applicable Desktop design specification matrix. The Go version comes from `go.mod`, and these jobs use Ubuntu runners. Desktop product builds and package acceptance run in dedicated workflows. See the [PR check trigger boundaries](../../docs/architecture/releases.md#pr-check-trigger-boundaries).

## 第一阶段范围外

The live Desktop binding provides service-backed full-text search in the main history window and Quick Panel. Device pairing requires explicit approval. One-shot directory transfer follows the [directory contract](../../docs/contracts/directory-contract.md), and automatic directory sync defaults off.


## 从本机 Unic v1 迁移

构建两个入口（迁移是 `unic migrate` 子命令，没有独立程序）：

```sh
go build -o .build/unic ./app/service/cmd/unic
go build -o .build/unicd ./app/service/cmd/unicd
```

退出 v1 应用，并停止使用目标目录的 `unicd`。先预检，再迁移：

```sh
.build/unic migrate --dry-run --json
.build/unic migrate --json
```

默认读取本机旧桌面数据目录，写入 `$UNIC_HOME` 或当前版本的默认 `unic` 目录。可用 `--source DIR --target DIR` 指定目录；新目录与已有历史目录均支持。目标被占用会失败，不会停止其他进程。完整迁移和预检就绪退出码为 0，部分迁移为 3，失败或取消为 1。`--json` 每行输出一条阶段进度或最终报告。

先尝试旧系统凭据；macOS 的钥匙串授权需用户手动允许。读不到时，在交互终端无回显输入旧明文口令。宿主可使用 `--passphrase-stdin` 通过标准输入传递口令；不要将口令放进命令行或环境变量。命名 profile 可用 `--service UniClipboard-PROFILE` 指定旧 service。

成功项逐条持久化，中断后用相同命令续跑。工具会复制文件内容、保留标签与旧时间，并在关闭和重开目标后校验内容摘要。文件夹保存为 ZIP；原文件已丢失、密文损坏或超出资源限制时明确报告 `partial`，不会宣称全部完成。已迁移条目不会因重跑而重复；已主动删除的目标条目不会被复活。

迁移后启动 `.build/unicd`，打开 `.build/unic-desktop`，默认「历史」页可浏览迁移记录、按标签筛选和使用内容。此处指 Go 桌面应用；`app/mac` 的独立 SwiftUI 客户端未接入本次功能。

`unic` 随常规发布流程构建，迁移不另行打包。跨平台编译不等同于全部平台的钥匙串运行验收。格式范围、幂等、容量策略和验收记录见[迁移设计](../../docs/decisions/proposed/0011-v1-history-migration.md)和[执行记录](../../docs/exec/0011-v1-history-migration.md)。

配对审批必须显式提供另一台设备上显示的完整指纹：`unic device approve <id> '<fingerprint>'`。HTTP `POST /v1/pending/{id}/approve` 必须带 `fingerprint`、`revision` 与 `bindings:[{id,revision}]`（修订来自 `/v1/pending`）；设备或待批准关联变化时整个审批失败，刷新后重新核对。普通 `/v1/status` 不含票据；`unic device addr` 与 GUI「生成票据」显式调用 `POST /v1/pairing-ticket`，返回的秘密票据 5 分钟有效且仅用一次。详见[身份与信任](../../docs/architecture/identity-and-trust.md)。

## Built-in plugin settings

Open **Plugins** from the activity rail and select **Tailcat sync** under **Built-in plugins** to configure content policies and the automatic file threshold. Files and folders share the same backend permission. Policies apply immediately and remain subject to global Sync settings.

Content classification exposes enablement and a processor failure policy. Quit and reopen Desktop to apply these settings. The pending-restart notice remains visible until the startup settings match. Existing history remains unchanged. See [Desktop configuration](../../docs/contracts/desktop-devices-plugins-contract.md#built-in-plugin-management).

Open **Plugins** from the activity rail, select **Content classification** under **Built-in plugins**, and select **Add rule**. Enter a Go regular expression and the tag to apply. Enter a new tag name, an existing custom tag name, or a built-in tag ID such as `builtin:code`. Save the rule and restart the service. When several rules match, each rule contributes its tag. Each device applies its own rules to its local history. See the [TOML equivalent](../../docs/contracts/plugin-contract.md#built-in-content-classification).

Under Default regular expression rules, use the individual switches for Color, Version number, UUID, IPv4 address and File path. These rules start enabled. Each matches the entire text after trimming surrounding whitespace. Restart the service to apply switch changes.

For Lua rules, copy the [Lua tagging example](../../plugins/examples/lua/emailtag) into `$UNIC_HOME/plugins/lua/<plugin-id>/` as `spec.toml` and `main.lua`. Give the manifest and script the same unique plugin ID. Change the script's `process` function to check `ctx.item` and call `ctx:add_tag("your-label")` when it matches. Add the ID to the `[plugins]` section's `lua` list in `config.toml` and restart the service. Subsequent script edits take effect through the local Lua watcher. See the [Lua processor interface](../../docs/contracts/plugin-contract.md#4-处理上下文).

## CLI sync and file settings

Read the saved settings, change one TOML value, or apply a complete file:

```sh
unic config --json
unic config set sync.automatic false
unic config set sync.on_restore true
unic config set sync.files true
unic config set sync.cross_network_file_max_bytes '"100MiB"'
unic config set storage.max_bytes '"4GiB"'
unic config set history.auto_cleanup true
unic config set history.retention_days 180
unic config set history.max_items 0
unic config set history.excluded_tags '["keep", "work"]'
unic config apply /absolute/path/config.toml
unic history use @1 --request-id restore-001 --json
unic dev cache --json
```

Saving `config.toml` also reloads valid settings. Invalid edits keep the last valid values.
In **Settings > Storage & Backup**, choose an existing folder for received files
or select **Use Default Folder**. Restart the sync service to apply the change.
Use `unic config set storage.inbox '"/absolute/path/received"'` to save the directory.
Use `unic config set storage.inbox '""'` to use your system Downloads directory after restart.

The app storage limit covers application-managed content and caches.
Files in the receive directory are user-managed. History deletion, lease release, expiry, and restart preserve these files.
See [desktop runtime](../../docs/architecture/desktop-runtime.md) for limits, save conflicts, and file ownership.

Custom receive directories and file creation belong to the desktop host.
Engine receives a file stream callback and persists an opaque host reference.
The desktop host keeps the existing private cache available for application-managed files and cleanup.

Unified automatic cleanup removes eligible history and its managed files together.
The Settings tab offers age, count, excluded tags, and the app storage limit.
A matching excluded tag preserves both history and managed files. Received files remain user-managed.
See [desktop runtime](../../docs/architecture/desktop-runtime.md).

## Independent desktop program

Build `go build -o dist/unic-desktop ./app/desktop/cmd/unic-desktop`.
Run `unic-desktop` to start or contact the persistent tray. The launcher reads the saved startup mode. The tray borrows an existing standalone profile service, or starts an owned service when absent. Use `unic-desktop-demo` for the existing isolated UI fixture.
GUI close releases that process. Left-clicking the tray icon or choosing Open from the tray menu creates or activates the GUI. Explicit application Quit stops tray integration, both UI roles and only the tray-owned service.
See [headless architecture](../../docs/architecture/headless.md).

## Startup and runtime modes

Manual application launch always opens GUI. Normal GUI close keeps tray and unicd; lightweight GUI close leaves only unicd. Explicit `--background` omits GUI after completed setup: normal keeps tray integration; lightweight starts only unicd. Explicit `--quick-panel` opens or focuses the profile's Quick Panel against an already running non-temporary `unicd` without starting `unicd`, `tray` or `gui` (after read-only setup/migration admission). Fresh or pending setup opens GUI before runtime admission. The Quick Panel runs in its own OS process without retaining native windows between requests (each activation creates the windows it needs and closing destroys them while preserving native clipboard selection and held file leases until replaced), and remains usable alongside or without a tray over a standalone `unicd`.

```toml
[desktop]
mode = "normal" # "normal" or "lightweight"
launch_at_login = false
start_in_background = false
```

Settings edits these values through the shared configuration API. The saved mode controls the next GUI close. `start_in_background` controls only normal login startup; a manual application launch always opens GUI. Explicit `--background` selects background startup; optional `--mode normal|lightweight` selects its startup policy without changing the saved mode. Running `unicd` alone supplies only the service.

One live role lock exists per canonical profile. Private Unix sockets or current-user Windows named pipes carry activation requests. The transport verifies the peer executable and binds the request to the profile and binary build. GUI and quick-panel processes never register a second shortcut or adapter. The service keeps the only Engine and history database.

The tray borrows a same-profile standalone service without restarting it. Explicit application Quit never stops that independent service. With no service, the tray starts a sibling `unicd --desktop-owned` and retains its lifetime pipe. Tray exit closes the pipe. A live desktop owner or CLI-temporary service blocks acquisition without being replaced. GUI or panel crashes leave tray integration running; a later request recreates the missing role. Tray recovery after a crash follows the [process design](../../docs/exec/desktop-process-design.md).

The installed Helper runs without MyGo or BoardUI. On macOS it uses the app bundle's login service. On Windows and Linux the verified public launcher applies the login preference. The stable product identity remains shared across internal roles. Actual OS status and failures stay separate from saved intent. An external system disable remains effective until an explicit retry or intent change. macOS requires an application bundle. Custom user profile/socket overrides remain unsupported for login registration; internal propagation of the default profile does not count as a user override. A change made without a tray waits for its next session.

Repeatable process acceptance uses the canonical entry:

```sh
make desktop-e2e CASE=desktop-processes
make desktop-e2e CASE=startup-lifecycle
```

The first case covers the current independent roles. The second retains the service-lifecycle primitive regression through a nonvisual owner fixture. The manifest records source and executable SHA-256 values, process checks and cleanup. Neither case proves native tray clicks, login execution, focus restoration or receiving-application paste. See the [startup receipt](../../docs/exec/desktop-startup-lifecycle.md).

## Desktop end-to-end acceptance

```sh
make desktop-e2e
```

This is the canonical entry for Desktop acceptance. It owns the environment, source snapshot, binaries, isolated profiles and result paths. The command prints one HTML report containing case results, assertions, native-window screenshots and continuous recordings. Use `make desktop-e2e-list` to list cases or `make desktop-e2e CASE=history-search-copy` to select one.

See the [test guide](e2e/README.md) for requirements, evidence boundaries and adding a case. The [generated catalogue](e2e/CASES.md) lists what actually runs. Native-window content evidence does not establish system clipboard, OS focus or cross-application paste.

## Search

The main window and Quick Panel search all persisted history through the service.
Text, HTML fallback, file basenames, extensions, tags, source and calendar filters use the [Engine search contract](../../docs/contracts/history-search-contract.md).
Both windows use the history editor in `internal/desktopui/internal/browse/editor.go`. Each window keeps its own input, filters, selection and read generation. `Hi 你好` finds both terms in one item in either order. `"Hi 你好"` requires a contiguous phrase. `Hi and 你好` also requires the literal substring `and`. Both windows require every selected tag.
Each main window and Quick Panel opening owns an independent `internal/desktopapp/history` session. Quick Panel can display its first page before settings and devices arrive. The main window waits for those reads. The `search-contract` case also runs both roles without a window and replays the accepted pages through a software list without a service client.
Open Quick Panel from Settings or the history menu. Its Copy/Delete actions use the service. OS paste and global activation preferences remain separate.

Run `make desktop-e2e CASE=search-contract` to check both editors against the same service. The `history-search-copy` and `standalone-quick-panel-native` cases verify visible results in native windows. See the [test guide](e2e/README.md).

The process case uses a private service. The two native cases use an isolated clipboard. The [original acceptance record](../../docs/exec/desktop-search-implementation.md) covers the earlier implementation.

### Quick-panel system commands

The tray registers Command+Ctrl+V on macOS and Ctrl+Alt+V on Windows/Linux by default. In normal mode the shortcut works with the main window closed. In lightweight mode, closing the main window stops the tray and releases its shortcuts. Reopen the app to restore them. Settings > Shortcuts reports conflicts and offers retry.

In Settings > Quick Panel > Opening methods, click one or more preset combinations to enable them. Click a selected combination again to disable it. Choose **Custom** to record one or two combinations in sequence. Holds and double taps can coexist with these shortcuts. The same page lets you assign separate shortcuts to open favorites or, on Windows, keep focus in the original window.

Choose **Add hold** to keep your current combinations and add a single-key hold. Quick Panel suggests holding Ctrl or Cmd on macOS, or Ctrl or Alt on Windows and X11, for 0.5 seconds. You can enter a different duration in seconds, for example `0.75`. Choose **Confirm** to save. Click a saved hold to edit or remove it. For other global actions, use **+** in Settings > Shortcuts and choose **Hold**.

To toggle Quick Panel by holding Alt (Option on macOS) for half a second, you can also add this binding to `config.toml`.

```toml
[desktop.shortcuts]
"global.toggleQuickPanel" = ["hold:alt:500ms"]
```

The list replaces the preset. To keep the preset, include its key combination in the same list. Use a single key and a duration for each hold, for example `hold:f8:750ms`. Helper fires once per press and leaves the key available to other applications. On macOS and Windows, a detected combination such as Command-Tab or Alt+Tab cancels a Quick Panel hold until you release the held key. On X11, other keys leave the timer running. Holds work on Windows, macOS with Accessibility permission, and native X11. Wayland does not expose the required key state.

After a brief delay, a small ring beside the pointer fills clockwise until the configured hold time expires. Release the key early to cancel. The ring lets clicks pass through and leaves the current application focused. If the desktop cannot display the ring, the hold still works.

On Windows, select Win+V in Settings > Quick Panel > Opening methods to use the Windows clipboard shortcut for Quick Panel while the tray runs. Deselect Win+V or stop the tray to return the shortcut to Windows.

Open the panel from another application to capture its target. Enter applies history and sends paste to that target. Shift+Enter applies the stored plain-text representation before pasting. Command/Ctrl+Enter sends paste and reopens the panel. Command/Ctrl+C copies without input injection. macOS requires Accessibility permission. On Linux Wayland, automatic paste uses compositor-managed focus return with `zwp_virtual_keyboard_v1` (Niri/Hyprland/Sway) or the user-consented `org.freedesktop.portal.RemoteDesktop` portal (GNOME/KDE, storing a persistent `restore_token` in the profile), and falls back cleanly to Copy when neither is available or consent is declined.

The [system contract](../../docs/contracts/desktop-quick-panel-contract.md) defines cancellation, clipboard ownership and platform limits. The [execution receipt](../../docs/exec/desktop-quick-panel-system.md) distinguishes process evidence from native acceptance.

## Interface languages

Open Settings > General > Interface language to select Simplified Chinese, English, Japanese, Brazilian Portuguese, Russian or German. The selection saves to `desktop.language` and applies without restarting. When `desktop.language` is unset, the desktop follows the OS preferred languages (falling back to English when none match). The demo keeps language changes in memory. Clipboard content, device names, filenames and user tags remain unchanged.

```toml
[desktop]
language = "pt-BR"
```

Use `make desktop-e2e CASE=i18n` for the repeatable software-view language matrix. See [desktop languages](../../docs/architecture/overview.md#desktop-languages) and the [acceptance receipt](../../docs/exec/desktop-i18n.md).

Built-in tags use the selected interface language. The default `builtin.classify` processor annotates new captured, received and Action content. Links also carry the Text tag. Existing history is not backfilled. Built-in tags cannot be renamed, merged or deleted in Desktop. The inline ComboField lists unattached custom tags and offers a five-color creation row. Custom chip removal detaches the tag from that entry. Colors persist through the existing desktop configuration API. Sidebar visibility is retained during refresh within the current session. See [classification](../../docs/architecture/pipeline.md#built-in-content-tags) and [tag controls](../../docs/architecture/overview.md#tag-controls-and-colors).

## Tray icon style

Open Settings > Appearance > Tray icon to choose from ten pixel-cat styles (`cat` by default, plus `amber-tabby`, `tuxedo-one-bit`, `pastel-calico`, `voxel-siamese`, `mint-lcd`, `violet-arcade`, `moon-dither`, `tin-robot`, and `golden-shaded`) in a visual grid. Selection saves to `desktop.tray_icon` and applies immediately. The CLI equivalent is `unic config set desktop.tray_icon '"cat"'` (or any supported style name, including legacy `"glyph"`). Direct TOML edits also apply while Desktop runs. Invalid values retain the previous valid configuration. The tray is available while a lightweight GUI session is open. Closing the GUI leaves only unicd. See [Desktop configuration](../../docs/contracts/desktop-workspace-contract.md#application-and-tray-icons).

### Independent BoardUI native demo

The separate `boardui-demo` entry exercises reusable native controls with synthetic form data. Production Desktop consumes the same public BoardUI controls through application-only composition. This independent demo does not connect to the service. See the [presentation architecture](../../docs/architecture/overview.md#native-boardui-presentation) and [component contract](../../docs/contracts/boardui-native-contract.md).
