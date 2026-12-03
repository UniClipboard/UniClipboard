# 0044 · Pluggable Action Cue, Host-Intent Actions, and `unic-helper` Role

- Status — Accepted, pending implementation.
- Date — 2026-12-03.
- Platforms — macOS, Windows, and Linux (Wayland and X11); plugin contract is cross-platform.
- Related decisions — [Clipboard pipeline and plugins](0004-clipboard-pipeline-lua.md), [Headless CLI and Desktop integration](0015-headless-cli-and-desktop-integration.md), [Standalone Quick Panel](0033-standalone-quick-panel.md).
- Prototype — [`prototype/cue.html`](../../../prototype/cue.html) (Floating Pill layout with Accent primary button).
- Landing targets — [Action contract](../../contracts/clipboard-action-contract.md), [Plugin contract](../../contracts/plugin-contract.md), [RPC contract](../../contracts/plugin-rpc-contract.md), [Local service contract](../../contracts/local-service-contract.md), [Desktop runtime](../../architecture/desktop-runtime.md), [Pipeline architecture](../../architecture/pipeline.md).

## Context

Users frequently receive clipboard content from another device—such as a URL—and immediately want to perform a single follow-up operation (e.g., opening the URL in the default browser) without switching windows or opening History.

Two architectural gaps currently block a clean, pluggable solution:

1. **Action contract**: Actions ([Action contract](../../contracts/clipboard-action-contract.md)) currently expose only passive UI placements (`history.item_menu`, `history.toolbar`, `quick_panel`) and must always produce a new text history item via `SetText`. There is no pluggable mechanism for an ephemeral, time-bounded action prompt (**Cue**) or for a bounded, host-executed intent such as opening a URL without creating a duplicate history record.
2. **Desktop background role**: The private `unic-tray` executable (`app/desktop/cmd/unic-tray`, role `tray`) conflates desktop session responsibilities (global shortcuts, event subscription, launching UI roles, clipboard integration) with the system tray icon. On Linux compositors without a system tray (e.g., niri, Sway, Hyprland), binding interactive capabilities to `tray` is conceptually wrong and fragile. Meanwhile, `unicd` must remain strictly UI-free and must not spawn GUI processes or depend on graphical session environment variables.

## Decision

### 1. Pluggable Plugin Contract

#### 1.1 Action placement `cue`, icon, and declarative trigger
Extend `plugin.ActionSpec` (and its `spec.toml`, Lua, and `plugin/rpc` wire equivalents) with backward-compatible optional fields:

```go
const (
    ActionPlacementCue = "cue"

    ActionEffectCommitText = "commit_text" // default when omitted
    ActionEffectOpenURL    = "open_url"
)

type ActionSpec struct {
    ID          string         `json:"id" toml:"id"`
    Title       string         `json:"title" toml:"title"`
    Icon        string         `json:"icon,omitempty" toml:"icon"`         // optional bundled glyph name
    Accepts     []string       `json:"accepts" toml:"accepts"`             // text, image, files
    Effect      string         `json:"effect,omitempty" toml:"effect"`     // commit_text (default) | open_url
    Placements  []string       `json:"placements" toml:"placements"`       // adds "cue"
    PostActions []string       `json:"post_actions,omitempty" toml:"post_actions"`
    Cue         *ActionCueSpec `json:"cue,omitempty" toml:"cue"`           // only valid when Placements contains "cue"
    TimeoutMS   int64          `json:"timeout_ms,omitempty" toml:"timeout_ms"`
}

type ActionCueSpec struct {
    Origins      []string `json:"origins,omitempty" toml:"origins"`             // subset of local_system, remote_device, explicit, external
    RequiredTags []string `json:"required_tags,omitempty" toml:"required_tags"` // e.g. ["builtin:link"]
    Priority     int      `json:"priority,omitempty" toml:"priority"`           // bounded [-1000, 1000]; default 0
}
```

Validation and matching rules:
- **Backward compatibility**: Omitting `effect`, `icon`, and `cue` preserves 100% compatibility with all existing Go and Lua plugins.
- **Static validation**:
  - `cue` block is allowed only when `placements` includes `"cue"`; if `placements` includes `"cue"` and `cue` is omitted, it is rejected as `invalid_config` so plugins cannot accidentally spam Cue on every clipboard event.
  - `cue.origins` must be a non-empty unique subset of `{local_system, remote_device, explicit, external}` (`action` origin is excluded to prevent self-triggering loops).
  - `cue.required_tags` is optional; when present, every listed tag must be present on the committed item.
  - `icon`, when set, must be a recognized bundled glyph name (same vocabulary as [plugin display icons](../../contracts/plugin-contract.md#display-icon)); hosts fall back to the plugin's icon or a default glyph.
  - When `effect == "open_url"`, `post_actions` may be omitted (defaults to `["none"]`) or contain only `none` / `notify`; `copy`, `present`, and `select` require a newly committed history item and are rejected as `invalid_config`.
- **Zero-wake matching**: After a **persisted** history item commits (items blocked by `builtin.security` with `Persist=false` never trigger Cue, and deduplicated receipts do not re-trigger Cue), Engine evaluates enabled `cue` Actions purely in memory against `Origin.Kind`, `Type`, and persisted `Tags`. Unmatched plugins are never invoked.
- **Deterministic ordering and cap**: Matched Cue actions are sorted by `Cue.Priority` descending, then configured `plugins.order`, then `Key` lexicographically. At most **3 actions** are surfaced in Cue (1 primary + up to 2 secondary); remaining matches stay accessible in History / Quick Panel.
- **Custom matching**: Any Go or Lua plugin needing domain-specific rules (e.g., issue keys, tracking numbers) combines a `processor` that emits a custom tag with a `cue` Action requiring that tag.

#### 1.2 Bounded host-intent effect (`open_url`)
Extend `plugin.ActionContext` (and Lua `ctx` + RPC `plugin.run_action` response) so each invocation supplies **exactly one** result matching its declared `effect`:

- `commit_text` (default): calls `SetText(string)` once → creates a new `origin=action` history item and follows `PostActions`.
- `open_url`: calls `OpenURL(string)` once (`ctx:open_url(s)` in Lua) → does **not** create a new history item.
  - Engine validates non-empty valid UTF-8, length ≤ 8 KiB, no ASCII control characters or whitespace, and strict `http://` or `https://` scheme with a non-empty host.
  - Calling the wrong method for `effect`, calling neither, or calling more than once fails the invocation with `invalid_argument`.
  - Engine returns the validated intent in `ActionResult.Effect = &ActionEffect{Kind: "open_url", URL: ...}` (with `HistoryID` empty).
  - **Privacy**: `ActionResult.Effect.URL` is returned only in the direct synchronous response to the triggering caller; it is **never** written to Engine events, Cue slot metadata, logs, or telemetry.
  - **No silent launch**: `open_url` runs only during an explicit user-triggered `RunAction` (clicking Cue, pressing the Cue shortcut, or selecting an Action from a menu). Automatic `captured`/`received` processing can never open a URL.

#### 1.3 Built-in URL Action (`builtin.openurl`)
Ship an in-process built-in Go plugin `builtin.openurl` (enabled by default, user-disableable in Settings > Plugins):
- `capabilities = ["action"]`.
- Declares action `open`: `title = "打开链接"` (localized by host), `icon = "link"`, `accepts = ["text"]`, `effect = "open_url"`, `placements = ["cue", "history.item_menu"]`, `cue = {origins: ["remote_device"], required_tags: ["builtin:link"], priority: 100}`.
- Extracts the first valid `http://` or `https://` URL from the first 64 KiB of plain text and calls `OpenURL`.
- Mobile hosts ignore `placement = "cue"` per existing placement rules, while still exposing `builtin.openurl` on `history.item_menu` (executing via `Linking.openURL`).
- CLI `unic action run` never launches a browser silently; it either requires an explicit `--open` flag or reports the effect without executing it.

### 2. Service-Coordinated Cue Slot (`unicd` stays UI-free)

`unicd` is the single source of truth for the active Cue state, while remaining strictly headless:

- **Single in-memory slot**:
  ```go
  type CueSlot struct {
      CueID       string          `json:"cue_id"`
      HistoryID   HistoryID       `json:"history_id"`
      Actions     []CueActionItem `json:"actions"` // 1..3 items; Actions[0] is primary
      ExpiresAtMs int64           `json:"expires_at_ms"`
  }
  type CueActionItem struct {
      Key      string `json:"key"`
      PluginID string `json:"plugin_id"`
      Title    string `json:"title"`
      Icon     string `json:"icon,omitempty"`
  }
  ```
- **Privacy**: `CueSlot` and service events contain only action metadata—never clipboard text, URLs, or file paths.
- **Lifecycle**:
  - Matching commit replaces the active slot atomically with TTL = `desktop.cue.duration_ms` (default `5000`, bounded `2000..15000`), emitting `cue.updated` on `/v1/events`.
  - When `desktop.cue.enabled == false`, `unicd` does not publish Cue slots.
  - Expiry, dismissal, or consumption clears the slot and emits `cue.cleared`.
- **Local HTTP API** (`internal/localapi` & `app/service/internal/server`):
  - `GET /v1/cue` — returns the active `CueSlot` (or empty if none/expired).
  - `POST /v1/cue/{cue_id}/dismiss` — dismisses the matching slot (idempotent no-op if already cleared/superseded).
  - `POST /v1/cue/trigger` — body `{cue_id?, action_key?, request_id}`:
    - If `cue_id` is provided (from `--cue` click), requires exact match so a stale UI click cannot trigger a newer superseded slot.
    - If `cue_id` is omitted (from `unic-helper` shortcut or `--cue-trigger`), targets the currently active slot; if none is active, returns `{triggered: false}` (clean no-op).
    - If `action_key` is omitted, selects `Actions[0]` (primary).
    - Atomically consumes the slot before invoking `RunAction` (so concurrent click + shortcut cannot fire twice), emits `cue.cleared`, and returns `{triggered: true, result: ActionResult}`.

### 3. Desktop Session Agent: Rename `tray` to `unic-helper`

Rename the private background Desktop role/executable from `tray` (`app/desktop/cmd/unic-tray`) to **`unic-helper`** (`app/desktop/cmd/unic-helper`, role `helper`), preserving the strict single-direction dependency Desktop → `unicd`:

- `unic-helper` is a lightweight, **windowless, zero-GPU-context** desktop session agent running inside the user's graphical session.
- Responsibilities:
  - Subscribe to `unicd` `/v1/events` (notifications, `cue.updated`, `cue.cleared`).
  - Register platform-supported global shortcuts (`desktopkeys`: Quick Panel, Main Window, Favorites) and manage the ephemeral `Cue` trigger hotkey strictly while a Cue is active.
  - Spawn or refresh on-demand UI roles (`unic-desktop --cue`, `gui`, `quick-panel`).
  - Host the platform clipboard adapter where applicable (Windows/Linux).
- **System tray icon is optional**:
  - Honors existing `desktop.tray` user setting ("显示托盘图标") and degrades cleanly when the OS/compositor has no tray host (e.g., niri, Sway, Hyprland).
  - Tray initialization failure logs a non-fatal notice and never prevents `unic-helper` from running, handling shortcuts, or showing Cue.
- **Upgrade & packaging transition**:
  - Update `desktopprocess` role constants, installation manifest (`unic-helper` SHA-256), split builds, and release packaging.
  - On first launch after upgrade, `unic-helper` / `unic-desktop` retires any legacy stale `tray` process/lock cleanly.
- **Lightweight mode boundary**:
  - In `desktop.mode = "lightweight"`, closing the main window still retires `unic-helper` and leaves only `unicd`. While `unic-helper` is not running, automatic Cue popups are inactive; `unic-desktop --cue-trigger` still works against `unicd` if invoked manually.

### 4. Ephemeral Standalone `Cue` (`--cue` and `--cue-trigger`)

- **On-demand mygo process (`unic-desktop --cue`)**:
  - Not resident in the background. `unic-helper` spawns `unic-desktop --cue` when `cue.updated` arrives, using the existing profile-scoped role lock and private IPC.
  - If a newer `cue.updated` arrives while Cue is already visible, the running Cue refreshes in place (smooth pulse) and resets its countdown without restarting the process.
  - On countdown completion, close button / `Esc`, `cue.cleared` event, or action execution, Cue exits immediately, releasing all window and GPU memory.
- **Visual and interaction specification** ([`prototype/cue.html`](../../../prototype/cue.html)):
  - Floating Pill (full-radius capsule, ~44 DIP height) anchored at bottom-center of the active display, non-activating (never steals keyboard focus from the foreground application).
  - Displays **action titles only** (no clipboard content text or URL).
  - Layout: Accent primary button (`--accent-500` fill, `--accent-600` hover, white label, inline shortcut badge) + hairline vertical divider + up to 2 side-by-side ghost secondary buttons + circular close button with outer SVG countdown ring.
  - Pointer hover pauses the countdown locally; leaving resumes it.
- **Shortcut and trigger decoupling**:
  - **Ephemeral Cue shortcut (default `Space`, active only while Cue is visible)**:
    - Configured via `desktop.cue.shortcut` (default `"Space"`, user-configurable to any key or modifier combo, or `""` to disable keyboard triggering).
    - Because it is an ephemeral, Cue-scoped binding rather than a permanent global shortcut, `unic-helper` **never** registers `Space` while idle. It registers the shortcut only when `cue.updated` makes Cue visible, and **immediately unregisters** it upon `cue.cleared`, countdown expiry, trigger, dismiss, or `unic-helper` exit.
    - If dynamic registration is unavailable on the current session (e.g., Wayland compositors without dynamic global-shortcut registration, or missing OS permission), Cue remains clickable and never fails to display.
  - **Public command (`unic-desktop --cue-trigger`)**: Parallel to `unic-desktop --quick-panel` ([0033](0033-standalone-quick-panel.md)) for Wayland compositors / custom keybinders without dynamic hotkeys. Calls `POST /v1/cue/trigger`, executes the returned host intent (`open_url`) or `PostActions` in the graphical session, and exits (clean no-op when no Cue is active).
- **Host intent execution**: `open_url` is always executed by the graphical-session `unic-desktop` / `unic-helper` process that handled the trigger, never by `unicd`.

### 5. Configuration (`config.toml`)

```toml
[desktop.cue]
enabled = true
duration_ms = 5000 # 2000..15000
shortcut = "Space" # ephemeral while Cue is visible; "" disables shortcut trigger
```

## Trade-offs

| Approach | Consequence |
|---|---|
| Keep Cue inside `tray` as-is | Breaks on trayless Linux desktops and conflates session orchestration with tray icon availability. |
| Have `unicd` directly spawn `unic-desktop --cue` | Eliminates any desktop background process in lightweight mode, but reverses the Desktop → `unicd` dependency and is fragile when `unicd` lacks Linux graphical session variables (`WAYLAND_DISPLAY` / `DISPLAY`). |
| Rename `unic-tray` → `unic-helper` (tray icon optional) + ephemeral `unic-desktop --cue` | Preserves strictly UI-free `unicd` and clean graphical-session ownership, works on trayless Linux desktops, and keeps Cue zero-cost when idle. |

Choose the third approach.

## Acceptance

1. **Plugin contract & security**: Verify `cue` placement and `[actions.cue]` validation, zero plugin invocation on non-matching or non-persisted (`Persist=false`) items, deterministic priority/order sorting and 3-action cap, `open_url` scheme/length/control-char validation (rejecting `javascript:`, `file:`, custom schemes, double calls), and that `open_url` creates no history item and never logs URLs.
2. **Service slot & concurrency**: Verify single-slot replacement, TTL expiry, privacy (no content/URL in `cue.updated` or logs), stale `cue_id` rejection, and atomic single-execution under concurrent click + shortcut triggers.
3. **`unic-helper` & trayless Linux**: Verify `unic-helper` starts and delivers Cue cleanly when no system tray host is available, retires legacy `tray` processes on upgrade, and verify `unic-desktop --cue-trigger` triggers the active slot (and no-ops when idle) without a global shortcut daemon.
4. **Ephemeral Cue lifecycle**: Verify `unic-desktop --cue` spawns on demand, refreshes in place on rapid updates, pauses countdown on hover, never steals focus, executes `builtin.openurl` on click or shortcut (plus a secondary action), and exits cleanly leaving zero lingering Cue processes.
