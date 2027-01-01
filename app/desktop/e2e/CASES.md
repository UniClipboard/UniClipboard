# Desktop E2E cases

Generated from `cases/*.txtar`. Run `make desktop-e2e`; select with `CASE=<id>` (disposable-guest cases also require explicit `GUEST=<VM UUID>`).
Open any linked `cases/<id>.txtar` file for full steps, expected/forbidden assertions, and script.

| Case | Mode | Env | Purpose |
|---|---|---|---|
| [audit-management](cases/audit-management.txtar) | process | isolated | Verify Audit Log export, retention, clear confirmation, and receipt persistence through a real service. |
| [audit-perf-clock-rollback](cases/audit-perf-clock-rollback.txtar) | process | isolated | Verify monotonic performance lifetimes when an isolated unic_e2e service simulates a 60-second wall-clock rollback without changing the host clock. |
| [audit-perf-cue-background](cases/audit-perf-cue-background.txtar) | process | isolated | Verify CPU and memory attribution with real service and Desktop role processes while no native window is open. |
| [audit-perf-persistence](cases/audit-perf-persistence.txtar) | process | isolated | Verify raw performance history and GUI-free sessions persist in the shared audit store. |
| [audit-perf-pulses-fifo](cases/audit-perf-pulses-fifo.txtar) | process | isolated | Verify Cue and Stack lifecycle event positions, idle zeros, and the 1,024-point Engine FIFO through real unicd local Audit responses. |
| [audit-perf-shared-cap](cases/audit-perf-shared-cap.txtar) | process | isolated | Exercise the production audit Recorder's segmented SQLite capacity with both lifecycle traces and raw performance samples. |
| [audit-perf-view](cases/audit-perf-view.txtar) | view | isolated | Verify the production performance page renders live and persisted performance history without a native window. |
| [boardui-composition](cases/boardui-composition.txtar) | view | isolated | Retain the existing complete input, control, navigation, layout and overlay interaction coverage in one BoardUI design system and both color schemes. |
| [boardui-menus](cases/boardui-menus.txtar) | view | isolated | Retain filter/action menu cancellation, visible choices and selected-value dispatch using real in-window BoardUI popups. |
| [boardui-palette](cases/boardui-palette.txtar) | view | isolated | Verify brand-only and complete light/dark palettes drive real controls without source-blue primary states or lost caller state. |
| [boardui-production-migration](cases/boardui-production-migration.txtar) | view | isolated | Verify complete production history/settings/return and quick-panel compositions use source-bound BoardUI resources with no legacy UI Kit dependency or appearance branch. |
| [boardui-settings](cases/boardui-settings.txtar) | view | isolated | Exercise the independent BoardUI Go package through a complete settings form with real input, selection and dialog scopes. |
| [boardui-states](cases/boardui-states.txtar) | view | isolated | Exercise fixed-source BoardUI component variants and narrow reduced-motion behavior through the public native API. |
| [boardui-surfaces](cases/boardui-surfaces.txtar) | view | isolated | Retain full-view hover feedback, pointer-exit reset, visible actions and send-popup cancellation in the unified BoardUI design system. |
| [boardui-theme](cases/boardui-theme.txtar) | view | isolated | Resolve custom light/dark tokens through public controls, application composition and native mygo defaults. |
| [builtin-plugin-policy](cases/builtin-plugin-policy.txtar) | native | isolated | Save Tailcat content policies and verify the global cross-network file limit. |
| [builtin-plugin-processors](cases/builtin-plugin-processors.txtar) | native | isolated | Verify classification settings and the removal of the text tools listing. |
| [cli-install](cases/cli-install.txtar) | process | isolated | Verify that Desktop can expose the bundled commands without replacing a separate CLI installation. |
| [data-binding](cases/data-binding.txtar) | process | isolated | History, tags, tag color persistence, restore, pairing, resend and reconnect through real services. |
| [desktop-diagnostic-export](cases/desktop-diagnostic-export.txtar) | process | isolated | Verify the production Desktop export action with retained logs and a pending CLI migration. |
| [desktop-lightweight-close](cases/desktop-lightweight-close.txtar) | process | isolated | Verify the updated lightweight user intent through real role and service processes. |
| [desktop-lightweight-invalid-config-close](cases/desktop-lightweight-invalid-config-close.txtar) | process | isolated | Verify that a bad TOML edit cannot strand tray or panel after a lightweight GUI closes. |
| [desktop-native-processes](cases/desktop-native-processes.txtar) | native | isolated | Verify independent native roles and Helper-owned Cue suppression with an isolated directory clipboard. |
| [desktop-owned-service](cases/desktop-owned-service.txtar) | process | isolated | Verify owned service recovery, GUI-only restart and full restart in a private Desktop installation. |
| [desktop-processes](cases/desktop-processes.txtar) | process | isolated | Verify independent Desktop role lifetimes, refusal of a CLI temporary service and Quick Panel hold progress through the running Helper. |
| [diagnostic-reports](cases/diagnostic-reports.txtar) | view | isolated | Share an approved, filtered snapshot and recover its receipt after an uncertain upload. |
| [event-wakeup](cases/event-wakeup.txtar) | process | isolated | Exercise actual service events, content completions and recovery through stopped production renderers. |
| [external-sync-workflow](cases/external-sync-workflow.txtar) | native | isolated | Configure a runtime instance and pair through an external Go backend with Tailcat disabled. |
| [first-install-setup](cases/first-install-setup.txtar) | process | isolated | Verify shared CLI and Desktop setup and migration through production binaries, Engine, SQLite and a service process. |
| [gui-approval-reconnect](cases/gui-approval-reconnect.txtar) | view | isolated | Legacy GUI fingerprint approval and recovery after service disconnection. |
| [gui-empty-layout](cases/gui-empty-layout.txtar) | view | isolated | Legacy GUI empty-history layout and narrow-window bounds. |
| [gui-navigation](cases/gui-navigation.txtar) | view | isolated | Legacy GUI navigation, pairing input and destructive-confirmation barriers. |
| [history-delete-selection](cases/history-delete-selection.txtar) | view | isolated | Keep History range selection, deletion targets and subsequent keyboard navigation aligned in the list and grid. |
| [history-delivery-status](cases/history-delivery-status.txtar) | process | isolated | Exercise Desktop delivery disclosure and LAN Direct failure presentation with deterministic local API data. |
| [history-favorites](cases/history-favorites.txtar) | native | isolated | Verify persistent favorites, chronological history and the hidden reserved tag using production history. |
| [history-link-preview](cases/history-link-preview.txtar) | process | isolated | Verify that Desktop renders link previews from production history and refreshes them after asynchronous enrichment. |
| [history-scrollbar-drag](cases/history-scrollbar-drag.txtar) | native | isolated | Grab the thumb from the edge of its lane without wheel input and drag across captures. |
| [history-search-copy](cases/history-search-copy.txtar) | native | isolated | Connect visible user actions to production history and clipboard application. |
| [history-smart-previews](cases/history-smart-previews.txtar) | process | isolated | Verify local verification code, color, JSON and QR code enrichment through production history. |
| [i18n](cases/i18n.txtar) | view | isolated | Exercise six language catalogues through the shared desktop composition. |
| [idle-event-wakeup](cases/idle-event-wakeup.txtar) | native | isolated | Verify native service event and content completion delivery. |
| [image-previews](cases/image-previews.txtar) | process | isolated | Exercise the shared image format policy, thumbnail ownership, original bytes, EXIF orientation, shown-pixel lifecycle and serial image reads through real service content reads. |
| [incremental-browsing](cases/incremental-browsing.txtar) | process | isolated | Multi-page production browsing, idle request timeline, coalescing, selection and cancellation. |
| [interaction-motion](cases/interaction-motion.txtar) | view | isolated | Favorite press at 0.96 scale, release during acknowledgement, cancellation, selection reversal, in-window popups and Reduce Motion. |
| [nearby-pairing](cases/nearby-pairing.txtar) | process | local-lan | Pair two fresh local services through the real Desktop sheets in both directions. |
| [pairing-inline-approval](cases/pairing-inline-approval.txtar) | native | isolated | Approve an incoming device from the invitation page of the real Desktop. |
| [peer-device-info](cases/peer-device-info.txtar) | view | isolated | Verify device information, pairing cat coats, live peer updates, isolated demo fixtures, and settings panel scrolling in software-rendered views. |
| [plugin-management-admission](cases/plugin-management-admission.txtar) | process | isolated | Exercise the production Engine through two isolated instances. |
| [plugin-management](cases/plugin-management.txtar) | native | isolated | Check instance availability, stale clicks and saved state across restart in native plugin settings. |
| [plugin-workspace](cases/plugin-workspace.txtar) | view | isolated | Show skipped platform releases at minimum window size and refresh an instance's settings after replacing its implementation. |
| [production-boundary](cases/production-boundary.txtar) | process | isolated | Build independent launcher, resident Helper and demo commands and verify their dependency and embedded catalogue boundaries, including a MyGo-free Helper. |
| [quick-panel-contract](cases/quick-panel-contract.txtar) | process | isolated | Double-click preferences, target sessions, clipboard application, cancellation and paste-request ordering with OS fixtures. |
| [quick-panel-screenshots](cases/quick-panel-screenshots.txtar) | view | isolated | Quick-panel history, action menu and image-grid compositions in both themes. |
| [quick-panel](cases/quick-panel.txtar) | view | isolated | Quick-panel keyboard, double-click actions, search, previews, scrolling and simulated effects. |
| [resource-telemetry](cases/resource-telemetry.txtar) | process | isolated | Verify unicd and Desktop tray, gui and quick_panel processes emit bounded resource metrics to the single unicd OTLP exporter and stop IPC when disabled. |
| [search-badge-delete](cases/search-badge-delete.txtar) | view | isolated | Whole-condition deletion and usable query width with multiple search badges. |
| [search-contract](cases/search-contract.txtar) | process | isolated | Main and Quick Panel editor queries, literal matching, paging, counts, candidates, repair, cancellation, viewport detail prefetch and persistent favorites. |
| [search-disclosure-reduced-motion](cases/search-disclosure-reduced-motion.txtar) | view | isolated | Toolbar search disclosure with Reduce Motion enabled. |
| [search-disclosure](cases/search-disclosure.txtar) | view | isolated | Verify toolbar search focus, filtering and keyboard dismissal. |
| [send-device-menu](cases/send-device-menu.txtar) | view | isolated | Send-menu device projection, disabled targets and selected-device dispatch. |
| [settings-appearance](cases/settings-appearance.txtar) | process | isolated | Verify appearance defaults, saves, rejection, external edits and service restart without a renderer. |
| [settings-backup](cases/settings-backup.txtar) | process | isolated | Verify portable allowlisting, strict preflight, preview confirmation, revision conflicts and restart persistence. |
| [settings-cloud-relay](cases/settings-cloud-relay.txtar) | view | isolated | Verify official credential origin binding, static fallback isolation, and the host relay mode used by the Desktop quota display. |
| [settings-diagnostics](cases/settings-diagnostics.txtar) | process | isolated | Verify persistent logging, bounded overrides, telemetry controls and safe diagnostic export through production processes. |
| [settings-download-proxy](cases/settings-download-proxy.txtar) | view | isolated | Verify that the network proxy applies only to this profile and can be changed without restarting. |
| [settings-external-api](cases/settings-external-api.txtar) | view | isolated | Verify the independent settings page, opt-in listener and read and write permission controls. |
| [settings-notification-refresh](cases/settings-notification-refresh.txtar) | view | isolated | Verify the production notification settings layout while permission reads and host actions are pending and after they complete. |
| [settings-shortcut-editor](cases/settings-shortcut-editor.txtar) | view | isolated | Edit a single-key hold alongside a regular shortcut and check the Wayland Floating Stack fallback. |
| [settings-shortcuts](cases/settings-shortcuts.txtar) | process | isolated | Verify shortcut persistence, global key holds, platform-specific key names and permission guidance against a private service. |
| [settings-storage](cases/settings-storage.txtar) | process | isolated | Change the receive folder, read the real service cache ledger, and clear all history pages through the production service. |
| [settings-visual-evidence](cases/settings-visual-evidence.txtar) | native | isolated | Capture the actual settings composition for diagnostics, storage, appearance, Quick Panel double-click actions, permission guidance and portable backup. |
| [setup-later-migration](cases/setup-later-migration.txtar) | native | isolated | Resume a later migration after cancelling and reopening the real Desktop. |
| [setup-onboarding](cases/setup-onboarding.txtar) | native | isolated | Record the real welcome, migration confirmation, passphrase fallback, import, verification and history entry. |
| [setup-pages](cases/setup-pages.txtar) | view | isolated | Exercise the production BoardUI setup renderer in light and dark, including welcome navigation across layout changes. |
| [setup-partial](cases/setup-partial.txtar) | native | isolated | Record an honest partial result and entry into usable migrated history. |
| [shared-plugin-icons](cases/shared-plugin-icons.txtar) | view | isolated | Show one PNG for a plugin wherever Desktop identifies its implementation or external sync channel. |
| [sheet-exit-stability](cases/sheet-exit-stability.txtar) | view | isolated | Sheet exit frames and input stability after dismissal. |
| [sheet-motion](cases/sheet-motion.txtar) | view | isolated | Real Sheet entry and dismissal by Done, Escape and backdrop, live resize/reversal, and inline tag confirmation or cancellation, including Reduce Motion. |
| [sidebar-collapse](cases/sidebar-collapse.txtar) | view | isolated | Sidebar closing tail, reopening, interrupted animation and full-shell Copy Feedback resize. |
| [sidebar-navigation](cases/sidebar-navigation.txtar) | view | isolated | Verify keyboard focus, navigation, and the unified single-column sidebar. |
| [source-application](cases/source-application.txtar) | view | isolated | Show the captured application's cached icon and name immediately after device and time. |
| [standalone-quick-panel-lifecycle](cases/standalone-quick-panel-lifecycle.txtar) | process | isolated | Public unic-desktop --quick-panel works with only standalone unicd, rejects invalid flags/services/uninitialized profiles, converges concurrent launches, coordinates clipboard writes with and without tray without echo or replay, releases managed file leases on replacement, and opens main GUI without tray. |
| [standalone-quick-panel-native](cases/standalone-quick-panel-native.txtar) | native | isolated | Public unic-desktop --quick-panel opens a native Quick Panel window against standalone unicd without tray or GUI, searches and previews text/image/file history, copies to the isolated directory board, focuses without hiding on repeat launch, and keeps unicd and standby panel alive after dismissal. |
| [startup-chrome](cases/startup-chrome.txtar) | view | isolated | Keep the loading matrix and error page immersive on Windows, Linux, and macOS. |
| [startup-lifecycle](cases/startup-lifecycle.txtar) | process | isolated | Ownership, CLI login registration, background intent, lightweight launch and process cleanup. |
| [storage-cleanup-settings](cases/storage-cleanup-settings.txtar) | native | isolated | Keep cleanup rules inactive when cleanup is off and distinguish app storage from user-owned downloads. |
| [system-clipboard-formats](cases/system-clipboard-formats.txtar) | native | disposable-guest | Prove native MIME capture and application without shared-clipboard propagation. |
| [system-clipboard-receive](cases/system-clipboard-receive.txtar) | native | disposable-guest | Verify incoming production synchronization reaches the native clipboard without sender echo. |
| [system-clipboard-target](cases/system-clipboard-target.txtar) | native | disposable-guest | Prove actual cross-application insertion independently from clipboard application. |
| [system-clipboard](cases/system-clipboard.txtar) | native | disposable-guest | Establish a real system clipboard baseline, fresh capture and exact application without echo. |
| [system-linux-ui-dark](cases/system-linux-ui-dark.txtar) | native | disposable-guest | Inspect the real Linux skin, Chinese glyphs, search focus, menu and 600-point layout in dark appearance. |
| [system-linux-ui-light](cases/system-linux-ui-light.txtar) | native | disposable-guest | Inspect the real Linux skin, Chinese glyphs, search focus, menu and 600-point layout in light appearance. |
| [system-managed-cleanup](cases/system-managed-cleanup.txtar) | native | disposable-guest | Verify managed received files and native clipboard leases under unified cleanup. |
| [system-offline-backlog](cases/system-offline-backlog.txtar) | native | disposable-guest | Separate persistent offline history from fresh native clipboard delivery. |
| [system-second-launch](cases/system-second-launch.txtar) | native | disposable-guest | Isolate second-launch activation from the separately tested capture without GUI requirement. |
| [system-wayland-panel](cases/system-wayland-panel.txtar) | native | disposable-guest | Verify understandable automatic-paste refusal, preserved Copy and physical Escape dismissal on Wayland. |
| [system-window-lifecycle](cases/system-window-lifecycle.txtar) | native | disposable-guest | Verify that closing the native main window preserves tray capture and second launch creates a new GUI process. |
| [tag-editor](cases/tag-editor.txtar) | view | isolated | V1-style inline tag creation, five swatches, removable tinted chips and shared Sheet colors. |
| [tag-fixed-columns](cases/tag-fixed-columns.txtar) | view | isolated | Tag-table fixed-column geometry in both BoardUI themes. |
| [tag-manager-platforms](cases/tag-manager-platforms.txtar) | view | isolated | Tag management and separate entry assignment in the single BoardUI design system. |
| [tag-manager](cases/tag-manager.txtar) | view | isolated | Tag management, assignment, rename, merge, deletion and recoloring built-in and custom tags. |
| [token-search](cases/token-search.txtar) | view | isolated | Composite search prefixes, counts, completion, literal input, caret handling and Escape. |
| [toolbar-alignment](cases/toolbar-alignment.txtar) | view | isolated | Toolbar containment and menu alignment across supported widths, themes, scales and layouts, including light-theme control pixel contrast. |
| [toolbar-bounds-dark-1100](cases/toolbar-bounds-dark-1100.txtar) | native | isolated | Keep unified production history controls within the toolbar at 1100x720. |
| [toolbar-bounds-dark-600](cases/toolbar-bounds-dark-600.txtar) | native | isolated | Keep responsive narrow production history controls within the toolbar at 600x480 without overlap. |
| [toolbar-bounds-light-1100](cases/toolbar-bounds-light-1100.txtar) | native | isolated | Keep unified production history controls within the toolbar at 1100x720. |
| [toolbar-bounds-light-600](cases/toolbar-bounds-light-600.txtar) | native | isolated | Keep responsive narrow production history controls within the toolbar at 600x480 without overlap. |
| [tray-icon-settings](cases/tray-icon-settings.txtar) | view | isolated | Verify the classic cat default, settings selection and immediate image delivery. |
| [unified-scrollbars](cases/unified-scrollbars.txtar) | view | isolated | Reveal idle scrollbars near the edge and drag through preview updates and pauses. |
| [wetype-pairing](cases/wetype-pairing.txtar) | view | isolated | Join the first shared space with a six-digit code using the installed default plugin instance. |
| [window-chrome-native-dark](cases/window-chrome-native-dark.txtar) | native | isolated | Verify the shared frame switch and pending state against GUI lifetime rather than daemon lifetime. |
| [window-chrome-native-input](cases/window-chrome-native-input.txtar) | native | owned-window-guest | Verify physical input on the owned main window without clipboard access. |
| [window-chrome-native](cases/window-chrome-native.txtar) | native | isolated | Verify the shared frame switch and pending state against GUI lifetime rather than daemon lifetime. |
| [window-chrome-setup](cases/window-chrome-setup.txtar) | native | isolated | Keep Windows caption actions available before the ordinary application toolbar exists. |
| [window-chrome-startup-error](cases/window-chrome-startup-error.txtar) | native | isolated | Keep Windows custom controls available when real service startup fails. |
| [window-chrome](cases/window-chrome.txtar) | view | isolated | Select native title bars on all platforms and put Windows custom controls in the application toolbar. |
