---
paths:
  - app/service
  - app/desktop/cmd/unic-desktop
  - app/desktop/cmd/unic-helper
  - app/desktop/internal/desktophost
  - app/desktop/internal/helper
  - internal/localapi
  - internal/engine/extapi
  - internal/engine/exttoken
  - internal/localcontent
  - internal/localconfig
  - internal/downloadproxy
  - internal/cloudauth
  - internal/relayclient
  - internal/localpaths
  - internal/logarchive
  - internal/pluginlifetime
  - internal/releaseinfo
  - internal/servicelifecycle
  - internal/servicelaunch
  - internal/serviceautostart
  - app/desktop/internal/lifecycle
  - app/desktop/internal/desktopprocess
  - app/desktop/internal/setupflow
  - app/desktop/internal/setupui
  - app/desktop/internal/quickpanel
  - internal/localcontent
  - internal/clipboardintegration
  - internal/nativeboard
  - internal/waylandwire
  - internal/webtransfer
  - internal/tcnet/ephemeral.go
  - engine/api/transfers.go
  - engine/internal/plugins/lifetime.go
  - engine/transfers.go
  - engine/internal/receive/transfer.go
  - e2e/headless
  - e2e/testderp
  - e2e/cli
  - e2e/webinterop
  - tools/package
---
# Headless service and desktop integration

On Linux, macOS and Windows, the service schedules idle Go heap reclamation
after transfers, device events, history changes, history searches and audit
queries. After 20 quiet seconds it checks process memory using Linux PSS
(RSS if PSS is unavailable), macOS physical footprint or Windows private
working set. It starts reclamation at 24,000,000 bytes and waits 25 seconds
before handling a new request to reclaim. An initial GC lets idle
pooled buffers expire during the collection in `debug.FreeOSMemory`. The service also calls `libc.MemTrim`
to return empty SQLite allocator pages where supported. It can
retry once five seconds later if the footprint is still at least 25,000,000
bytes. The service checks for active sends and receives, pending submissions,
and performance history reads before reclaiming. It uses a Go GC percentage
of 15 unless the environment supplies `GOGC`. The service leaves `GOMAXPROCS`
under Go runtime and environment control.

`BENCH_HEAP_TIMING=1` enables [paired benchmark diagnostics](desktop-benchmark.md)
on standard error. The service samples heap and footprint counters when
activity resets the timer, the timer fires, reclamation is deferred because
the service is busy, or trimming finishes. The option is off by default.
A `tick` can end without a `busy` or `trim` record if the footprint reading
is unavailable or falls below the threshold for that attempt.

All programs expose `--version --json` before configuration and host initialization. Versioned CLI packaging and npm channels follow the [release architecture](releases.md).

## Current implementation

The private plugin management endpoint checks configured and running instances before and after calling Engine. It never exposes the plugin process directly.

The product has four runtime programs and two development distributions.
`unic` is a command-line client. `unicd` is the Engine owner and local service.
Desktop uses `unic-helper` for the resident role and `unic-desktop` for the launcher and on-demand GUI, Quick Panel, standalone Cue, Stack and Update roles. On Linux each role sets its process/thread name via `PR_SET_NAME` (`unic-helper`, `unic-gui`, `unic-panel`, `unic-cue`, `unic-stack`, or `unic-update`) without changing `/proc/<pid>/exe`. Helper owns the optional tray, shortcuts, notifications and native Cue window. A standalone Cue remains available without Helper. `unicd` runs independently and contains no UI toolkit.
The headless distribution includes `unic` and `unicd`.
CI compiles the production race binaries, tagged CLI fixtures and test
executables in a separate job. After checking the source, toolchain and
SHA-256 manifest, it supplies `UNIC_HEADLESS_RACE_BIN` for private copies
and `UNIC_E2E_BIN` for CLI fixtures. Local runs build from source by default.
The desktop distribution includes those same binary files plus `unic-desktop`, `unic-helper` and the signed pairing receipt.
Both archives expose `uniclip` as an alias of `unic`.
Production Desktop staging copies an accepted exact CLI pair into an application-private directory. Its format constructors and remaining release gates are described in [releases](../contracts/release-desktop-contract.md#desktop-staging-and-package-definitions).
On macOS/Linux, `uniclip` is a relative symbolic link to the sibling `unic` file; tar preserves the link.
On Windows, `uniclip.cmd` invokes the sibling `unic.exe` and preserves arguments and its exit code without requiring symbolic-link privileges.
The packaging manifest records the alias separately from executable hashes. Moving an extracted installation keeps the alias valid.
Neither headless program imports the desktop application or a UI toolkit, directly or transitively. Desktop packages must lock a CLI artifact containing the local desktop clipboard API described below.

`unicd --version --json` reports the compiled sync compatibility version
without opening a profile. `unic status` renders the Engine's version guidance
for paired devices and shows the observation time for cached reminders.

```text
unic ------------------- local IPC -- unicd -- Engine / history / plugins / network
                                          +-- opt-in native clipboard adapter
                                          +-- Desktop update checks and selection
unic-helper --role helper --- local IPC --+
      +-- shortcut / menu / notifications
unic-desktop --role gui --- local IPC --+
unic-desktop --role update -- local IPC -+
unic-desktop --quick-panel / --role quick-panel --+
      +-- target checks / focus / paste
```

The service accepts explicit text, PNG and file-reference submissions without a clipboard observation epoch.
For local submissions with a known body length between 64 KiB and 96 MiB,
the JSON decoder reads the first value directly from a sized buffer. Smaller
and chunked submissions retain streaming input. Built-in automatic clipboard
capture imports content in process without this submission endpoint.
The [submission cache](../../app/service/internal/host/submissions.go) includes the target `device_ids` in the request digest. While the request ID is cached, reusing it with different targets returns a conflict.
Directory snapshot export runs in the CLI and reconstructs independently owned roots under `rN/<original-name>`. It validates manifest bounds and member hashes, preserves empty directories and rejects existing root containers. Failed exports roll back only their newly created containers. See the [directory export contract](../contracts/directory-contract.md#cli-snapshot-export).
History metadata carries the first creation, latest occurrence and latest successful restore independently. The CLI shows the occurrence in its history time column.
Incoming content remains readable through history or the bounded transient Received list.
The service also exposes stored history annotations, their assets and explicit enrichment requests through the [local service contract](../contracts/local-service-plugins-contract.md#history-annotations-and-enrichment).
Clipboard ability does not filter headless content reception.
An Action creates a new item and applies it only when explicitly requested.
History restore continues to respect `sync.on_restore`.
The explicit [image copy endpoint](../contracts/local-service-contract.md)
requires a live clipboard adapter. It takes a history ID and applies the
verified single file locally. Headless receipt and export stay independent
of this command.

### Native clipboard observation

Desktop and the Linux or FreeBSD CLI share the daemon's
clipboard adapter. Unless given `--no-clipboard`, CLI start and restart
detect local X11 and supported Linux Wayland sessions. SSH and forwarded
displays are excluded. The CLI sends the service
identity and display over the private socket. The daemon verifies both
before opening the adapter. FreeBSD shares the Linux X11 selection code
and leaves the source application unset. CLI clients never open X11.

After the client enables the clipboard over the private socket, the built-in
adapter calls the daemon's HTTP handlers in process. This keeps observation
and lease release independent of socket failures while preserving adapter
session checks, request limits and cancellation on daemon shutdown.
External adapters continue to use the private socket.

For uncompressed 24-bit Windows CF_DIB images with a 40-byte header, the
adapter checks the padded row length and decodes directly from locked clipboard
memory with a synthetic BMP file header. It releases the clipboard before
encoding the owned pixels as PNG. Encoded image offers still take precedence.

The built-in adapter subscribes to the service event stream before the
readiness snapshot. A new receipt wakes the same serialized application
path as the 400 ms reconciliation timer. The host has already read the
receipt for its normal notifications. A missed event only delays that
check. The timer also covers listener and session recovery. The adapter
continues to ignore the initial receipt IDs and checks for a newer user
copy before writing. Embedded Engine observers subscribe directly and
reconcile once on subscription or resubscription.

On macOS, the native listener checks only the active console user's
pasteboard change count every 25 ms while idle. After a change from the
initial baseline, it checks every 12 ms until two seconds pass without
another change. It coalesces signals while the observer is busy.
The observer verifies the generation before reading
content. AppKit can clear the board and publish the new payload under
the same generation. The first unmarked empty capture gets one more
read after 25 ms. Two empty reads of the same generation confirm it.
Before writing, the adapter still checks the live contents and privacy
markers. A confirmed empty generation needs no second delay.

On Windows, the adapter checks the sequence before and after a read. A new
stable sequence can represent another copy of the same bytes. Verified writes
and Quick Panel read-backs establish the corresponding baseline to prevent echo.
The adapter continues polling every 400 ms if the listener exits and retries
registration after five seconds. A failed heartbeat gets one retry on transport
failure. A new session always establishes a fresh baseline without replay.

The Windows daemon starts its own executable with the private
`--role clipboard-reader` argument on demand. The child reads native data
only on request over anonymous pipes. It never opens the profile or starts
Engine. The daemon keeps notifications, writes and the observation baseline.
It checks the returned sequence again after transfer. A two-second exchange
timeout or broken pipe retires the child. The next poll retries the current
sequence after the old process exits. The daemon reuses one child and retires
it after 30 seconds idle. A kill-on-close Windows job covers daemon exit.
Shell icon extraction has one separate slot and a 50 ms
budget. A busy clipboard or an unavailable Windows image handle is
retryable within the same generation. Invalid image data still ends the
attempt without partial capture.
See [local capture diagnostics](observability.md).

### External clipboard API

Persistent `unicd` generations can serve the [external clipboard API](../contracts/external-clipboard-api-contract.md#external-clipboard-api)
on a dedicated TCP listener (loopback `127.0.0.1`/`localhost`/`[::1]` by default, or `0.0.0.0` when explicitly configured for trusted LAN access). The owner-only control socket remains the
management entry point. Desktop Settings > External API and the profile
configuration control the same listener. The default is disabled. Disabling
the API closes its listener and active streams and releases its event and
request state. A disabled or CLI-temporary generation starts no external API
listener, event subscription, timer, or staging work.

The optional Engine service owns one listener generation at a time. It uses
the existing Engine instance and the host's clipboard adapter. The public SDK
does not import the listener or file watcher. The host supplies the profile,
validated settings, generation eligibility and shutdown signal. It forwards
observations and receipts from existing paths. When disabled, both publication
paths return after an atomic pointer load. An enabled listener waits for
connections and token file notifications without polling. Replay storage,
subscriber queues and idempotency records are allocated on first use.
Only connected event streams start heartbeat timers. After draining admitted
requests, shutdown detaches the generation from its HTTP server. A retained
server cannot pin the retired generation or dispatch into its replacement.

Both HTTP interfaces resolve Received parts through `internal/localcontent`.
With a ready adapter, system reads use the current OS clipboard and system
writes use the adapter's serialized write and read-back path. Headless reads
can explicitly select transient Received content. Headless writes can commit
directly to the Engine. File uploads use bounded temporary storage and are
imported into Engine-owned content before the request releases staging.
System file writes retain the imported content for the adapter until the
clipboard changes. Event delivery projects metadata from the existing
adapter and receive paths into bounded per-listener replay and subscriber queues.

One exclusive adapter generation connects the active native clipboard to the service.
After Desktop opts in, the daemon establishes a fresh baseline and runs the existing observation/application state machine.
The built-in adapter imports snapshots without file references directly
into the service. For file references it calls the adapter import handler
in process. External adapters reach that handler over the private socket.
The service validates file paths in both cases. All imports use the same
adapter session and Engine lease checks.
The macOS adapter draws source application icons directly into a 64 by 64
sRGB bitmap and encodes it as PNG.
The adapter checks pasteboard types before reading content for capture. It
treats `org.nspasteboard.ConcealedType` as a request to keep the copy out of
history and sync. The adapter observes an empty baseline or change for that
generation. When enabled, local audit records a new concealed copy after baseline with
the fixed concealment category without clipboard contents. This check runs in
the host before the Sensitive Content Guard. Local paste and explicit
clipboard reads use the system pasteboard.
A missing adapter is normal. Observe and Apply are `unavailable` until an adapter declares its abilities.
Generation expiry releases owned leases and disables clipboard command dispatch.
The adapter session expires after ten seconds without renewal; the client sends heartbeats every two seconds.
A local launch key suppresses duplicate startup analytics across ready retries and reconnects. It is not an adapter credential and never enters telemetry.

A manual no-argument Desktop launch always opens or activates the GUI. In normal mode, closing it terminates only the GUI process and keeps tray integration running. In lightweight mode, closing it also retires tray and Quick Panel and retains unicd. An open Update window continues running in either mode. An enabled native adapter continues running. Explicit application Quit stops UI roles and only a tray-owned service. A borrowed standalone service survives Quit.

### Network change and device refresh

`unicd` watches host interface changes and clock jumps associated with sleep and wake. The macOS tray also sends a native wake notification to the service. The service coalesces these signals before asking Engine to retry disconnected peers and probe existing peer sessions. This work never replays clipboard content.

`unic device list --refresh` requests a bounded connection check before printing the device list. Desktop can request the same check for all devices or one selected device. See the [local service contract](../contracts/local-service-plugins-contract.md#device-connection-refresh) for both routes.

## Command surface and temporary transfer

`unic service enable|status|disable` manages the selected profile's user login entry for standalone `unicd`. It uses a macOS LaunchAgent, a Linux systemd user service, or a Windows Task Scheduler logon task. The entry stores the absolute installed executable and canonical profile directory. Enabling requires an initialized profile, a valid configuration and the profile's default socket. CLI and Desktop share the initialization receipt. A pending first import blocks login startup until the profile is initialized. An optional import pending after initialization preserves admission. Enabling and disabling apply to future logins. Status reports registration, enablement, the target executable and current service health separately. See [CLI login startup](../../app/service/README.md#login-startup).

Both CLI names use the Cobra tree in `app/service/cmd/unic/tree.go`. It binds the command handlers, pflag options, help and static completion candidates. The lifecycle catalog groups forms with a shared requirement. Completion runs before profile selection or client construction. Generate scripts with `unic completion bash`, `zsh`, `fish` or `powershell`. Each generated script registers both `unic` and `uniclip` because npm and Windows launchers can forward both names to a single executable. The public command list excludes development tools.

The CLI is organized by user intent with grouped top-level help, uniform per-command `-h`/`--help`, and global flags `-p`/`--profile NAME` and `--json`. `unic init` initializes a profile for first use. `unic daemon start|stop|restart|status|logs` manages a standalone background `unicd`. `unic status` probes the active profile read-only without launching a temporary service. `unic send` (`s`) and `unic recv` (`r`) move content. `unic history` (`h`) browses it. `unic device` holds pairing, trust, renaming, and suggestions. `unic channel` manages external clipboard channels. `unic cloud` manages Unic Cloud account sign-in (`login`/`status`/`logout`). `unic profile`, `unic doctor`, `unic completion`, `unic config`, `unic plugin`, `unic migrate`, and `unic dev` provide profile, diagnostic, shell-completion, and management operations. Old command names are removed without aliases.

`send --to all|DEVICE` goes through the normal sync path. `CommitRequest.DeviceIDs` limits the send to named paired devices; unknown, repeated or empty selections are `invalid_argument`. Only peer-session backends honor it.

The service applies the cross-network file limit to ordinary sends and
cross-network receives. Independent LAN receive keeps the ordinary batch
ceiling regardless of that setting. The service saves received files in the active `storage.inbox`, which
defaults to the system Downloads directory. History holds an
external reference to the completed file. See the [storage configuration
contract](../contracts/local-service-config-contract.md#cross-network-file-and-storage-configuration).

In a terminal, bare `send` prompts for text, a path or a recent history entry. `send -i "hello"` skips to destination selection. Keys 1?9 select visible rows. For destinations, numbers or Space toggle selections and Enter sends. Type a device name to filter, use arrows to move or Esc to cancel. History choices keep stable IDs. Recent successful device deliveries in the latest 50 records rank first. Directories and history require paired devices.

Noninteractive `send` without `--to`, the interactive transfer code option and `recv CODE|LINK` run a temporary transfer with a peer that has no unic device identity, such as the page at `try.uniclipboard.app`. It speaks the page's pull protocol (`internal/webtransfer`: frames, offer, SHA-256 verification, 20 MiB and 50 items per transfer). The sender listens on a fresh random-key tailcat endpoint (`internal/tcnet/ephemeral.go`) that accepts every virtual port and serves one receiver. When rendezvous accepts the ticket, a 6-digit code aliases it for at most five minutes with ticket kind `uc-web-try`; otherwise the sender prints only a link. Bare tailcat addresses cannot initiate a pull. `recv` accepts links or ticket fragments (`#c=…&k=…`); `recv` refuses a `unic-pair` code and `device add` refuses a transfer code.

The receiver submits an `api.TransferOffer` through `Engine.AdmitTransfer` before reading data, writes files into a private inbox directory and completes into the ordinary received pipeline. The host may reuse representation buffers after `TransferInbox.Complete` returns. History origin is `external` with plugin ID `unic.transfer`. The transfer never creates a device or trust. The sender keeps its prepared transfer payload in memory. Delivery means that the receiver verified payload hashes and sent a protocol ACK. The ACK precedes receiver file placement and pipeline completion; it does not prove history persistence or system clipboard application. Addresses, tokens, codes and links are never logged.

The marketplace, standalone CLI installer, Desktop updater and report client use
[downloadproxy](../../internal/downloadproxy) for outbound HTTP requests.
The service reads the [local setting](../contracts/local-service-config-contract.md#network-proxy)
for catalog refreshes and plugin installations, including installations
from a repository URL. Standalone `unic plugin install` reads the profile
itself. Each manual operation uses its own connection pool. No process proxy variables or shared HTTP defaults change.

On Linux, only the Desktop launcher loads GIO. During automatic update checks, unicd resolves the same regular sibling executable it uses for background updates. It sends the HTTPS origin over a pipe to a short-lived launcher process and reads the proxy routes before the launcher opens any window or profile. If the launcher is absent, the service uses the HTTP environment. An installed launcher that fails to resolve the origin fails the request. Downloads in Desktop call GIO in process. Marketplace and plugin installs keep their existing transport.

On macOS and Linux, automatic Desktop update requests share system proxy discovery per origin for one check or download. Each request can stop waiting independently. Closing the operation cancels pending lookups. If discovery fails or exceeds five seconds, the request fails without switching to the environment proxy or a direct connection. A later request retries discovery. A failed PAC script still allows other routes explicitly returned by the system.

The plugin manager installs public GitHub Go and Lua plugins from a pinned commit. It prefers a verified release asset and permits a source build only with `--build`. Use `unic plugin list` for installed and active versions and any unmet host requirements, and `unic plugin settings` for revision-checked configuration through the local service. See the [installation contract](../contracts/plugin-contract.md#8-从-github-仓库安装).

The service applies the installer’s OS and runtime library checks to published marketplace asset requirements before choosing a release. The marketplace uses the service installation API to activate eligible Go
plugin updates in the current service process. The CLI install command updates
the installation on disk for activation at service startup. A plugin with
host requirements triggers a read of the active service identity over the
profile socket. The reported directory must match the canonical profile
directory. The CLI cannot supply a version on behalf of a missing host.
Desktop ownership release takes the same profile installation lock as CLI and service installs. The installer checks requirements under that lock before activation and publication.
When installation includes enablement, a failed configuration write restores the previous selection under the installation lock. Live replacement preserves the order of enabled plugins. If backend binding fails after enablement, restore the prior configuration only while the written revision still matches. The Engine restores running instances. Direct starts and settings-triggered starts also restore configuration or saved settings after a failed backend binding, unless another writer changed the revision.
The service rechecks the pinned manifest at startup and leaves incompatible
instances configured but inactive. It excludes their sync policies from Engine
settings while preserving the on-disk configuration. Newly enabled instances
must resolve to a valid installed implementation before a config write.
See [version admission](../contracts/plugin-contract.md#host-version-requirements).

### Plugin lifetime on Desktop release

The service tracks the effective requirements of each running pin, including
its aliases. A valid owner release waits for startup. Under the plugin and
installation locks, the service selects every running instance that requires
Desktop. It uses an internal binding to retire those instances in the existing
Engine before the service reports `standalone`. A pending disk update cannot
change which running pin the service checks.

The Engine stops admission, cancels active work and removes the selected
callbacks, transports and backend policies. The service drops their running
versions and Lua reload handles. The host gives the detached observers and
runtimes a shared five-second cleanup budget. A timeout or cleanup error
detected by the host produces a warning and leaves the instances isolated.
A child can finish shutdown later.
The PID, service generation, history, CLI leases and unrelated plugins survive.
The service preserves configuration, installed versions, plugin data and channel
authorizations for a later compatible Desktop-owned start.

## On-demand service for CLI commands

Each `unic` leaf command declares one requirement: `local`, `service`, `service+clipboard` or `offline`
(`app/service/cmd/unic/requirements.go`). `unic help --json` exports the declarations. Text help lists commands without dependency badges. Terminal output uses styling and progress on stderr; redirected streams, `NO_COLOR` and `TERM=dumb` use plain text.
A service command acquires a service on its first service request. Local argument parsing precedes acquisition; validation that requires service state occurs afterwards. `recv` checks the source shape locally (`webtransfer.SourceProblem`), so a source that is neither a 6-digit code nor a transfer link never starts a service. Resolving a well-formed code or link, and rejecting a pairing code or pairing ticket, still happens in the service.

`unicd` has three lifetime modes. `standalone` and `desktop` generations are borrowed and never stopped by a CLI command.
A `cli-temporary` generation, started by `unic` as `unicd --cli-temporary`, lives while at least one CLI usage lease exists.
A lease is an open HTTP response on the private socket, bound to one generation. Process death closes it.
The last release closes admission and retires the generation in one step, and the releasing command waits for the generation to stop.
A command that meets a retiring generation retries acquisition before it sends any business request.
A launcher holds initial ownership through an anonymous stdin pipe until its first lease is admitted, so a ready service never exits before its starter can use it.
There is no idle timeout, durable counter or configuration setting.

Acquisition shares one profile transition lock (`service-transition.lock`) with desktop startup. It covers probing, launch and lease admission. The service serializes last release and new admission with its own internal lock. Commands do not hold the transition lock while business work runs.
Desktop startup refuses a CLI-temporary generation and leaves its clients running. It never promotes or replaces that generation. Retry after the command retires its temporary service.

The service counts payload bytes accepted by the writer, including a
partial write that returns an error. For framed clips it excludes the
four-byte chunk length. The [test transport](../../app/service/cmd/unicd/transport_e2e.go)
uses the same payload boundary for fault injection. See the
[sync metrics contract](../contracts/observability-contract.md).

On interactive stderr, `unic send` shows `Sending...` before the first service request. Connection waits and preparation share that line until byte progress becomes available or a temporary transfer code is ready. The animation continues during service calls and clears before the code, result or error appears. A valid `unic recv CODE|LINK` shows `Receiving...` immediately. `unic recv wait` shows the waiting prompt until receive progress is available. Both commands clear the line before output. JSON mode disables animation.

Commands that start a paired-device send observe only their own Engine operation and report `success`, `partial`, `failed`, `superseded`, `timeout`, `interrupted` or `none`. LAN Direct sends renew the command's wait budget with data activity. The displayed progress follows the receiver-verified byte count. An operation-query error returns a command error without a send report; it does not prove that the local commit failed.
Interactive `pair`, `device add` (issuer, code joiner, or ticket joiner), and 0–1 argument `device approve` hold their service lease through code wait, fingerprint review, and the connection wait. After local approval, the CLI waits for a connection for up to two minutes under either service lifetime. The last lease release stops a temporary service. A persistent service remains available for later sync.
Noninteractive joins use manual approval. A waiting temporary service can accept local approval through a second terminal. Noninteractive `device add` without an argument and `dev logs level --for` each hold a temporary generation for an announced window.
Exact DTOs, budgets and exit codes are in the [local service contract](../contracts/local-service-contract.md#service-lifecycle).

## First CLI use

Every CLI data directory requires explicit initialization before business commands
or starting a daemon. Uninitialized commands refuse with exit 6 (`migration_required`)
before service acquisition. Run `unic init` to initialize a fresh profile (when v1 data
is detected in an interactive terminal, `unic init` offers a 2-choice prompt to import
v1 history or start fresh; non-interactive callers use `unic init --fresh` or `unic migrate`).
`unic migrate` imports and verifies Unic v1 history from the default source and
target when run without arguments; unlock runs read-only before creating `unic.db` or
writing `pending`, so unlock failure or cancellation never blocks `unic init --fresh`.
`unic migrate --initialize-empty --json` remains available as an explicit no-source
script path. Ordinary `--fresh` never bypasses a real pending import; only completing
`unic migrate` or explicit `unic init --fresh --discard-pending` (with `y/N` confirmation
on interactive TTY) clears it. Help, version, `init`, `migrate`, `doctor`, `completion`,
`profile`, `config path`, `daemon status|stop|logs`, and `dev logs export` remain accessible before
initialization. Receipt publication and service acquisition share the profile transition
lock; acquisition rechecks initialization after waiting. Partial, failure, cancellation
and dry-run never grant permission. Explicit Desktop imports share this gate; welcome/skip
does not initialize the CLI. Source identity prevents another source from completing
a pending import. See [CLI initialization receipts, JSON stderr fields and exit 6](../contracts/local-service-config-contract.md#explicit-cli-migration-initialization).

Offline import fills unset v2 display name, theme, anonymous usage-event
preference and tag presentation settings. See the
[v1 preference contract](../contracts/history-contract.md#v1-preference-preservation).

## Offline CLI operations

`unic dev logs export [--output FILE]` works before initialization and with
`unicd` stopped. It starts no service or Engine and requires no desktop adapter.
The [private ZIP](../contracts/observability-contract.md#12-offline-local-log-export)
requires retained log segments, may include bounded hang snapshots, and lists
their checksums in `manifest.json`. A reachable service can add safe summaries
through a bounded read-only query. Export does not flush queues or include
configuration, credentials, databases or history.

## Invariants

- One state directory has one service, one Engine identity and one history database.
- A tray adopts an existing standalone service without stopping or owning it.
- A tray starts a desktop-owned service only when no service owns the profile. Tray exit or abrupt death closes that service owner pipe.
- Manual launch opens the GUI in either mode. Normal GUI close retains tray and service. Lightweight GUI close retires tray and Quick Panel and retains the service. An open Update window survives either close.
- Explicit background entry retains tray/service in normal mode and only the service in lightweight mode, after setup admission. Normal login startup uses its saved background preference; lightweight login keeps only the service.
- GUI and quick-panel processes never acquire a second background observer adapter or register a global shortcut. Quick Panel requests the daemon clipboard adapter on all three platforms. Only an explicit refusal of Linux background access permits an authorized window copy through `/v1/desktop/panel-apply/*`.
- `unic-desktop --quick-panel` borrows an already running non-temporary same-profile `unicd` after read-only setup/migration admission; it never implicitly starts `unicd`, `tray`, or `gui`, and dismissing or exiting the panel never stops that `unicd`. When a tray borrowing a standalone `unicd` exits on its own (`SIGTERM`), it releases shortcuts. The service keeps its clipboard adapter and an independent Quick Panel can keep running.
- CLI and desktop access the service through shared local DTOs and clients.
- External API requests use a separate TCP listener with bearer authentication, defaulting to loopback and supporting an explicitly configured trusted LAN binding. See the [External clipboard API contract](../contracts/external-clipboard-api-contract.md). Control routes, file paths, and clipboard event payload bytes stay outside that interface.
- The CLI does not launch a GUI or silently replace system clipboard reads with history reads.
- A CLI command stops only a temporary generation whose last lease it released. It never stops a standalone or desktop-owned service.
- The launcher never unlinks a socket or kills a process it did not create and verify.
- Desktop explicitly enables the native clipboard adapter in `unicd` over the owner-only local socket. Platform access is limited to the active macOS console user, an interactive Windows session, a supported local Linux display session, or a FreeBSD X11 session. Windows uses clipboard notifications and skips unchanged, verified generations. Linux prefers native Wayland data control and falls back to local X11 selection and INCR transfers, including through XWayland. The compositor determines which clipboard contents it bridges to XWayland. Settings reports sessions without background support. Explicit Linux history copy can use the local Desktop board on those sessions.
- The daemon's Wayland adapter polls a persistent data-control connection for regular selection events. It skips payload reads for an unchanged selection and checks the generation before and after capture. This keeps an owner that encodes different bytes on each request from creating repeated history entries for one copy.
- For image applications the adapter writes a random local marker alongside the image or single image file. It reports the marker to Engine only when read-back confirms it. Clipboard generation checks remain independent. See the [adapter contract](../contracts/local-service-contract.md).
- The desktop adapter reserves a single read buffer for an incoming PNG when the declared size is above 4 KiB and at most 64 MiB. It reads to the end of the stream even if the size hint is inaccurate and propagates read errors.
- On Windows, a single PNG of up to 16,777,216 pixels uses the same native bitmap preparation as a conditional retry. The adapter fills the movable DIBV5 handle directly before opening the clipboard. Ordinary writes keep the registered `PNG` format and use the clipboard library for larger or mixed content. After a successful image write the writer tries once to open and close the clipboard so Windows can release local copies. This step reads no data, leaves the clipboard intact and skips a busy clipboard.
- On Windows, file batches containing UNC paths use native Unicode `CF_HDROP` for the entire batch. The adapter reads these paths with `DragQueryFileW` only for the clipboard generation it wrote. Other generations retain the existing file capture policy. History copy reports local unavailability as a copy failure, without suggesting a sync channel change.
- Before the bundled macOS service first opens the native clipboard, it requests AppKit’s prohibited activation policy on the main OS thread. That thread then dequeues and dispatches AppKit events so WindowServer can observe responsiveness. The event wait expires after one second to check for service shutdown. Go retains control of shutdown and exit status. A policy failure does not bypass clipboard admission or error handling.
- macOS clipboard writes by the native adapter use the current-host-only option. Automatic receive and history restore, including Quick Panel, use the same adapter. AppKit's write generation and the actual read-back must agree before the adapter confirms the write. Paste remains available on the receiving Mac. See the [clipboard application contract](../contracts/engine-clipboard-contract.md#82-应用流程).
- The tray owns menus, shortcuts and target capture. A bundled macOS service may take over system pairing notifications when the tray hands off. Desktop retains OS focus and input handling.
- Reconnecting the local desktop adapter establishes a fresh clipboard
  baseline. On a separate paired-device reconnect, the Engine can commit a
  [catch-up receipt](../contracts/engine-clipboard-contract.md#clipboard-catch-up-on-reconnect)
  to history. The fresh local baseline makes that receipt available for manual use.
- A lost write result is uncertain and is never automatically retried.
- Snapshot uploads, session leases and pending commands have fixed limits.
- A service restart invalidates leases and sessions. A prior system clipboard file lease does not survive restart.

## Code map

| Path | Responsibility |
|---|---|
| `app/service/cmd/unic` | CLI, streams and explicit export |
| `app/service/cmd/unicd` | Service lifecycle, socket server and opt-in native clipboard adapter |
| `app/service/internal/host` | Engine assembly, session ownership, local request handling |
| `internal/pluginlifetime`, `engine/internal/plugins/lifetime.go` | Private construction binding and group retirement for one Engine |
| `app/desktop/cmd/unic-desktop` | Public launcher and on-demand window roles |
| `app/desktop/cmd/unic-helper`, `app/desktop/internal/helper` | Private resident entry, tray, shortcuts and service lifetime |
| `app/desktop/internal/desktopprocess` | Profile-scoped role locks, private activation IPC and OS peer executable verification |
| `app/desktop/internal/board` | Local Linux explicit-copy fallback and desktop fixture board |
| `internal/nativeboard` | Native desktop clipboard access without the desktop UI toolkit |
| `app/desktop/internal/quickpanel` | Desktop-only target sessions, adapter-write receipts, native paste and global-shortcut ownership |
| `app/service/internal/server` | Service-owned HTTP routes and socket listener |
| `internal/engine/extapi`, `internal/engine/exttoken` | Listener lifecycle, authentication, profile token, HTTP and SSE, request limits, imports and explicit commits |
| `app/service/internal/host/external_api.go` | Generation eligibility, configuration, private control methods and verified OS adapter dispatch |
| `internal/localapi` | Shared protocol DTOs, the socket client, and the in-process HTTP transport used by the built-in adapter and Desktop demo |
| `internal/localconfig`, `internal/localpaths` | Shared local configuration and state paths |
| `app/desktop/internal/lifecycle` | Serialized service acquisition, parent pipe and saved login intent |
| `internal/servicelifecycle` | Generation, lifetime mode, usage leases and owner EOF detection |
| `internal/servicelaunch` | Sibling resolution, transition lock, detached process setup and readiness wait shared by launchers |
| `internal/serviceautostart` | Profile-scoped user login registration and OS status |
| `app/service/cmd/unic/session.go` | CLI service acquisition, launch, release and lazy request transport |
| `app/service/cmd/unic/requirements.go` | Leaf command requirement catalog, word aliases and help |
| `app/service/internal/host/transfer.go` | Temporary transfer: offer, pull, ticket resolution, placement into the received pipeline |
| `internal/webtransfer` | The page's transfer protocol, tickets and links; depends only on `internal/rendezvous` for the code shape; no tailcat dependency |
| `internal/tcnet/ephemeral.go` | One-shot tailcat listener and dialer with random keys |
| `e2e/webinterop` | unic against the real page code under bun |
| `internal/localcontent` | Local snapshot import and file-reference conversion |
| `internal/clipboardintegration` | UI-independent observation/application state machine and IPC client |
| `e2e/headless` | Production-binary, multi-process acceptance with per-node receive directories and a manifest |
| `tools/package` | Shared headless binaries and optional desktop archives |

## Specifications

See the [local service contract](../contracts/local-service-contract.md),
[Engine contract](../contracts/engine-contract.md), and [history contract](../contracts/history-contract.md).

## Gaps

`TestProductionSyncCompatibility` keeps a private [loopback DERP](../../e2e/testderp/server.go) alive across daemon upgrades. Both temporary profiles use its map from the first start. The untagged CLI and daemons still perform ticket pairing, mutual approval, reconnect and delivery. Public relay availability is outside this check.

The [headless process fixture](../../e2e/headless/headless_test.go) waits up to
five seconds for process reaping and log closure. A timeout fails the test
and retains the handle for registered cleanup. In `TestProductionHeadless`,
the runner checks the daemon PID and requests shutdown of the observed
service generation before removing its profile. Each generation has its
own temporary directory. A staged plugin left behind after exit fails the
case. The runner writes the native manifest after registered cleanup so
early failures and shutdown errors both affect the verdict. Adapter crash
checks still terminate the adapter directly.

Native macOS, Windows and Linux clipboard acceptance remains separate from process fixtures.
The development archive builder does not supply signed platform installers, standalone service-manager registration or store publication. Separate Desktop format construction does not establish those release gates.
Helper manages the login preference. The verified launcher registers login startup through MyGo on Linux and Windows. On macOS the Helper uses SMAppService for the containing application bundle.
The flat development binary archives are not macOS application bundles. The production Desktop stager constructs a macOS bundle, but signing/notarization acceptance and a selected public CLI lock remain open.
A temporary service gives no continuous reception between CLI invocations; run `unicd` or the desktop for that.
Temporary transfer has no GUI entry. This follow-up remains separate from the archived command-surface and host implementation. The page's reply (`push`) is not supported. The production code service for `uc-web-try` tickets is not verified; links work without it.
Closing a desktop login session does not promise service survival; that depends on its service manager.

The [lifecycle runner](../../e2e/cli/lifecycle_e2e_test.go) waits for child
cleanup before recording a scenario. A filtered or skipped requirement is
`NOT_RUN` and fails full-suite acceptance. A stopped-service receipt requires
process exit, an absent socket and successful acquisition of the same profile
transition lock used by the launcher within three seconds.

CLI lifecycle acceptance gaps:

- Process tests run on the host platform only. Other platforms are compile-checked (C36).
- The file resource-release barrier after a send deadline is not asserted.
- Resource thresholds were fixed after the implementation existed. The recorded numbers are measurements, not a pre-set gate.
- A single full-suite run once failed C03 ("temporary service outlived its last user"). Six isolated reruns and a clean-checkout run passed. The cause is unknown; treat a repeat as a lifecycle race.
- A cold paired-device send can miss a restarted peer because tailcat stale paths can outlast the ten-second connection window.
- Text help does not explain command requirements or held session windows. General syntax and ticket-kind errors exit 1, despite the advertised usage exit code 2.

See the [lifecycle execution receipt](../exec/0021-cli-on-demand-service-lifecycle.md).

The [documentation review](README.md#verification) covers the tracked source. Platform acceptance remains limited to the scenarios listed above.
Historical process evidence retains its original source/binary identity. The latest documentation audit does not establish a new process acceptance result.

## Desktop view

For Desktop updates, unicd reports the bytes retained during a selected download to clients that [request progress](../contracts/local-service-contract.md#desktop-updates). It keeps unverified payloads private.

The normal desktop uses the approved mygo composition. Fresh profiles complete first-install setup or skip optional v1 migration before the normal service and clipboard adapter start. Established profiles and completed setup open history directly. There is no recurring passphrase-unlock flow. See [first-install behavior](overview.md#live-desktop-composition).
The service owns Engine. Desktop application sessions use the shared local
socket client. Renderers receive display data and actions. They never link
the client or the Engine runtime.
The live binding and acceptance boundary are described in [repository overview](overview.md#live-desktop-composition) and the [execution receipt](../exec/desktop-live-data.md).

The [Desktop demo](desktop-runtime.md#desktop-workspace-demo) uses the same
client methods with an in-process HTTP transport. This transport calls the demo
handler without opening a listener or starting `unicd`. Closing a response
body cancels the handler's request context, including for event streams.

## Desktop startup settings

The shared `config.toml` has a `[desktop]` section. Engine does not consume it.
An unset `desktop.language` uses the OS language preferences. An explicit supported language overrides them. Language changes apply through normal configuration refresh without a restart. See [desktop languages](overview.md#desktop-languages).
`mode = "normal"` is the default. A manual no-argument launch always opens or activates the GUI in either mode. `unic-desktop --background` selects the background entry. Normal mode retains the Helper and unicd. Quick Panel starts on copy-triggered prewarm or explicit activation. Lightweight mode retains only unicd. At login, normal mode uses `desktop.start_in_background`. True omits the GUI, while false opens it. Lightweight login startup always keeps only unicd. Fresh or pending setup always opens the GUI first and cannot be bypassed by mode or background entry. `desktop.start_in_background` applies only to normal-mode login startup and never suppresses manual activation. Explicit `--background` always overrides it for that launch.

The tray's Open main window command starts or activates the GUI. Normal GUI close releases its renderer and subscriptions while keeping tray integration. Lightweight GUI close releases the GUI, tray and Quick Panel processes and retains the service. The Update role can keep its window open across either GUI close. In normal mode, the Helper prepares the Quick Panel after a new local copy. A panel request starts it on demand if needed. Dismissing the panel releases its view and windows. The panel exits after 60 seconds of inactivity when it holds no view or clipboard ownership. It owns no adapter or global shortcut. Explicit application Quit closes all Desktop roles, unregisters the shortcut and stops only a tray-owned service. A macOS service already enabled by Desktop keeps the adapter for its own lifetime after ownership transfer or when the tray releases a borrowed service. This includes lightweight login and lightweight GUI close. Direct unicd and CLI-temporary launches start without the adapter. Desktop may opt in an existing standalone service without replacing it. A CLI-temporary service cannot opt in.

A user-initiated lightweight window close opens a confirmation unless the profile has suppressed it. The confirmation can save the suppression and close the window, or switch back to normal mode and keep the window open. Use **Stop service & quit** in settings or `unic daemon stop` to stop the background service explicitly.

`unic-desktop --mode normal|lightweight` selects a background startup policy without changing the saved mode. `--background` selects background entry explicitly. `--quick-panel` is a public Desktop entry (mutually exclusive with `--mode`, `--background`, `--role`, `--command`, `--payload`, and positional arguments) that probes an existing non-temporary same-profile `unicd`, checks setup/migration read-only, and opens or focuses the profile's single Quick Panel without requiring a tray. The no-role manual entry requests a visible GUI regardless of saved mode or background intent. The launcher delegates `--role helper` to the verified `unic-helper` executable. It runs the `gui`, `quick-panel`, `cue`, `stack` and `update` roles itself. The Update role can open on demand while lightweight mode retains only the registered service. `unic-desktop-demo` remains an independent fixture and manages no service.

The launcher resolves `unicd` beside its executable. The profile transition lock serializes service acquisition by Desktop, CLI commands and the CLI login entry. The tray validates the sibling and service directory before acquisition. It adopts an existing standalone generation and returns no owned-service handle. A live desktop-owned or CLI-temporary generation is refused. With no service and an enabled CLI login entry, Desktop starts standalone `unicd`. The CLI login entry then reuses that generation if it starts later. Otherwise Desktop starts `unicd --desktop-owned` and retains the exclusive stdin lifetime pipe. The launcher verifies PID, directory and ownership mode. Only directory-in-use exits from a retiring service receive a bounded retry. Unknown listeners and mismatched profiles are never stopped or unlinked.

Lightweight GUI close transfers a tray-owned service to standalone ownership without restarting it. The tray writes the strict release command and closes its exclusive owner pipe. The service requires the exact command followed by EOF before changing ownership; ordinary EOF still cancels a desktop-owned service. The tray uses existing `GET /v1/service` to confirm the same generation, PID and directory now report `standalone`. It then drops its owned-service handle. An uncertain acknowledgement is resolved by querying that generation, never by stopping or restarting the service. A previously borrowed standalone service needs no transfer.

Desktop also releases the owned generation on exit if CLI login startup was enabled while the desktop service was running.

Role ownership uses live kernel locks and private IPC rather than PID files. Unix roles keep owner-only sockets in the profile's private `desktop-runtime` directory. Overlong addresses use the hashed per-user temporary path. The [Desktop runtime](desktop-runtime.md) restores a missing socket while the original lock remains intact. Windows endpoints are named pipes restricted to the current user SID. Requests bind the canonical profile, role, executable path and SHA-256. The transport verifies the peer PID and executable through the OS, reusing the cached executable SHA-256 only while the resolved path keeps its initial OS file identity (device/volume, inode/file index, size and timestamps) and re-hashing on any change. A different profile, installation or executable build cannot activate an existing role. Runtime state stays profile-scoped; Engine remains the only history owner.

After a live Linux package upgrade, the next Desktop launch can replace a
verified obsolete Helper through its normal shutdown path. A borrowed
standalone service keeps its lifetime. See [Desktop runtime](desktop-runtime.md)
for the peer checks. The public Quick Panel command still requires a usable
service and does not start a replacement Helper.

A GUI or quick-panel crash leaves tray integration active. The next request creates the missing UI role. A tray crash releases its native registrations and closes its owned-service pipe. Existing UI clients reconnect after a later desktop launch recreates the tray. Service recovery renews the adapter session and establishes a fresh clipboard baseline; it never applies disconnected backlog. See the [process design](../exec/desktop-process-design.md) for ownership and failure policy. Native focus, tray clicks and receiving-application paste require separate platform evidence.

Migration pauses tray integration and closes the quick panel before offline import. Tray admission serializes pause with panel activation and persists pending setup before import. It stops only its owned service; an independent service blocks migration. Completion requires explicit entry and a ready service. Cancellation keeps the pending setup marker.

Helper watches for changes to login intent. On Linux and Windows it delegates to the verified launcher so `mygo.App.SetOpenAtLogin` registers the public entry. `mygo.App.OpenAtLogin` supplies actual OS status separately. Its product name and login identity remain stable across roles. Internal profile propagation does not turn the default profile into a custom login configuration. User-selected custom profiles remain unsupported by the native login API. macOS requires an application bundle. The profile-local `desktop-login.json` records successfully applied intent. Unchanged intent preserves an external system disable; explicit retry can reapply it. A failure retains the prior receipt and remains visible in the GUI. Changes made without a tray wait for the next tray session. The login entry uses the same launcher and reads the saved mode. Normal login uses the saved `desktop.start_in_background` preference; lightweight login always remains service-only. Manual shortcuts and macOS reopen activation always request the GUI.
See the [startup acceptance receipt](../exec/desktop-startup-lifecycle.md). Native login execution remains a separate acceptance gate.

The container-based production acceptance job trusts only its checked-out repository path before building. Go VCS stamping remains enabled. The acceptance manifest continues to record source and executable hashes.

## Explicit directory send

`unic send --to all -f /absolute/path/to/directory` sends one directory selection through paired devices. Multiple file and directory arguments form one batch. `unic history send REF --to DEVICE|all` prepares a source reference or resends a retained immutable snapshot. It does not restore the item to the local clipboard. Directory arguments require `--to`; temporary code/link transfers continue to accept ordinary files only.

Directory source preparation runs in Engine outside clipboard polling. Async local submissions expose preparation stages and explicit cancellation. Client disconnection does not cancel admitted work. A host-owned cancellation context and `DELETE /v1/submissions/{request_id}` cancel the operation without replay. A cancellation after local commit preserves the committed history and cancels remaining transmission where possible. See the [local service contract](../contracts/local-service-contract.md) and [directory contract](../contracts/directory-contract.md).

## Installation paths and development isolation

Global `-p`/`--profile NAME` selects `<UserConfigDir>/unic-<name>` (or `unic-development-<name>` for development builds) and takes precedence over `UNIC_HOME` and `UNIC_SOCK`. Passing `default` selects the default profile directory.
Without an explicit `--profile`, `UNIC_HOME` selects the data directory and takes precedence over `UNIC_PROFILE`, portable, and default paths.
Without `UNIC_HOME` or `UNIC_PROFILE`, a regular `portable.dat` file beside the resolved executable selects its sibling `data/` directory. A marker symlink or directory is rejected.
All bundled programs use the same portable resolver. `UNIC_SOCK` remains an explicit socket override when `--profile` is not passed; otherwise the socket remains inside the selected data directory and retains native Unix-socket path limits. `unicd` checks that limit before binding and refuses an overlong path with a message naming both remedies, instead of the kernel's bare `bind: invalid argument`.
Only production packagers set `releaseinfo.BuildMode=production` to select `unic/`.
All other builds use `unic-development/`, even with a numeric version stamp.
The CLI, service, Desktop and Helper use the same rule. Build a local CLI lock
with `go run ./tools/package -product cli -development` for a development Desktop
stage. Staging rejects mixed modes. Production reserves the profile name
`development` and its `development-` prefix regardless of case. Keep explicit home and socket overrides
separate when testing both builds.
Production Desktop staging sets the runtime display name to `Unic`. Windows and Linux explicitly retain the `UniClipboard` mygo login registration key. macOS uses the existing bundle identifier. Raw development builds retain the separate `UniClipboard Development` login registration key.
These paths are separate from v1 data. Program replacement never imports v1 history or credentials automatically.

## Configured external sync instances

`unic plugin instance add IMPLEMENTATION INSTANCE` creates a disabled instance
of an installed Go sync backend. `unic plugin settings show|save INSTANCE`
addresses its separate Schema settings. Enable with `unic plugin enable INSTANCE`,
then restart the service. For an already enabled instance missing required
values, see [first save and activation](../contracts/desktop-devices-plugins-contract.md#external-sync-instances).
The [live start and stop routes](../contracts/local-service-plugins-contract.md#marketplace-and-installation-lifecycle)
apply to eligible installed plugins.

TOML records the implementation reference under `plugins.instances."INSTANCE".implementation`.
Policies stay under that instance's `.sync`. A ticket naming a plugin cannot install or run it.

`unic device backends` lists implementation identity, runtime identity, transport kind, pairing support and local runtime state. `unic device addr --backend INSTANCE` and `unic device add [CODE|TICKET] --backend INSTANCE` choose local instances explicitly. The receiving instance may have another ID but must use the ticket's implementation. No compatible selection means an explicit error, never Tailcat fallback.

`unic device list --json` includes sanitized binding IDs, revisions and sync state. `unic device path pause|resume|remove BINDING_ID REVISION` operates on one path; device removal still revokes every path. Zero configured backends preserve local history and Actions. The [workflow receipt](../exec/sync-plugin-workflow.md) records real CLI/service/child-process acceptance and the boundary to unsupported production transports.

### External-channel registration

`unic device channel-add INSTANCE NAME` explicitly grants one external backend
instance a named local channel. The service owns channel identity and the
revision-checked pause, resume, and removal commands. An installed process can
check current channel authorization with the plugin RPC before serving a
published representation. See the [local service contract](../contracts/local-service-plugins-contract.md#local-external-channel-registration).

## Cloud authentication and managed relay credentials

The CLI and daemon reload the same private session under the profile lock.
An interrupted refresh leaves the old token and pending request ID together.
Either updated process can [resume the rotation](../contracts/hybrid-relay-contract.md#cloud-session-recovery).
When multiple installations share a profile,
[upgrade or roll back all writers together](../contracts/release-contract.md#joint-cli-and-desktop-delivery).
Logout requests family revocation without starting another refresh. The
manager reserves part of the remaining deadline for device cleanup so a
stalled revocation cannot consume both requests' time budgets.

Top-level help lists `cloud` under Devices & Extensions. `unic cloud login`, `unic cloud status`, and `unic cloud logout` manage the profile's Unic Cloud OAuth session in owner-only `cloud-session.json` (`0600`) without writing managed relay credentials into `config.toml`. `unic cloud login --no-browser` prints the sign-in URL instead of opening the browser, but `unic` still listens on a local loopback callback on the host executing `unic` (so the signing-in browser must be able to reach that loopback listener); automatic relay enablement checks only the saved TOML `sync.relay.url == ""` (not `unicd`'s `UNIC_RELAY_URL`) and turns on `sync.relay.enabled` without enabling global `sync.enabled`. `unic cloud logout` first attempts best-effort remote revocation under a 10s request context when an active session exists (10s bounds the remote calls only; updating Cloud D1 only when Cloud processes the request) and still attempts to remove local `cloud-session.json` even if remote revocation fails, clearing the in-memory snapshot only after file removal succeeds (local lock/read/delete operations can still fail); `--keep-relay` skips only the CLI's write of `sync.relay.enabled = false` (after checking saved TOML `sync.relay.*` fields and the CLI process's `UNIC_RELAY_ACCESS_KEY`), whereas `unicd` evaluates service-host `UNIC_RELAY_URL` and `UNIC_RELAY_ACCESS_KEY` alongside `config.toml` and may still disable official `sync.relay.enabled` once the session file disappears. `unicd` bridges `internal/cloudauth.Manager` to `engine.Options.RelayAuth`, watching `cloud-session.json`, accepting only canonical `https://` relay URLs from authenticated Cloud credential issuance (binding each `uc_dc_` credential strictly to that origin without storing it in `config.toml` and restricting static fallback credentials to explicit `sync.relay.url` / `UNIC_RELAY_URL` targets or the fixed default official entry), proactively rotating `uc_dc_` device credentials at or after `rotate_after_ms` (before expiry under normal conditions) under a cross-process lock (`cloud-session.lock`), persisting rotated single-use refresh tokens before credential issuance, enforcing a 30s per-key cooldown on relay `401` retries, and projecting sanitized host env availability via `GET` / `PUT /v1/config` (`env_access_key_set`). Authoritative Cloud revocation (`401 invalid_grant` / `session_revoked`) transitions the session to `reauth_required` with all local secrets cleared and disables official relay only when no manual or env fallback key is configured. In official fleet mode the service gives Engine the Cloud directory and per-origin credentials under the same session lock. The service retains explicit URL precedence. Cloud retains the authoritative quota ledger while registered Relay nodes admit against short leases. See the [hybrid relay contract](../contracts/hybrid-relay-contract.md#32a-%E5%AE%9E%E4%BE%8B%E5%87%86%E5%85%A5%E6%8E%A7%E5%88%B6%E5%AE%98%E6%96%B9-cloud-api-key-%E4%B8%8E%E8%87%AA%E9%83%A8%E7%BD%B2%E9%98%B2%E7%99%BD%E5%AB%96), [local service contract](../contracts/local-service-config-contract.md#hybrid-relay-host-status-projection), and [engine contract](../contracts/engine-contract.md#dynamic-relay-admission-credentials-optionsrelayauth).


## Local audit configuration

The service applies `audit.enabled` through `Engine.SetAuditEnabled` on profile
changes. It keeps the same Engine, network sessions and history store. Embedded
hosts can explicitly override the profile at startup. See the
[local audit contract](../contracts/local-audit-contract.md).

## Profile file watches

On Apple platforms, configuration, cloud session and external token watches
use kqueue for the parent directory vnode and the selected file only.
They rebind on replacement and detect in-place writes. Directory-wide
fsnotify watches on these platforms also open sibling files, which would
retain inactive audit storage handles. Other platforms keep fsnotify.
