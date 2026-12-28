# Desktop UI packages by feature

**Execution plan · stages 10–19**

Baseline commit `06fe62c0ebfc030e820ff22c1b0a459a6fec21ad` on `desktop-ui-coupling`. This plan follows stages 0 through 9. The original file inventory and measurements refer to that commit.

[Production file map](file-map.csv) · [Test review map](test-map.csv) · [Desktop runtime](../../architecture/desktop-runtime.md#window-ownership) · [BoardUI contract](../../contracts/boardui-native-contract.md)

## Resume in a new session

1. Check the current branch, `git status --short` and `git log --oneline -- docs/exec/desktop-ui-packages`. Keep unrelated changes intact. The repository holds the plan and file maps. Local artifacts are optional evidence.
2. Read the [progress log](progress.md), then the first pending stage in section 5. Check the actual tree against that entry. If a run stopped mid-stage, inspect the worktree and the first failed evidence before resuming.
3. Read the repository and Desktop instructions, the current runtime contracts and the E2E, UI and benchmark guidance. Use the case IDs in section 7. Keep the baseline SHA for comparisons. An older baseline can be inspected with `git show <base>:<path>`.
4. Land each stage as a separate tested commit. Record its result in the progress log in that commit. Resolve the exact SHA with `git log --format="%h %s" -- docs/exec/desktop-ui-packages/progress.md`. Avoid putting a commit's own hash in its contents.
5. Stop on an unresolved behavior change. Do not publish a branch, open a PR or access a personal clipboard as part of this plan.

## 1. Decision

Keep `desktopui` as the main window entry and composition package. Give each of the five workspaces its own Go package. Give Quick Panel a separate entry under the same tree. Share history presentation and the existing window wake mechanism across both openings. Preserve the current application sessions, service authority, local protocols, role boundaries, mygo, BoardUI, and the existing component library.

The result should let a developer change an audit filter, a device review, or a panel satellite in the package that renders it. A page can mount against supplied model values and emit an action without building another page, opening a service connection, or loading a demo. The main window can continue to prewarm with no mounted page.

The existing Update renderer (`desktopui/updatewindow/view.go#L37`) already accepts a current value and an action handler. Use that pattern for simple views. Keep persistent state for complex pages. [Now in Android's modularization guide](https://github.com/android/nowinandroid/blob/main/docs/ModularizationLearningJourney.md#L67-L81) shows app-owned navigation and private feature implementations. Use Go's existing package visibility and function values here. No second module system, registry, framework, global store, new event bus or generic page protocol is needed.

## 2. Current dependencies that must be removed

The root directory contains 90 non-test Go files and 121 test files. The default local build selects 89 and 120 respectively. The `bench_probe` build selects 89 and 121. The probe and its no-op implementation are mutually exclusive. A lexical scan found 814 methods declared on `*viewState` in 67 files. These numbers show where changes cross feature boundaries. They are not acceptance targets.

| Evidence at the baseline | Consequence | Change |
|---|---|---|
| `desktopui/view.go#L160` embeds `historyView` in `viewState`. Language, navigation, entries, settings drafts, pairing controls and overlays share access. | Any page can change a different page. | Replace embedding with named, independently owned page instances and narrow inputs. |
| `desktopui/live.go#L217` holds both `window.Browser` and `*window.Workspace` in `viewBinding`. The same receiver advances audit, history, invitations and diagnostics. | Moving files alone exposes a service locator to every renderer. | Decompose these responsibilities at each opening. Keep the existing application event owner. |
| `desktopui/live_history_metadata.go#L126` gives history a callback into eight workspace operations. | A language or peer change reaches audit, relay, shortcuts and device review through history. | Deliver metadata from the window observer to each actual consumer. Keep main-only work out of the panel. |
| `desktopui/activity_rail.go#L66` clears other pages' fields and renders the plugin workspace (`desktopui/activity_rail.go#L271`). `desktopui/settings.go#L123` also owns plugin navigation. | Navigation edits reach form, QR, menu and image state. | The shell selects a destination. Each page handles its own exit and target selection. |
| `desktopui/view.go#L381` examines private editor flags. Confirmation handling (`desktopui/view.go#L637`) interprets IDs to dispatch destructive actions. | A new modal could break Escape or dispatch the wrong operation. | Give the visible feature first control of local actions. Let the shell display a confirmation provided by its owner. |
| `desktopui/live_quick.go#L18` links a panel cursor, delayed preview and shared history rendering. `desktopui/process_panel.go#L297` also contains main-window methods. | One file contains two entry points. Shared code currently has private access to both. | Extract reusable history presentation, then move the panel. Preserve independent selection and resume rules. |
| `desktopui/retained.go#L36` publishes chrome, dialog and active-page signals. `desktopui/live_wake.go#L85` merges pending deadlines. | A broad redraw or a new timer per page can change focus, requests and idle cost. | Preserve signal scope and one coalesced wake for each opening. |

The file maps cover the root Go files, including both build variants. The test map is a triage list derived from file names and source markers. Verify each assertion and its fixtures before moving it. Existing nested `designspec`, `updatewindow` and `testdata/linkpreview` keep their roles.

## 3. Target directory

```text
app/desktop/internal/desktopui/
  *.go                  Main Desktop entry, page routing, window chrome,
                        host binding, global overlays and owner events
  internal/
    audit/              Audit Log, inspector, filters, export and performance
    devices/            Pairing, approvals, peers, bindings and channels
    plugins/            Marketplace, instances, forms and built-in editors
    settings/           Settings navigation, subpages, drafts and About
    history/            Main search controls, sidebar, list, grid and actions
    browse/             Shared row, search and preview presentation per opening
    frame/              Small workspace layout value used by shell and pages
    wake/               Weak owner post, timer and cleanup used by both openings
  panel/                Independent Quick Panel entry, keyboard and satellite
  updatewindow/         Existing independent Update view
  designspec/           Existing test tooling
  testdata/             Existing integration fixtures
```

The second `internal` has a specific purpose. The compiler restricts imports of the five page implementations, `browse`, `frame` and `wake` to the `desktopui` subtree. Go still allows sibling imports within that subtree. The production dependency check forbids those peer-page imports. The launcher and demo can already import `desktopui`. They can import `desktopui/panel` directly, as they do for an independent role such as Update. They cannot import `desktopui/internal/history`. Keep `panelhost` and `quickpanel` as native adapters outside this tree.

Use the layout already composed by renderWorkspaceShell (`desktopui/view.go#L459`). The root owns the single `SplitView` and its stable key. Move the existing `workspaceView` data shape into `frame` when the first page consumes it. Its fields are split-view props, a drawing function and an optional overlay. Use `desktopkit.Kit` from the active context. Allow `frame` to contain a tiny retained signal helper if it actually removes duplicate logic. No sessions, per-page flags, routing table, dialogs or catch-all environment belong there.

### Production import rules

| Consumer | Allowed UI dependencies | Reject |
|---|---|---|
| Launcher and demo | Main `desktopui`, `desktopui/panel` and the existing role entry points | Direct imports of private pages |
| Main `desktopui` | Five main pages, `frame`, `wake` and shared presentation needed for main composition | Panel controls or panel mutable state |
| One page | `frame`, appropriate `desktopmodel` feature contracts, existing components and presentation helpers | Root, another page, panel, native host implementations or full window capabilities |
| History and panel | `browse` and their own presentation | One another, a shared instance, or a second set of query rules |
| `browse` | History model contracts and shared visual dependencies | Main workspace, panel types, application workflows or native implementations |
| `wake` | UI context, synchronization and timers, consumed by the main and panel entries | Page state, service actions or per-feature retry decisions |
| `frame` | Layout and rendering primitives | Page implementation, history data or service access |
| `desktopapp` and `desktopmodel` | Existing non-UI collaborators | Any rendering, mygo or BoardUI package |

Continue the current distinction between passive values such as `engine/api` and the Engine implementation. Keep `localapi`, `localconfig`, service, credentials, relay client and observability implementations out of every UI package. Keep UI callbacks, focus, signals, bitmap handles and layout types out of `desktopmodel`. Do not mirror each page with a new data transfer object if an existing value already has the right lifetime.


## 4. State, actions and lifetime

### 4.1 Owners

| Current state or behavior | Final owner | Flow across the package boundary |
|---|---|---|
| `page`, previous page, return path, zoom, chrome, narrow layout, activity rail, global announcements and badges | Main shell | Accept a destination and optional entity ID. Give pages layout information and host actions only where required. |
| `viewSignals` and `panelSignal` | Window appearance, shell and dialogs at the root. Local changes at each mounted page and panel | Publish on the existing serial owner. An unmounted page keeps only state required on return. Remount from the current projection. |
| `window.Desktop` and `window.Panel` | Their respective entry points | Destructure each binding once. Do not pass either complete value to a page. Preserve the existing `desktopapp/window` queue, refresh generations and cancellation. |
| `viewBinding` wake and write feedback | One owner per opening | Keep weak UI context, one pending post and the earliest deadline. Give only the consuming feature its operation callbacks and visible status. |
| `auditWorkspaceState`, performance controls, search and management | Audit | The shell controls availability, return route and export capability. Audit controls visible visits, filter, range and inspector. |
| Device list selection, invitation, pending reviews, QR, compatibility and draft name | Devices | Publish the pending count and read-only names for other pages. Preserve fingerprints, shown revision and explicit approval. |
| Marketplace, selected instance, management dialogs, plugin icons, schema form and WeType pairing | Plugins | Receive channel and tag projections plus the required plugin sessions. Ask the shell to select another page. |
| Settings section, recording, shortcuts, relay draft, storage picker, backup, CLI, diagnostics, notifications, About and sponsors | Settings | Keep visits keyed to route, owner lifetime and binding generation. Use the existing revision-aware writer for every caller. |
| History list, grid, scroll anchor, toolbar, inspector, selection controls, delivery, tags, result dialog and action dock | History | The service and application retain query and selected-record authority. Restore visual selection after an accepted page. Preserve favorite and delete behavior. |
| Rows, token editing shared by both windows, thumbnail and detail presentation, smart preview drawing, resource release | One `browse` instance per opening | Borrow existing values. Share code. Never retain a pointer to the shell or the opposite surface. Give callers read-only rows, named edits and drawing operations. |
| Panel cursor, delayed preview, satellite, keyboard, merge selection, resume and visibility | Panel | Use `window.Panel` at the entry. Keep target validation, focus restoration, permission checks and paste timing in the host. |

### 4.2 A concrete first page

1. Reuse `auditWorkspaceState` and `auditActions` (`desktopui/audit.go#L17`). Keep the page's state private in `internal/audit`. The root can hold a page instance without accessing its members.
2. The root checks whether audit is enabled. It binds the existing `OpenAudit` factory and export destination. The page receives the published `AuditPage` and the actual commands it consumes. Avoid a second copy of the session interface. A page-specific projection or a consumer interface is appropriate only when it restricts access.
3. Give the page explicit operations for source and channel labels, copying, opening a history record and resending it. Use a typed record ID from the displayed trace. Keep translation and notices specific to the page. Keep the clipboard implementation in the host.
4. Let the page return the existing split-view layout. Reconcile visibility when the selected route or mounted window changes. `Show` runs on entry and `Hide` retires requests on exit. The shell routes audit service events and deadlines without reading private performance fields.
5. Replace direct resend (`desktopui/audit_view.go#L354`) with a single call to the shared delivery path using the trace history ID and the existing all-target semantics. Preserve the disabled state for unavailable history. Replace the history jump (`desktopui/audit_view.go#L743`) with one intent. The shell selects History and asks it to reveal that ID with the inspector open. This is a navigation request. The shell can still process it while the History controls are unmounted. Resend must keep the current page and create no second history record.
6. On disable, invalidate pending visits, hide the page and repair both return paths. If a settings change was persisted but failed to apply, preserve the current enablement rule. A late result must not reopen the page.

This pilot exercises a complete feature, an application session, two cross-page operations, a modal, an export and navigation away. It has existing acceptance coverage. Keep the rest of the window working while it moves.

### 4.3 Navigation and overlays

| Trigger | Explicit request handed to the owner | State that remains private |
|---|---|---|
| Devices opens an external channel plugin | Shell opens Plugins with the selected instance ID. Plugins retires the old form and resolves the instance. | Device task, credential editor and plugin form |
| Settings asks to clear history | History receives a request for its existing clear operation. The root shows the confirmation without switching the active page. | Settings draft, captured target and history selection |
| A notification opens pending approval | The entry decodes the existing action. The shell selects Devices and requests the pending ID. Devices validates the current review. | QR cache, fingerprint view and approval version |
| A settings or plugin edit changes tag presentation | The settings result updates the read-only tag projection. History, Settings and Plugins request labels from that projection. | Tag manager, editor drafts and service-owned rule values |
| A panel requests the main settings page | The panel invokes the existing role callback. The main entry resolves the action to its existing subpage. | The panel's target, keyboard cursor and window lifecycle |


- Keep the current route names, deep links, role activation payloads and external shortcut actions. Decode the strings at the entry. Emit specific requests such as open plugin instance, show pending device, reveal history item or open shortcut settings. Navigation is an explicit switch in the shell.
- For a real route change, retire the old visit and its transient controls. Apply the target selection, publish the new layout and reconcile the active visit. Reselecting an active destination retains its current behavior, including explicit refresh. Resizing, changing theme or mounting a row must not repeat a visit.
- Input may belong to a menu, editor, modal, narrow sidebar or active page. Preserve existing priority and repeat suppression per route. Let a consumed Escape stop. Keep focus restoration and the current keyboard sequence on the correct window. Record the baseline for overlapping states before changing dispatch.
- A feature owns its modal draft and decision. Keep top-level overlay placement, including overlays that must outlive the current split-view subtree. The shared confirmation renderer receives label, message, destructive flag and one action owned by the requester. Capture stable IDs and revisions. Dismiss or invalidate a stale action on replacement, owner retirement or closure. Do not parse `device:` and `binding:` in a general dialog or fall through to history deletion.
- Keep a single toast store per window. The shell owns badges, pending prompts, announcements, restart and config feedback. A local page keeps its own transient state. Define no generic `Handle(any)` or map of commands.

### 4.4 Service events and writes

- Start exactly one observer per opening. Preserve the owner sequence for draining replies and applying refreshes. Give events a direct path from the opening to the affected views. Project tag labels, channel names, peer names and counts from the same results. Never start a second peer or tag read for a sibling.
- Split the current workspace callbacks (`desktopui/live_history_metadata.go#L126`) by purpose. List selection belongs to History. Recovery and metadata routing belong to the opening. Wayland export, relay and audit availability follow accepted configuration. Each feature contributes a deadline only while required. Leave the owner asleep if none is due.
- Prewarm runs without mounting pages. Audit, cloud usage, marketplace and settings subscriptions start only under their existing visit rules. A service reconnect retires stale form, device and history updates before publishing replacements. Closing an opening stops its wake timer, detaches its UI and closes the session once. A callback from a previous opening cannot publish or paste.
- Preserve the existing shared write exclusion where it applies. Keep per-command concurrency where it already exists. A request is admitted immediately. Show busy visuals only after the existing 120 ms threshold. Use the operation's returned state before showing idle. Cancel a prepared edit if enqueue fails. Retain conflict, rollback, read-back and saved-but-not-applied behavior. Never replay a write on render or reconnect.
- Separate settings submission (`desktopui/live_settings_binding.go#L19`) from the history renderer. Preserve one `desktopapp/settings` session per opening. Pass purpose-specific edit callbacks to plugins, devices, history, preferences and shell. The Settings page can stay unmounted while another page writes. Keep TOML, credentials and file operations outside UI code.
- Keep `ui.Watch` and cleanup for settings visits outside theme and row recreation. Keep lifetime-owned logic such as the current five-second notification permission refresh in the existing session. Never copy a borrowed settings value and change it as if it were the live session.

### 4.5 History, shared rendering and Quick Panel

- Move the shared parts of `entry`, `historyView`, search editing, candidate matching, highlights, detail projection, tags and preview drawing into `browse` only as real consumers move. Keep service filters, paging, retries, cache admission and authorization in `desktopapp`. Prefer borrowed display values and an operation on the owner over copying a full result slice per frame.
- Move list and grid placement, range selection, filter popup, drawer, tag manager, action result and dock into History. Keep keyboard cursor, delayed preview, multi-selection, satellite layout and blur handling in Panel. The existing result handler (`desktopui/live_history.go#L90`) treats the panel cursor and preview separately. Replace the cross-window branch with each owner's result handler. Preserve 50-row paging, the 500-row window, stable IDs, deleted-selection fallback and no duplicate search on language-only refresh.
- Preserve the current preview budget, 429 backoff, bounded reads and content-based invalidation. Tag, favorite and delivery metadata cannot force a content fetch. Keep the original image alive through the last frame that paints it. Clean up retained images, streams and mapped buffers exactly once. Preserve the existing quiet-period trim, original-ready marker and weak probe references. Host decoding and application budgets remain with their current owners.
- Preserve send and retry on the original history ID, explicit recipient lists and the distinction between nil and empty selections. Main History tracks progress and cancellation. The panel hands progress to Cue only after confirmed queueing. A hidden failed merge keeps only permitted resume information. Reopening needs a fresh target and deliberate user action. Late callbacks cannot paste twice.


## 5. Migration order and commit boundaries

Numbering continues from stage 9. Each row is one independently buildable commit. Use the previous accepted tree as the rollback point. Capture the original acceptance baseline at the start of implementation. If the branch has moved, refresh the inventory and caller list first.

| Stage | Deliverable in that commit | Old dependency removed | Proof before the next stage |
|---|---|---|---|
| 10 | Record current routes, test inventory, direct and transitive imports, build tags, fixture paths, UI anchors, and baseline interactions. Make source-discovery checks cover nested packages. | Root-only scanning assumptions. Preserve all existing exclusions. | Verify the current suite list and negative checks with disposable input. A hidden translation key, forbidden renderer import or missed package must fail the corresponding check. |
| 11 | Move the entire Audit page and its existing page-local evidence. Introduce `frame` only with the working page. Keep direct shell wiring to the current jump and resend paths. | Audit methods on the whole window. Direct mutation of History from Audit. | Visit, leave during a held response, return, export, jump and resend. Disable while visible. Verify the real routed window and a page with supplied observations. |
| 12 | Give the shell explicit navigation, focus, confirmation, metadata, edit and deadline responsibilities. Bind remaining pages through concrete methods where they are. | History as the owner of unrelated workspace events. Parsing confirmation IDs to perform a business operation. | Preserve back and Escape order, cross-page links, sidebar geometry, one queue per opening and owner wakeups. Confirm the new route does not restart work on a resize. |
| 13 | Move Devices and its approval, channel, nearby and QR views. Leave minimal device labels available independently of opening Devices. | Shell access to device task strings and pending review internals. | Pair, reject, approve, rename and return. Retire an obsolete review. Verify pending badges and correct device selection. |
| 14 | Move Plugins, marketplace, forms, management and built-in editors. Move the plugin part of the rail and the target selection currently in settings. | Settings and the shell editing plugin form state. | Test enabled, disabled and missing providers. Reject stale clicks and form replies. A deliberate installation can continue after leaving. |
| 15 | Move the Settings workspace including About, cloud, diagnostics, backup, permissions, CLI, shortcuts, storage and the Stack previews. Preserve the one application writer and host bindings. | Root-owned subpage drafts, direct reads of editor fields, implicit subscriptions in rows. | Switch subpages while a read is pending. Exercise write conflicts, restart flags, permissions, shortcut recording and the two embedded images. |
| 16 | Move presentation common to History and Panel into `browse`. Bind both existing callers in the same commit. Move the shared wake mechanics used by both openings with them. Keep all main-only controls at the root for now. | The history back-reference to the workspace and shared private row or bitmap fields in both callers. | Compare search, preview, image lifetime, favorite, selection and per-opening probe evidence on both surfaces. Close one without changing the other. |
| 17 | Move `ProcessPanel` and panel-specific renderers into `desktopui/panel`. Update real launcher, demo, host bindings, probe and acceptance consumers together. | Panel dependence on the root renderer and main-only types. | Launch with a private service and no main window or tray. Reopen with the same item. Exercise merge, blur, cancel, late callbacks and simulated paste. |
| 18 | Move the remaining main History controls and dialogs to `internal/history`. Bind shell intents to the page. | Embedding the history presentation in the whole window. Unrelated root access to list, drawer and toolbar internals. | Keep list and grid behavior, deletion fallback, selection, action identity, tags, delivery and the Audit jump stable. |
| 19 | Remove residual adapters and dead state. Enforce the final dependency matrix. Reconcile docs, tooling, test ownership, platform builds and full end-to-end evidence. | Broad `viewState`, `viewBinding` and `historyWorkspace` access across features, obsolete aliases and duplicate paths. | Clean committed-tree replay, full affected DesignSpec matrix, cross-platform import and build receipts, performance findings and explicit coverage gaps. |

**Practical assembly rules**

- Within each stage, move methods and their data together. Go requires a method and its receiver to belong to the same package. Move the feature's receiver, or rewrite that method against the real owner. Do not export every old field, alias the former root type or add getters solely to keep the old call graph.
- The small layout value is shared immediately in stage 11. In stage 12 keep the still-unmoved screens usable through their existing local methods. Replace each call at its owning stage. Keep one live implementation of each action and one commit for its cutover.
- The common wake implementation from `live_wake.go` has two concrete consumers. When stage 16 separates them, place only the weak-context post, stop and arm operations in a private `desktopui/internal/wake` package. Each entry supplies its next deadline and its own apply callback. Make the active owner responsible for composing deadlines. Keep refresh policy and write sessions out of this helper.
- Keep the caller-facing `Desktop` entry and existing host action semantics. Separate the main-window functions at the tail of `process_panel.go` and `OpenQuickPanel` from the panel implementation. Update `cmd/unic-desktop/roles_panel.go` and `desktopdemo` to use `panel` directly. Move exposed types with their consumers. Do not retain permanent parallel constructors.
- The owner of configuration and history commands is never a settings form, tab or row. Reuse the application contracts for actual writes. When both openings need the same write feedback and cancellation logic, extract the exact shared operation from `mutateWithResult` at the point of use. Keep it per opening. Preserve the main window's single admission guard across page changes.
- Keep the shell as the only integration owner for edits to `view.go`, `live.go`, `activity_rail.go`, `retained.go`, the shared fixture, and CI registries. Move code out of those files in the same stage that takes ownership. Do not grow a permanent adapter file per page.

### Risk and recovery

| Risk | First observable symptom | Containment |
|---|---|---|
| A new page imports the main package, a sibling or a helper that brings a service client | Build cycle or forbidden transitive import | Move the callback to the shell or use an existing passive value. Reject a dependency exception. |
| The root changes the identity of the active layout tree | A pressed button loses its release event, a draft disappears or focus jumps | Keep the existing key, stable page instance and focused control. Update the local signal in place. |
| Two instances own one write or visit | Duplicate requests after a resize or delayed response | Bind once per opening or visible visit. Discard the obsolete completion. Check the service request count. |
| A borrowed row outlives its frame | Retained original or use of released image data | Keep the owner and its release transition together. Verify closing and reopening the same ID. |
| A package moves out of an exact CI selector | A shorter green run with missing assertions or source files | Compare qualified test lists and hashes. Update the consumer, selector and fixture paths in the same stage. |

### Parallel work

```text
10 → 11 → 12 ─┬─ 13 Devices ───────────────────────┐
              ├─ 14 Plugins ───────────────────────┤
              ├─ 15 Settings ──────────────────────┤
              └─ 16 Shared browsing ─┬─ 17 Panel ──┤
                                     └─ 18 History ┤
                                                  └─ 19 Final checks
```

The graph shows logical prerequisites. The numeric order is the recommended integration order. A single developer can use it as written. Independent development is safe only after the shell contracts cover the cross-page calls.

- After 12, pages can develop independently against the agreed navigation, labels, edit and overlay contracts. Assign `openPluginSettings` and plugin sidebar changes to 14. Let 15 touch only the remaining Settings code in those files. Assign common tag and source projections to 16. If two changes still depend on the same unextracted field, integrate its owner first.
- After 16, 17 and 18 can work independently on private rendering. Integrate changes to the shared fixture and probe once. Verify both surfaces on the integrated tree after either change.
- Run source builds on authorized resources. Serialize native window tests and benchmarks on the same device. Do not combine several logical stages in one commit just because they were developed concurrently.

## 6. Test and tooling changes that must travel with the code

| Consumer today | Required treatment |
|---|---|
| [Production boundary](../../../app/desktop/e2e/acceptance_boundary_test.go#L148) | Discover renderer packages recursively and classify each production package by role. Check direct imports and the entire dependency closure. Keep separate rules for the shell, pages, panel and shared packages. A broad prefix exception would let siblings import each other. An unknown package must fail classification. Check the new panel entry without following launcher imports back into the main entry. Keep application, model, Helper and demo checks. Use installed launcher and Helper tags and the instrumented launcher. Keep DesignSpec tooling out of shipped programs. |
| [Translation check](../../../tools/i18ncheck/main.go#L64) | Replace the root-only glob with recursive production source discovery. Preserve detection of literal translation keys after receiver and helper changes. Check the existing locale keys and format placeholders. An intentionally missing nested key in disposable input must fail. |
| [Preview recorder](../../../tools/uipreview/cmd/recorder/contract_test.go#L16) | Keep the five-destination switch in the shell initially. If its location or syntax changes, update the independent page extraction, demo allowlist, preview plan, and declared inputs together. Keep `TestPreviewPagesStayInSync` meaningful. |
| [Desktop runner](../../../app/desktop/e2e/run.py#L78), [scenario driver](../../../app/desktop/e2e/scenario_test.go#L1221) and root registry (`desktopui/acceptance_test.go#L8`) | Preserve the 49 current root registrations by ID and outcome. Keep cross-page scenarios at the root. If a private-only case must move, update both package maps, registry, declarative owner and catalogue in the same change. Check exact match, no missing or duplicated execution, and existing timeouts. |
| Workspace fixture (`desktopui/workspace_fixture_test.go#L39`) and DesignSpec (`desktopui/designspec_test.go`) | Use actions, visible keys, accessibility, authoritative observations and existing service fixtures for whole-window assertions. Move existing private checks alongside the owning page. Cross-package tests cannot import another package's `_test.go` symbols. Keep reusable synthetic inputs in their existing fixture package. Avoid exposing private state or adding fixture code to production. |
| Panel screenshots (`desktopui/acceptance_quick_panel_screenshots_test.go#L56`) | Replace the local source glob and fragile relative paths with source coverage for changed nested renderers, resources and original external inputs. Preserve both surface rasters, localization, scale and the distinction between simulated and OS output. |
| Embedded previews, link preview programs and file readers | Move both `assets/stack-mode-*.gif` files with their embed directives. Keep link-preview fixture builds reachable. Recheck `../../../..` assumptions, file reads and subprocess targets from the new package directory. |
| [CI ownership](../../../tools/ci/pr_owners.json), [inventory](../../../tools/ci/pr_inventory.py), [selection replay](../../../tools/ci/pr_selection_e2e.py#L149) | Native Go files and embeds follow their owner. Declare dynamic reads, subprocess targets and jobs. Update paths used as fixtures, including `about.go`. Exercise both sides of moves. Compare old and new executed tests with package-qualified names. Check root UI shards, nested race packages, DesignSpec and the portable-update selector. A green job with zero selected tests is a failure. |
| [Benchmark routing](../../../tools/bench/cmd/unic-bench/affected.go#L31) and production probes (`desktopui/bench_probe.go#L36`) | Update prefix-based audit and panel recommendations. Include both workloads for changes to shared browsing. Keep probe methods reachable from the launcher within the Go visibility rules. The tagged shell can publish the existing counts and callback without retaining images. Keep the ordinary build free of probe work. |


## 7. Acceptance handoff

The matrix defines the intended checks. Treat any unrecorded run as **NOT_RUN**. Review the progress log and the exact source identity for results.

Use the [Desktop suite](../../../app/desktop/e2e/CASES.md). The runner is `make desktop-e2e CASE=<id>`. Keep the case in its existing `app/desktop/e2e/cases/*.txtar` scenario. Keep BoardUI input in the software driver, service operations in the process driver and OS behavior in the native driver. Use a fresh private profile and directory clipboard for each eligible run. A separate OS interaction needs an authorized lab. Keep native evidence separate from process and software evidence.

Use the current case deadline and observation sequence. A late-result check releases the old reply only after leaving or reopening, then waits through the next owner drain and visible frame. A second write, stale view, lost cancellation, timeout or skipped assertion fails the case. For existing idle and latency scenarios, retain their original windows and thresholds.

| Stage | Existing case IDs | Additional observation or forbidden outcome |
|---|---|---|
| 10 | `production-boundary`, `i18n`, `boardui-production-migration` | EXTEND the first two for nested packages. REUSE the renderer check. Exercise exclusions with controlled input. No forbidden indirect dependency and no unscanned translated control. |
| 11 | `audit-management`, `audit-perf-view`, `history-delivery-status` | REUSE the held response, disable switch, clear receipt, export and performance checks. EXTEND the relevant flow for jump and resend if uncovered. Check the original record, single submission, correct inspector and disabled unavailable case. |
| 12 | `sidebar-navigation`, `sidebar-collapse`, `sheet-exit-stability`, `interaction-motion`, `event-wakeup`, `idle-event-wakeup` | REUSE. EXTEND navigation for a stale confirmation and a modal over a narrow sidebar. Assert one Escape affects only its owner. No write on cancel, unrelated repaint, duplicate wake or idle heartbeat. |
| 13 | `pairing-inline-approval`, `nearby-pairing`, `peer-device-info`, `data-binding`, `external-sync-workflow` | REUSE. Observe review identity and pending count. An earlier approval must not affect a replacement. Confirm no stale QR after leaving and no lost channel selection. |
| 14 | `plugin-workspace`, `plugin-management`, `plugin-management-admission`, `shared-plugin-icons`, `builtin-plugin-policy`, `builtin-plugin-processors`, `wetype-pairing` | REUSE. EXTEND the workflow for a switch from an in-flight instance if necessary. No old form or secret on the next instance. Missing or disabled optional plugins must not add work to unrelated screens. |
| 15 | `settings-appearance`, `settings-visual-evidence`, `settings-shortcuts`, `settings-notification-refresh`, `settings-cloud-relay`, `settings-external-api`, `settings-storage`, `settings-backup`, `settings-diagnostics`, `desktop-diagnostic-export`, `cli-install` | REUSE. Appearance persistence alone proves no UI geometry. Check the actual rendered controls. Verify a rapid second edit, HTTP 409, cancellation and saved-but-unapplied state. Changing language must not start a second permission read. |
| 16 | `search-contract`, `incremental-browsing`, `token-search`, `image-previews`, `history-link-preview`, `history-smart-previews`, `event-wakeup`, `data-binding` | REUSE. EXTEND the offline replay to both surfaces. Record request counts before and after redraw. No duplicate work, unnecessary content fetch, stale detail or image retained past release. A changed viewport may request more data. |
| 17 | `quick-panel`, `quick-panel-screenshots`, `quick-panel-contract`, `standalone-quick-panel-lifecycle`, `standalone-quick-panel-native`, `desktop-native-processes` | REUSE. No hidden GUI, tray dependency or retained window. Verify the independent native run where authorized. Verify menu, satellite, merge, focus loss, target replacement and retry using the appropriate driver. |
| 18 | `history-search-copy`, `history-delete-selection`, `history-favorites`, `history-delivery-status`, `send-device-menu`, `tag-manager`, `tag-editor`, `source-application`, `interaction-motion` | REUSE. A metadata reply during a press must preserve the same control and bounds. Verify multi-selection, delete-at-end, empty results, drawer, range anchor, Retry and original target semantics. |
| 19 | `production-boundary`, `startup-lifecycle`, `desktop-processes`, `desktop-native-processes`, the union of affected cases above and affected DesignSpec scenes | REUSE. Check the clean integrated tree. For actual OS focus and cross-application paste use `system-clipboard-target` and `system-wayland-panel` only in an authorized matching lab. Record every unavailable claim separately. |

Existing samples cover [a software view](../../../app/desktop/e2e/cases/sidebar-collapse.txtar), [a real service](../../../app/desktop/e2e/cases/audit-management.txtar) and [independent native windows](../../../app/desktop/e2e/cases/desktop-native-processes.txtar). Do not create a second runner. Preserve equivalent old and new observations before retiring a scenario. A failing or unexecuted equivalence check leaves that replacement incomplete.

### Visual, performance and evidence checks

1. Collect a pre-move and post-move frame for each affected route using the same theme, scale, viewport, data and language. Retain the existing six locales, light and dark themes, 1× and 2×, narrow and wide layouts, animation and reduced-motion rules. Keep primary actions visible. Check overlay bounds, text expansion, hover recovery, and button identity during asynchronous completion. Preserve current DesignSpec tolerances and anti-tamper checks.
2. Run the existing Desktop acceptance entry and relevant race packages. Include the launcher, helper, demo and instrumented build. Check supported darwin/arm64, windows/amd64 and linux/amd64 build graphs with the packaging tags. A cross-build does not establish native behavior. Run the existing DesignSpec suite with `UNIC_DESIGNSPEC_FULL=1` and verify the actual scene and subcase counts. Recheck Cue and Stack if any shared UI helper changes.
3. Before editing, record the exact clean base and run `./bench list --json`. After each code change, use `./bench affected --base "$BASE" --json`, inspect unmatched paths and add missing relevant workloads. Review `plan` and `doctor` before measuring. Use the same environment and fixture for `./bench compare ID --base "$BASE" --json`. Choose `desktop.audit` for the pilot, `desktop.settings` for form changes, `desktop.interaction` and `desktop.quick-panel` for browsing, and `desktop.startup`, `desktop.idle` and `desktop.reclaim` for lifecycle changes. Keep the post-interaction open window and the closed-window reclaim observations separate.
4. For final macOS arm64 checks use the existing fixed `desktop.helper-memory` and `desktop.idle-memory` gates. Verify original-ready events per selection and reopening, stable cache sizes, no extra idle timer and no duplicate worker or request. Keep the system clipboard protection on. A changed clipboard counter or incomplete manifest invalidates the comparison. Never infer a speedup or regression from a single smoke run.
5. Keep the first failed evidence, diagnose it, bound retries and use a fresh profile for each repeat. Record selected and executed IDs, SHA, dirty status, file hashes, dependency graphs, platform, cleanup, design frames, performance limits and omitted checks. The runner writes `.build/desktop-e2e/<run-id>/index.html`. Keep revision-bound review copies under `.artifacts/`. Use synthetic inputs and exclude private content, tickets and credentials.
6. Update the Desktop README, architecture and BoardUI ownership text with the owning code change. Check Quick Panel and benchmark docs when moving their references. Regenerate affected catalogues. Run `python3 -B tools/ci/pr_selection_e2e.py` after ownership changes and `go run ./tools/docscheck`. Use the normal hooks and relevant `Docs-Verified` trailers. Public protocol or behavior changes need separate approval.

## 8. Completion and rollback

**The split is complete when all of the following hold.**

- Every page can render supplied values and emit an action without constructing the shell or another page. The production shell can open each real page through the same route as before. A small change to audit layout touches Audit and matching evidence. A panel-only label change does not require a History implementation change.
- The root owns routing and chrome. It has no private page draft, bitmap, form or pairing review field. No page imports the shell or another page, stores the full window session, or receives an equivalent callback bag. Existing passive model and component contracts remain usable.
- Both surfaces share history presentation code with independent state. All application decisions still run without the UI. No duplicate writer, extra subscriber, hidden heartbeat, repeated mutation or stale completion is accepted.
- The comparison includes the full set of old callers and affected scenarios. Build, rendering, interaction, service and native evidence are labelled separately. Any unresolved failure or unavailable acceptance is visible in the delivery report.

**Rollback rule.** Stop at the first lost behavior, unexpected dependency, dropped test, duplicated request or resource-lifetime failure. Save the failure against the exact revision. Reproduce it on the last accepted stage using identical inputs. Correct the owning stage or revert that stage as a unit, including its fixture, asset, caller and tooling moves. Revert dependent stages in reverse order if necessary. Keep unrelated edits intact. Do not introduce a runtime switch, double writes or a compatibility copy of the old renderer. All stages leave storage and protocol formats unchanged.

**First step.** Begin with stage 10. Prove that a nested page will be discovered by the import, translation, preview and test-selection checks. Then implement the Audit pilot before generalizing its layout or lifecycle.
