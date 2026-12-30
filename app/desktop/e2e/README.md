# Desktop end-to-end acceptance

## One entry

```sh
make desktop-e2e
```

Run from the repository root. The command executes the registered native-window, production-process and software-view cases. It prints one `index.html` path under `.build/desktop-e2e/<run-id>/`. Open that report to inspect every case, assertion, screenshot and recording. A selected case failing or not executing makes the command fail.

```sh
make desktop-e2e-list
make desktop-e2e-list SUITE=smoke
make desktop-e2e-doctor
make desktop-e2e CASE=history-search-copy
make desktop-e2e SUITE=smoke
make desktop-e2e SUITE=smoke SHARD=1/4
make desktop-e2e SHARD=1/6
```

`SHARD=index/count` selects one disjoint partition of eligible cases using the checked-in [timing baseline](timings.json). `SUITE=smoke` selects the curated smoke subset (`audit-perf-view`, `boardui-production-migration`, `desktop-native-processes`, `desktop-owned-service`, `desktop-processes`, `external-sync-workflow`, `history-search-copy`, `i18n`, `production-boundary`, `search-contract`, `setup-onboarding`, `standalone-quick-panel-lifecycle`, `startup-lifecycle`), and `INCLUDE_CASES=a,b` adds extra isolated cases to that smoke run. Preview an exact selection with `python3 app/desktop/e2e/run.py list --shard 1/6` or `python3 app/desktop/e2e/run.py list --suite smoke --shard 1/4`. Run every shard for complete coverage. Do not combine `CASE` with `SHARD`, `SUITE=smoke` or `INCLUDE_CASES`.

For changes under `app/desktop/` or `tools/ci/`, PR checks validate the catalogue without executing Desktop cases. Run affected cases locally before submission. [Full checks](../../../docs/architecture/releases.md#ten-merged-prs) runs smoke plus affected isolated cases in four shards with a twenty-minute limit per job. The nightly workflow (`desktop-e2e-nightly.yml`) runs six-shard isolated acceptance, timing analysis and cross-platform native acceptance. It also supports manual dispatch.

[CASES.md](CASES.md) is generated from `cases/*.txtar`. Each case states its purpose, actions, expected result, forbidden result and evidence mode. Developers do not set individual `UNIC_*` switches or assemble receipt paths. All 25 prior Desktop acceptance entries are migrated. Original test files, switches and standalone entries are removed. See the [migration map](MIGRATION.md). UI Kit component checks remain outside the Desktop E2E catalogue.

Run `make desktop-e2e CASE=nearby-pairing` on a multicast-capable LAN with no other pairing windows open. This explicit case advertises two temporary local profiles. It uses software-rendered Desktop windows and production services. It is excluded from automatic isolated and guest suites.

On Windows the case first opens, closes and reopens Nearby through the local
API of a separate unpaired service. Keep the DNS Client service running.
The driver checks a four-digit label and UDP 5353 ownership by that child
while the window is open. It checks release on close. The two subsequent
Desktop profiles still have to discover each other and approve separately.
A process run cannot establish installed UI or physical-device behavior.

## What the evidence proves

The native case starts the real mygo desktop composition and production service, with a test-only automation plugin and directory clipboard. It submits history through the service, interacts with the running window, checks search results and verifies the full copied text at the directory clipboard. It records continuously sampled window-content frames with actual capture timestamps. It does not assemble a movie from selected checkpoint screenshots. When the window changes size, the recorder centers original-scale frames on a fixed canvas sized to the largest captured window; it does not discard the later history frames.

Capture uses mygo `Window.CapturePage`. This captures the running window's rendered content, including the current view state. It excludes window-manager decorations and desktop compositing. Input is app-scoped automation rather than physical input. System clipboard, global shortcut delivery, OS focus restoration and cross-application paste remain explicitly NOT_RUN. Process cases retain JSON assertions. View cases retain software-rendered PNG checkpoints, including failing subcases. They do not open native windows or produce a continuous recording. The three `gui-*` cases cover the retained legacy GUI view; they do not establish coverage of the active desktop composition.

The `desktop_e2e` build tag adds automation, a unique application identity and an isolated directory clipboard. The `unic_e2e` build tag lets the service resolve Downloads inside the runner-owned directory. The native managed-cache scenario uses the same fixture hook to exercise existing managed data. Release builds keep the production clipboard and Downloads implementations. Native setup cases additionally use a build-tagged source adapter that discovers only the runner-owned v1 fixture and returns unavailable system credentials. The real passphrase fallback and importer remain active; no personal credential store is accessed. Tests disable telemetry, sync, global shortcut registration and login-startup intent.

## Resize replay

Run `python3 -B app/desktop/e2e/run.py run --case sidebar-collapse --out .artifacts/resize-replay`
with a fresh output directory. This isolated view case opens History and
Settings in the software tester. It exercises manual motion, selects Files
with Follow pointer, crosses both automatic transitions in both directions,
reverses rapidly and oscillates by one DIP. It checks scrolling at 600 × 480
and verifies that dismissing a temporary drawer preserves a manual hide.

Match `resize.json` entries to `resize-001.png` onwards in order. The trace
includes viewport, workspace, group, media, controls, docking, Files
selection, focus and wrapping. `minimum.png`, `minimum-scrolled.png` and
`manual-drawer.png` show the additional interactions. Check the result,
source digest and `SHA256SUMS` in the report. For the registered scenes,
the Copy Feedback preview and Floating Stack cards in both themes, all
six locales and both device scales run
`UNIC_DESIGNSPEC_FULL=1 go test -count=1 -run '^TestDesignSpec|^TestFloatingStackGridReflow$' ./app/desktop/internal/desktopui ./app/desktop/internal/desktopui/panel`.
Set `UNIC_DESIGNSPEC_SHOT_DIR` to retain the matrix images. The separate
`TestFeedbackPlayerSurvivesResize` compares animated pixels after a resize
round trip with a fixed-width run at the same playback time. These checks
cover software layout only. Native decorations require a separate platform run.

## Explicit disposable-guest acceptance

Cases declaring `Environment: disposable-guest` are opt-in. Ordinary runs and CI shards select the isolated catalogue; the report retains guest-only cases as NOT_RUN. `list` and the generated catalogue include both environments. An explicit guest case without `GUEST=<VM UUID>` fails preflight. Guest preflight requires Linux Wayland, a recognized VM and no running user SPICE clipboard agent. A locked native session fails before startup. Native cases request standard session-bus idle inhibition where available. Guest cases require that request to succeed. Cleanup releases the connection. Tests never unlock a session or change lock settings.

The `system-clipboard` case uses the actual production board. It explicitly initializes its private profile through `unic migrate --initialize-empty` with a private XDG discovery directory. It verifies startup baseline exclusion, real Chinese text capture, exact history application and no echo. The separate `system-clipboard-target` case opens a standalone GNOME Text Editor with private XDG configuration, pastes through physical guest input, reads the exact inserted text through AT-SPI and checks saved document bytes against an exact fixture including GtkSourceView's default trailing newline. KDE Spectacle captures the active guest target window, and AT-SPI rechecks its focus. `target-content.txt` and `target-receipt.json` bind the receiving application's content. Key delivery alone cannot pass the target assertion.

`system-clipboard-formats` checks external HTML/PNG/file offers, exact stored and restored payloads, physical Enter and no echo. KDE's additional text alternative must match an external read. `system-clipboard-receive` uses two approved production services but only one native clipboard. `system-wayland-panel` checks automatic-paste refusal, Copy and Escape. `system-window-lifecycle` requires tray capture after the GUI process exits; `system-second-launch` independently checks GUI process recreation without replacing the service. Passing the latter cannot override a background-capture failure. The recorder pauses while no GUI process exists and resumes with the recreated window; actual frame timestamps retain that gap. `system-managed-cleanup` checks a real received-file URI, excluded tags, native clipboard holders, reclamation and preserved user-owned source files. `system-offline-backlog` replaces a normal owner with a task-owned standalone service, receives offline history, then reopens Desktop, verifies reuse of that service and tests a fresh delivery. The harness releases its standalone service after the assertions. It refreshes restarted peer endpoints with real tickets because test profiles disable rendezvous. `system-linux-ui-light` and `system-linux-ui-dark` retain the actual Linux skin in a narrow native window; semantic Chinese field values do not prove IME input.

For a QEMU VM registered in UTM, run the host-side input adapter after exporting the reviewed source and installing the repository Go toolchain and existing dependencies in an owned guest workspace:

```sh
python3 app/desktop/e2e/utm.py --host <SSH-alias> --guest <UTM-UUID> \
  --workspace /var/tmp/<owned-task> --out .build/<new-control-receipt>
```

The workspace contains `source/`, `go/bin/`, `go-cache/`, `go-mod/` and `gopath/`. The adapter uses the current guest desktop environment and invokes `make desktop-e2e`; it does not replace the canonical runner. Each physical input request has a unique identity. The adapter sends only supported UTM guest scan codes and acknowledges each request once. An unknown result is never replayed. Enter requires the owned Desktop window to have OS focus. Paste and Save require the exact standalone editor process to own focus. Keep guest/host clipboard sharing disabled until owned clipboard providers exit. Restore previous sharing and VM states after the run.

System clipboard and target insertion verdicts are reported separately. A passing format roundtrip does not prove receiver rendering/insertion. A headless peer does not prove two-desktop synchronization. Global portal approval, supported-platform target races, IME and OS decorations require their own native evidence.

## Run structure

```text
<run-id>/
  index.html                 one report for the run
  manifest.json              aggregate verdict, source/binary identity and cleanup
  CASES.md                   catalogue from the frozen source
  SHA256SUMS                 checksums of retained evidence
  cases/<case-id>/
    result.json              assertions, steps, times, verdict and cleanup
    01-started.png           native-window checkpoints, when applicable
    recording.mp4            continuous native-window-content recording
    recording-frames.json    actual frame capture times; temporary raw frames are deleted
    scenario-receipt.json    detailed scenario receipt, when applicable
    view-*.png               software-view checkpoints, for view cases
```

Source, binaries, profiles, raw logs and intermediate frames live in a private temporary directory. The runner freezes source before building and verifies that snapshot again before deleting it. Edits to the developer checkout do not change a running acceptance. The runner retains failure screenshots/recording when the window remains capturable. Cleanup failure fails acceptance. Existing output directories are rejected, so an older result cannot masquerade as a new run.

## Requirements

Use the repository Go toolchain, Python 3.10+, ffmpeg and ffprobe. Native cases need a logged-in desktop session. On Linux, install mygo's native GTK and tray indicator runtime dependencies and use a real display or `xvfb-run`. CI supplies Xvfb; that proves native window operation in a virtual display, not physical desktop policy.

The ordinary runner opens only test-owned windows with synthetic content and a unique profile. It never reads or replaces the user's system clipboard. Explicit guest cases use the task-owned guest clipboard under the requirements above. Do not run two native Desktop acceptance commands against the same physical desktop concurrently.

The batch smoke and nightly workflows use the same Ubuntu dependency installer. They share a package cache for matching hosted images. On a miss the installer limits downloads separately for each mirror, tries the GitHub runner’s Azure mirror first, and installs the downloaded packages before starting the tests.

Recording requires an available H.264 encoder. The recorder uses `libx264`, or `libopenh264` when the distribution supplies it. These software encoders require no optional video drivers. Each native result records the selected encoder. Recording failure is appended to the original scenario failure.

## Add a case

1. Write the failure inventory and expected user behavior before changing production code.
2. Add `cases/<lowercase-id>.txtar` with all six headers: Case, Mode, Purpose, Steps, Expected and Forbidden. Use English documentation.
3. Use `Mode: native` for real-window UI cases. `start` creates the private desktop/service and starts continuous recording. Use `Mode: process` for production-process scenarios and `Mode: view` for software-rendered view scenarios.
4. Add semantic UI actions and observable assertions. Match roles and labels from the native accessibility tree. Labels are exact by default; prefix a label with `~` for a Go regular expression when a preview is intentionally variable. Ambiguous action targets fail.
5. Add named `screenshot` checkpoints. A native case without screenshots, a playable recording, a window or assertions cannot pass.
6. Regenerate the catalogue and execute the case:

   ```sh
   python3 app/desktop/e2e/run.py catalog --update
   make desktop-e2e CASE=<lowercase-id>
   ```

7. Inspect the report and run `make desktop-e2e` before considering the change accepted. The ordinary Go test command checks catalogue freshness, but skips the explicit acceptance run.

### Runtime budget

- Give each case one independently reproducible scenario. Split expensive combinations into independently runnable groups when the scenarios allow it. Preserve all assertions and required evidence, including screenshots, native recordings and cleanup checks. Measure the groups together and account for repeated setup and cleanup when comparing the split with the original case.
- Check new and changed cases against their measured durations in hosted nightly CI (`desktop-e2e-nightly.yml`). Use the per-case timeline in the existing report. Flag cases that reach two minutes. At three minutes, review opportunities to split the scenario or remove duplicated setup. If the scenario must run as one case, record the reason and measured duration in the PR. If runner variance may explain a single slow measurement, retain the first report and repeat the measurement within a stated limit before deciding.
- Aim for 10–12 minutes of elapsed wall-clock time for the complete six-shard Desktop E2E run in nightly CI, and under 8 minutes for the four-shard batch smoke run. When balancing shards by duration, use a conservative estimate from comparable cases for each new case. The nightly timing job reports the slowest measured case and shard. Compare hosted job elapsed times when checking the 10–12 minute target, since the timing job reports runner time.
- Refresh `timings.json` from a successful hosted nightly or dispatched `desktop-e2e-nightly.yml` run when cases change or the timing report shows imbalance. Download `desktop-e2e-timing-baseline`, review its source SHA and per-case durations, then commit its `timings.json` in the next change. The initial baseline uses the last timed step in each verified case report. Later baselines use elapsed time through case cleanup.

### Native commands

| Command | Meaning |
|---|---|
| `start` | Start an owned native desktop with completed setup, real service and recording. |
| `start-setup complete\|partial` | Start a fresh native setup with an isolated encrypted v1 source; recording starts before service startup. |
| `observe <seconds>` | Keep recording the current live state for 1–5 seconds for human review. |
| `service-absent` | Assert that setup has not started a service. |
| `history-count <expected>` | Assert the exact migrated-history count through production IPC. |
| `submit <id> <text>` | Seed synthetic history through the production service. |
| `ui-wait <role> <label> [seconds]` | Require a stable matching accessible element; optional timeout is 1–120 seconds (default 20). |
| `ui-idle` | Require the native window to settle; future timers are checked separately by `event-wakeup`. |
| `ui-absent <role> <label>` | Require stable absence of matching elements. |
| `ui-click <role> <label>` | Click the unique match through app-scoped window input. If its bounds are empty or a scroll ancestor clips its center, approach it with the pointer and recheck the same role and label in the same parent. A sidebar row must also retain its ID and clear the activity rail. Use the current center for one click within the existing preparation deadline. |
| `ui-enabled <role> <label>` | Wait until the matching live control is enabled before acting. |
| `ui-set <role> <label> <text>` | Set the unique matching input through its accessibility action. |
| `ui-key <accelerator>` | Send a key to the owned window, not the global desktop. |
| `board-equals <text>` | Require exact text at the test directory clipboard. |
| `screenshot <name>` | Save a validated window-content PNG checkpoint. |
| `windows-frame <name> <custom\|system> [capture\|maximized\|restored\|minimized\|drag-resize]` | Capture the complete owned OS frame and assert its geometry. `minimized` clicks the caption, checks IsIconic and restores under the recording lock. Physical `drag-resize` additionally requires explicit guest authorization. |

Built-in plugin cases also use read-only `config-equals <path> <json-value>`, `restart-required <key>` and `restart-clear` assertions. `plugin-probe <kind> <disposition-or-error>` submits synthetic content to the real Engine. `connect-policy-peer` starts a second owned production service and pairs it with exact fingerprint/revision approvals; `stop-policy-peer` stops that service. `plugin-auto-probe <file|multi-file|directory> <auto_file_too_large|queued>` observes content through the private directory clipboard and checks receiver-side absence or matching payload SHA-256 values. A blocked copy requires fresh local history, a matching audit reason, 1.5 seconds without receiver changes and a subsequently delivered text barrier. The multi-file and directory block fixtures contain two sparse files of 50 MiB plus one byte each. Each file fits the 100 MiB limit individually. `processor-probe <enabled|disabled>` checks new history tags and available text Actions. `restart-desktop` quits the owned Desktop through its actual Quit shortcut, waits for its service to stop, and reopens the same profile without rewriting configuration. Recording pauses across the quit/reopen gap; all sampled window frames remain in the continuous recording with their capture times.

The `acceptance <package> <case-id>` command dispatches a package-local scenario through `TestDesktopAcceptance`. Allowed package keys are `desktopui`, `panelui`, `auditui`, `quickpanel`, `gui`, `startup`, `boardui` and `desktopkit`. Use `panelui` for Quick Panel view scenarios and `quickpanel` for its platform controller. The main registry keeps scenarios that exercise both openings against one service. Scenario functions preserve private view access without exposing test APIs in the product. Register a function in that package's `acceptance_test.go` and a matching txtar case. Preflight rejects any registry/catalogue mismatch. The runner validates Go JSON events; skipped, missing or failing subcases fail acceptance. View cases must emit decodable screenshots.

Existing assertions were migrated into scenario functions, rather than duplicated behind a second test entry. Ordinary `go test` checks catalogue freshness and skips the explicit acceptance registries. Detailed measurements and subcase results appear in the unified report.

The [Desktop E2E contract](../../../docs/contracts/desktop-e2e-contract.md) defines evidence and isolation requirements.

### Tray style parity

`make desktop-e2e CASE=tray-icon-settings` drives the real settings composition through the software tester, production unicd/CLI processes and the production configuration watcher. It observes generated PNGs at the tray image API boundary and verifies both styles, persistence, immediate delivery, invalid-value rejection, duplicate suppression, repaint and failed-delivery retry. It opens no native window. Its receipt does not establish OS-tray visibility, native menu preservation or actual theme notification delivery.

### Independent Desktop processes

The single-case replay for `desktop-processes` also runs
`desktop-owned-service` to retain owned-service recovery coverage.
The smoke and nightly matrices schedule these two cases separately.
Use `make desktop-e2e CASE=desktop-owned-service` to isolate recovery.

`make desktop-e2e CASE=desktop-processes` executes the production Desktop entry
with a build-tagged nonvisual host. Tray, GUI, quick panel and unicd run in
separate OS processes. The case covers first-install setup gating, saved
lightweight and normal modes, repeated GUI termination and recreation, concurrent
activation, quick-panel persistence without a GUI, exact adapter writeback,
history echo suppression, foreign-profile and executable rejection, UI and
service crashes, tray recovery, and explicit ownership-aware shutdown. It also
refuses an active CLI-temporary service without replacing it.

Every control command runs through the same Desktop executable and private role
transport. The receipt records role PIDs, role-acquisition timestamps, launcher
timestamps, service generations and executable hashes. Role acquisition time is
not a kernel process creation timestamp. The canonical report binds the frozen
source and retained receipt through SHA256SUMS. Replay with the same case command.
Native tray visibility, global shortcut delivery, target focus and actual paste
insertion remain separate native acceptance requirements.

The older `startup-lifecycle` case now exercises the service lifecycle primitive
through its nonvisual owner fixture. Its service-only lightweight helper is not
the product's Desktop lightweight mode. Use `desktop-processes` for the product
launcher and process-role behavior.

`make desktop-e2e CASE=desktop-native-processes` exercises native GUI and panel
windows across separate OS processes. It opens the panel through private tray
IPC, sends app-scoped Copy, checks exact directory-board bytes, closes the GUI
process, and recreates a new GUI through tray IPC. The receipt records distinct
role PIDs, service generation and selected automation endpoints. Screenshots and
continuously sampled window-content recording remain required. Known periods
without a visible selected window pause capture and retain the real frame-time
gap. Cleanup observes current GUI, panel and tray process exit as well as private
endpoint removal. Windows binds process handles before Quit; the observer never
terminates a process. This case does not exercise a native tray click, global
shortcut delivery, physical input, OS paste insertion or the system clipboard.

Repeat `--case` to run specific cases in a single frozen snapshot. For
example, use `python3 -B app/desktop/e2e/run.py list --case audit-management --case sidebar-collapse`.
Each ID must be unique. Native recording, guest and system clipboard
requirements still apply to the entire selection.
