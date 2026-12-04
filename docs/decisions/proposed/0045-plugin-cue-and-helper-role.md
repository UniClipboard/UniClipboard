# 0045 · Action Cue, Host Quick Open, Extensible Action Contract, and `unic-helper` Role

- Status — Proposed (redesigned; previous prototype on `design/plugin-action-prompt` superseded prior to merge).
- Date — 2026-12-03.
- Platforms — macOS, Windows, and Linux (Wayland and X11); plugin contract is cross-platform.
- Related decisions — [Clipboard pipeline and plugins](0004-clipboard-pipeline-lua.md), [Headless CLI and Desktop integration](0015-headless-cli-and-desktop-integration.md), [Standalone Quick Panel](0033-standalone-quick-panel.md).
- Prototype — [`prototype/cue.html`](../../../prototype/cue.html) (Floating Pill layout with Accent primary button; UI design retained).
- Landing targets — [Action contract](../../contracts/clipboard-action-contract.md), [Plugin contract](../../contracts/plugin-contract.md), [RPC contract](../../contracts/plugin-rpc-contract.md), [Local service contract](../../contracts/local-service-contract.md), [Desktop runtime](../../architecture/desktop-runtime.md), [Pipeline architecture](../../architecture/pipeline.md).

## Context

Users frequently receive clipboard content from another device—such as a URL, a file, a tracking/issue identifier, or a snippet—and immediately want to perform a single follow-up operation without switching windows or opening History.

The initial prototype attempted to model OS file opening (`item_file`, `item_reveal`, `path_reveal`) and generic URL/app opening as a built-in plugin (`builtin.open`) over a generic `open` plugin effect, while requiring third-party Cue plugins to pair a `processor` (writing persistent tags) with an `action` limited to `commit_text` or `open`. In review, that split had two flaws:

1. **Wrong abstraction for built-in OS open**: Generic OS file opening and folder reveal are host capabilities, not meaningful plugin extension points. Exposing file/path open targets in the public plugin contract added surface area without enabling real third-party plugins, and left `builtin.open` with no natural plugin-level settings.
2. **High friction and narrow output for real third-party plugins**:
   - Requiring a `processor` + persistent history tag just to trigger a Cue on a regex pattern (e.g., `PROJ-123` Jira/Linear keys, tracking numbers, commit hashes) made simple Lua/Go plugins unnecessarily heavy and polluted history tags.
   - Supporting only `commit_text` (always creating a new history item) and `open` left no clean exit for side-effect Actions (e.g., saving a snippet to Notion, Flomo, Obsidian, or a Webhook and showing a brief confirmation toast without creating duplicate history).

Meanwhile, the **Cue UI design** (ephemeral Floating Pill, non-activating window, hover-paused countdown, ephemeral shortcut) and the **`unic-helper` desktop session role** (decoupling session orchestration from the optional system tray) remain sound and are retained.

## Decision

Separate **Host Built-in Quick Open** from the **Extensible Plugin Action Contract**, while letting both feed the same unified, 3-slot **Action Cue** surface coordinated by `unicd` and rendered by the ephemeral `--cue` UI.

### 1. Host Built-in Quick Open (Not a Plugin)

Generic OS open operations belong to the host, not the plugin contract:

- **No `builtin.open` / `builtin.openurl` plugin**: Remove `builtin.open` from the plugin registry and remove `item_file`, `item_reveal`, `path_reveal`, and app-scheme targets from the public plugin Action contract.
- **Six host-owned Quick Open types with independent toggles**:
  - Enabled by default:
    1. `url` — Open `http://` or `https://` URLs extracted from the first 64 KiB of plain text (`priority = 100`).
    2. `reveal` — Reveal received `files` or `directory` items in the OS file manager (`priority = 90`).
    3. `file` — Open safe received `files` with the OS default handler (`priority = 85`, subject to the host's blocked executable/script extension list).
  - Disabled by default (opt-in in Settings to avoid noise and accidental launches):
    4. `app` — Open allowlisted desktop app deep-link schemes (`vscode://`, `cursor://`, `obsidian://`, etc., maintained as a host security allowlist; `priority = 95`).
    5. `reveal_path` — Reveal an existing absolute local path copied as plain text (`priority = 80`).
    6. `email` — Compose email via `mailto:` for an email address in text (`priority = 75`).
- **Trigger origin & surfaces**:
  - Host Quick Open appears in Cue only for `remote_device` items by default (avoiding noise when copying links/files locally), while remaining available in History item context menus on Desktop and Mobile (where supported by the OS).
- **Security boundary**:
  - All URI validation, executable/script file extension blocking, path existence checks, and OS launcher invocation stay strictly in host code and execute only on explicit user trigger (click, shortcut, or menu selection).

### 2. Extensible Plugin Action & Cue Contract

Keep the plugin contract focused on capabilities third-party Go and Lua developers can genuinely build upon.

#### 2.1 Declarative Zero-Wake Cue Matching (Decoupled from `processor`)

Extend `plugin.ActionSpec` (and its `spec.toml`, Lua, and `plugin/rpc` wire equivalents) with backward-compatible optional fields:

```go
const (
    ActionPlacementCue = "cue"

    ActionEffectCommitText = "commit_text" // default when omitted
    ActionEffectOpenURL    = "open_url"
    ActionEffectNotify     = "notify"
)

type ActionSpec struct {
    ID          string         `json:"id" toml:"id"`
    Title       string         `json:"title" toml:"title"`
    Icon        string         `json:"icon,omitempty" toml:"icon"`
    Accepts     []string       `json:"accepts" toml:"accepts"`             // text, image, files (Lua: text only)
    Effect      string         `json:"effect,omitempty" toml:"effect"`     // commit_text | open_url | notify
    Placements  []string       `json:"placements" toml:"placements"`       // history.item_menu, history.toolbar, quick_panel, cue
    PostActions []string       `json:"post_actions,omitempty" toml:"post_actions"`
    Cue         *ActionCueSpec `json:"cue,omitempty" toml:"cue"`           // required iff Placements contains "cue"
    TimeoutMS   int64          `json:"timeout_ms,omitempty" toml:"timeout_ms"`
}

type ActionCueSpec struct {
    Origins  []string       `json:"origins" toml:"origins"`             // non-empty subset of local_system, remote_device, explicit, external
    Priority int            `json:"priority,omitempty" toml:"priority"` // bounded [-1000, 1000]; default 0
    Match    *ActionCueMatch `json:"match,omitempty" toml:"match"`      // zero-wake declarative predicates
}

type ActionCueMatch struct {
    RequiredTags []string `json:"required_tags,omitempty" toml:"required_tags"` // optional; keeps processor+tag compatibility
    Regex        string   `json:"regex,omitempty" toml:"regex"`                 // optional RE2 linear-time regex over first 64 KiB text
    MinBytes     int64    `json:"min_bytes,omitempty" toml:"min_bytes"`         // optional lower bound on payload size
    MaxBytes     int64    `json:"max_bytes,omitempty" toml:"max_bytes"`         // optional upper bound on payload size
    MIME         []string `json:"mime,omitempty" toml:"mime"`                   // optional exact MIME or prefix ("image/")
}
```

Validation and matching rules:
- **Backward compatibility**: Omitting `effect`, `icon`, and `cue` preserves 100% compatibility with existing Go and Lua plugins.
- **Static validation**:
  - `cue` is required iff `placements` includes `"cue"`.
  - `cue.origins` must be a non-empty unique subset of `{local_system, remote_device, explicit, external}` (`action` is excluded to prevent self-triggering loops).
  - For `text`-only Cue actions, `cue.match` must specify at least one narrowing predicate (`required_tags`, `regex`, `min_bytes`, or `max_bytes`) so a plugin cannot spam Cue on every arbitrary text copy; `image`/`files` Cue actions may match by `accepts` alone or further narrow via `mime` / size / `required_tags`.
  - `cue.match.regex` is compiled once at plugin registration using Go's linear-time RE2 engine (no backtracking / ReDoS), bounded in pattern length (≤ 512 bytes). Invalid patterns fail registration with `invalid_config`.
  - `icon`, when set, must be a recognized bundled glyph name; hosts fall back to the plugin's icon or a default glyph.
- **Zero-wake matching**: After a **persisted** history item commits (`Persist=false` items such as `builtin.security` blocks and deduplicated receipts never trigger Cue), Engine evaluates enabled `cue` Actions purely in memory against `Origin.Kind`, `Type`, persisted `Tags`, payload size, MIME, and pre-compiled RE2 regex (scanning at most the first 64 KiB of text). Unmatched plugins are never invoked.
- **Local-copy anti-spam gate**: Even when a plugin declares `"local_system"` in `cue.origins`, Engine suppresses `local_system` Cue triggers unless the user has enabled local-copy Cue triggering (globally via `desktop.cue.allow_local_copy` or per-plugin via `[plugins.instances."<id>"].cue_allow_local_copy`, both defaulting to `false`).

#### 2.2 Three Orthogonal Action Effects

Each `RunAction` invocation must supply **exactly one** result matching its declared `effect`:

| Effect | Plugin Call (Go / Lua) | Creates History? | Validation & Host Behavior | Typical Use Cases |
|---|---|---|---|---|
| `commit_text` (default) | `SetText(s)` / `ctx:set_text(s)` | Yes (`origin=action`) | Existing `commit_text` + `post_actions` (`copy`, `notify`, `present`, `select`, `none`). | Translate, format JSON, strip tracking params, Wenshushu share link. |
| `open_url` | `OpenURL(u)` / `ctx:open_url(u)` | No | Strict `http://`, `https://`, or `mailto:` only; valid UTF-8, ≤ 8 KiB, no whitespace/control chars. Returned synchronously in `ActionResult.Effect`; never logged or placed in Cue metadata. `post_actions` limited to `none` or `notify`. | Open Jira/Linear issue from key, track package, search error code, open GitHub PR/commit. |
| `notify` | `SetNotice(msg)` / `ctx:set_notice(msg)` | No | Valid UTF-8, non-empty, ≤ 256 bytes, single-line (no control chars). Returned synchronously in `ActionResult.Effect` for the host to display a lightweight toast; never persisted to history or logged. `post_actions` omitted or `["none"]`. | Save snippet to Notion / Flomo / Obsidian, post to Webhook, trigger external automation. |

Calling the wrong method for `effect`, calling neither, or calling more than once fails the invocation with `invalid_argument`. Automatic `captured`/`received` processing can never invoke `open_url` or side-effect Actions.

### 3. Unified Service Cue Slot & Ranking (`unicd` Stays UI-Free)

`unicd` remains strictly headless and acts as the single source of truth for the active Cue slot:

- **Unified ranking across host Quick Open and plugin Actions**:
  - When a persisted history item commits (and `desktop.cue.enabled == true`), `unicd` gathers:
    1. Enabled Host Quick Open candidates matching the item (subject to `desktop.quick_open.*` toggles and `remote_device` default).
    2. Enabled Plugin Cue Action candidates matched in memory by Engine (subject to the `local_system` anti-spam gate).
  - All candidates are sorted by `Priority` descending → plugin actions ahead of host Quick Open on ties (so domain-specific plugins such as a GitHub/Linear opener can take the primary button over generic "Open Webpage") → `plugins.order` → `Key` lexicographically.
  - At most **3 actions** are surfaced in Cue (1 primary + up to 2 secondary); remaining matches stay accessible in History / Quick Panel.
- **Single in-memory slot**:
  ```go
  type CueSlot struct {
      CueID       string          `json:"cue_id"`
      HistoryID   HistoryID       `json:"history_id"`
      Actions     []CueActionItem `json:"actions"` // 1..3 items; Actions[0] is primary
      ExpiresAtMs int64           `json:"expires_at_ms"`
  }
  type CueActionItem struct {
      Key      string `json:"key"`                 // "host.open/<type>" or "<plugin_id>/<action_id>"
      Kind     string `json:"kind"`                // "host_open" | "plugin_action"
      PluginID string `json:"plugin_id,omitempty"` // empty for host_open
      Title    string `json:"title"`
      Icon     string `json:"icon,omitempty"`
  }
  ```
- **Privacy**: `CueSlot` and `/v1/events` (`cue.updated`, `cue.cleared`) contain only action metadata—never clipboard text, URLs, notices, or local paths.
- **Local HTTP API**:
  - `GET /v1/cue` — returns the active `CueSlot` (or empty if none/expired).
  - `POST /v1/cue/{cue_id}/dismiss` — dismisses the matching slot (idempotent no-op if already cleared/superseded).
  - `POST /v1/cue/trigger` — body `{cue_id?, action_key?, request_id}`:
    - Atomically consumes the slot before execution (preventing duplicate execution from concurrent click + shortcut).
    - If `Kind == "host_open"`, resolves and validates the target on demand from the history item and returns the validated host-open effect synchronously.
    - If `Kind == "plugin_action"`, invokes `Engine.RunAction` and returns `ActionResult` (carrying `commit_text`, `open_url`, or `notify` outcome).

### 4. Desktop Session Agent (`unic-helper`) and Ephemeral Cue UI (Retained)

The validated Desktop session architecture and Cue UI design from the initial prototype are retained:

- **`unic-helper` role**:
  - Lightweight, **windowless, zero-GPU-context** desktop session agent inside the single `unic-desktop` executable.
  - Subscribes to `unicd` `/v1/events`, manages platform global shortcuts and the ephemeral Cue shortcut, spawns/refreshes on-demand UI roles (`--cue`, `gui`, `quick-panel`), and hosts the platform clipboard adapter where applicable.
  - System tray icon is optional (`desktop.tray`), degrading cleanly on trayless Linux compositors (niri, Sway, Hyprland).
  - In `desktop.mode = "lightweight"`, closing the main window retires `unic-helper` and leaves only `unicd`; manual `unic-desktop --cue-trigger` still works against `unicd`.
- **Ephemeral standalone Cue (`unic-desktop --cue`)**:
  - Spawned on demand when `cue.updated` arrives, refreshed in place on newer updates, and exits immediately upon countdown expiry, click, `Esc`/close, or `cue.cleared` (zero resident GPU/window memory when idle).
  - Visual & interaction spec ([`prototype/cue.html`](../../../prototype/cue.html)): non-activating Floating Pill (~44 DIP height, bottom-center), action titles only (no clipboard content), Accent primary button with shortcut badge + hairline divider + up to 2 ghost secondary buttons + circular close button with countdown ring; hover pauses countdown.
- **Ephemeral Cue shortcut & `--cue-trigger`**:
  - Default `"Space"` (`desktop.cue.shortcut`, configurable or `""` to disable), dynamically registered strictly while Cue is visible and unregistered immediately on clear/dismiss/trigger/exit.
  - Public command `unic-desktop --cue-trigger` calls `POST /v1/cue/trigger` and executes the returned host effect (`host_open`, `open_url`, `notify` toast, or `commit_text` `PostActions`) in the graphical session.

### 5. Configuration (`config.toml`)

```toml
[desktop.cue]
enabled = true
duration_ms = 5000        # 2000..15000
shortcut = "Space"        # ephemeral while Cue is visible; "" disables shortcut trigger
allow_local_copy = false  # global opt-in for plugin Cue triggers on local_system copies

[desktop.quick_open]
url = true
reveal = true
file = true
app = false
reveal_path = false
email = false

# Optional per-plugin override for local-copy Cue triggers:
# [plugins.instances."example.jira"]
# cue_allow_local_copy = true
```

## Trade-offs

| Approach | Consequence |
|---|---|
| Keep `builtin.open` as a plugin and expose OS file/reveal targets in the public plugin contract | Bloats the plugin contract with OS-specific primitives third-party plugins never use; leaves `builtin.open` without meaningful plugin settings. |
| Require `processor` + persistent tags for every Cue plugin | Forces simple domain-specific plugins (e.g., 20-line Lua regex opener) to implement two capabilities and pollute history tags. |
| Separate Host Quick Open (with per-type toggles) from a clean Plugin Action Contract (zero-wake RE2/MIME/size/tag matching + `commit_text` / `open_url` / `notify`) | Keeps host OS safety and per-type noise controls clean, while letting third-party Go/Lua plugins build real Cue workflows with minimal boilerplate and zero idle wakeups. |

Choose the third approach.

## Acceptance

1. **Host Quick Open & settings**: Verify `builtin.open` is absent from the plugin registry; verify each of the 6 `desktop.quick_open.*` toggles controls Cue and History menu availability with the specified defaults (`url`/`reveal`/`file` on; `app`/`reveal_path`/`email` off); verify blocked executable extensions and invalid URIs/paths are rejected by host validation.
2. **Declarative zero-wake matching & anti-spam**: Verify `cue.match` static validation (RE2 compile bounds, non-empty narrowing predicate for `text`, `action` origin rejected); verify non-matching and `Persist=false` items never invoke plugins; verify `local_system` Cue triggers are suppressed by default and activate only when allowed by global or per-plugin config.
3. **Three orthogonal effects**: Verify `commit_text`, `open_url` (strict `http`/`https`/`mailto` only, no history created, URL never logged), and `notify` (≤ 256 bytes single-line UTF-8, no history created, toast delivered to caller, never logged) across both Go RPC and Lua plugins—including a minimal Lua plugin using regex + `open_url` (no `processor`) and a plugin using `notify`.
4. **Unified 3-slot ranking & concurrency**: Verify a higher-priority plugin action (`priority > 100`) takes the primary Cue button ahead of Host Quick Open `url` (`priority = 100`); verify single-slot replacement, TTL expiry, stale `cue_id` rejection, and atomic single execution under concurrent click + shortcut triggers.
5. **`unic-helper` & ephemeral Cue UI**: Verify `unic-helper` operates on trayless Linux, `unic-desktop --cue` matches [`prototype/cue.html`](../../../prototype/cue.html), pauses countdown on hover, never steals focus, and exits cleanly with zero lingering processes.
