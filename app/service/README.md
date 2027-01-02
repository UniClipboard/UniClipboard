# Service application

`unic` is the CLI. `unicd` owns the Engine and starts headless by default. Neither program imports the desktop UI toolkit. Desktop may explicitly enable the native clipboard adapter in the service on supported macOS, Windows and Linux sessions.
Packaged archives expose the `uniclip` alias for `unic`: a relative symlink on macOS/Linux or a `uniclip.cmd` launcher on Windows.

```sh
go build -o dist/ ./app/service/cmd/unic ./app/service/cmd/unicd
dist/unic init                         # initialize default profile (or use -p/--profile NAME)
dist/unic daemon start                 # keep unicd running in the background
echo hello | dist/unic send --to all --json
```

Local audit and performance sampling are off by default. Run
`unic config set audit.enabled true` to enable both or
`unic config set audit.enabled false` to disable both. Changes take effect immediately.
Desktop exposes the same switch in Settings → Diagnostics & Privacy. Disabling collection preserves
stored records. Logging and telemetry use separate settings.

Send and receive without pairing (for example with the page at `try.uniclipboard.app`):

```sh
unic send "hello"                 # prints a 6-digit code and a link, then waits for one receiver
unic recv 482913                  # on the other side; a link works too
unic send --to laptop "hello"     # to one paired device; --to all reaches every paired device
```

`unic` starts a temporary `unicd` from the same directory when a service command needs one and none runs.
It stops that service after the last command using it finishes. A `unicd` managed via `unic daemon start` (or run directly) and the desktop's service are never stopped by ordinary `unic` commands.
Use `unic daemon start|stop|restart|status|logs` to control the background service, `unic status` to inspect state without launching a temporary daemon, `unic doctor` to diagnose profile/daemon health, and `unic completion bash|zsh|fish|powershell` for offline shell completion. Each script registers both command names. See the [CLI reference](../../docs-site/content/docs/en/cli/reference.mdx#shell-completion) for installation.
Commands that wait for another device (`pair`, `device add`, `dev logs level --for`) keep a temporary service running for a bounded window and say so on stderr.
`send` waits for its own send to finish and exits 4 when the content was committed but the send was not fully completed.

See [headless architecture](../../docs/architecture/headless.md) and the [local service contract](../../docs/contracts/local-service-contract.md).

The `unic init` command initializes a profile for first use (offering an interactive import/fresh choice when v1 data is detected), and `unic migrate` performs offline v1 history import in-process.
Run `unic migrate --help` for flags, exit codes, and backup notes.
Business commands require the selected data directory to be initialized once through CLI or Desktop. JSON and noninteractive invocations receive the same actionable refusal (exit 6, `migration_required`). Help and version remain accessible. A partial import remains pending. A profile initialized before an optional import remains usable. See the [initialization contract](../../docs/contracts/local-service-config-contract.md#explicit-cli-migration-initialization).

## Local X11 clipboard on FreeBSD and Linux

Build both programs from the same revision with `make build-headless`. For
FreeBSD ARM64 cross-builds use
`CGO_ENABLED=0 GOOS=freebsd GOARCH=arm64 make build-headless`.
Keep the two binaries together. Run these commands in a local X11 terminal
as the desktop user:

```sh
unic init
unic daemon start
unic daemon status
```

Pair and approve the intended devices before copying content. Existing
sync and privacy settings apply. Startup records a baseline and only new
copies can enter history. Both start (including foreground mode) and
restart detect local X11 or supported Linux Wayland sessions. SSH sessions,
forwarded displays and missing or inaccessible displays leave a new
service headless. If the service started in another session, run
`unic daemon restart` in the local desktop terminal.

Use `unic daemon start --no-clipboard` to skip detection for this invocation.
Use `unic daemon restart --no-clipboard` to turn off an active standalone
adapter. A later plain start can enable it again. Direct `unicd` startup
and temporary services do not request access.

FreeBSD does not supply source application metadata or a v1 system credential reader.
Keep the old passphrase for imported profiles.

## External clipboard API

The optional HTTP and SSE clipboard endpoint defaults to off. Enable it in
Desktop Settings > External API or on a persistent daemon:

```sh
unic init
unic daemon start
unic config set external_api.enabled true
unic api token show
```

Use the token as a Bearer credential at `http://127.0.0.1:17420/ext/v1/`.
Set `external_api.allow_read` and `external_api.allow_write` independently.
`unic api token rotate` replaces the credential and disconnects existing
event streams. See the [external clipboard API contract](../../docs/contracts/external-clipboard-api-contract.md#external-clipboard-api).

## Login startup

```sh
unic service enable
unic service status --json
unic service disable
unic --profile work service enable
```

Initialize the selected profile with `unic init` before enabling login startup. Use its default control socket. The command registers the `unicd` executable beside the installed `unic`. Run `enable` again after moving the installation. Run `unic daemon start` to start the service immediately.

If the local service cannot be inspected, JSON output reports `running: null` and a `runtime_error`. The OS registration state remains available.

The entry uses the current user's LaunchAgents on macOS, a systemd user manager on Linux, or a least-privilege Task Scheduler logon task on Windows. It requires no administrator privileges. On Linux, the systemd user manager determines when the user session starts. Use `unic daemon start` for the current session if the OS mechanism is unavailable.

CLI and Desktop login settings can both be enabled. They share one ready service for the same profile. Desktop starts a standalone service if its entry runs first and the CLI entry is enabled. Desktop Quit leaves that service running. Disabling the CLI entry removes future CLI login startup for that profile. It keeps the current service, Desktop login setting and profile data.

## Telemetry

Remote logs, metrics and product events default enabled. Release assembly supplies the selected PostHog project endpoint and ingestion-only token.
A developer build without deployment metadata keeps the service usable and reports degraded upload status.
Disable every upload in `$UNIC_HOME/config.toml`:

```toml
[telemetry]
enabled = false
```

Use `[telemetry.logs]`, `[telemetry.metrics]`, `[telemetry.traces]`, or `[telemetry.analytics]` with `enabled = false` to disable one signal.
Traces default enabled and sample 1% of unique explicit submissions and their commit calls. Set `[telemetry.traces]` to `enabled = false` to disable traces. Trace context stays inside the service.
Switch changes hot reload and remain effective across restart. Check `unic dev diagnostics telemetry` for actual signal state.
See the [observability contract](../../docs/contracts/observability-contract.md).

Export retained local logs (works with or without a running service):

```sh
unic dev logs export
unic dev logs export --output ./unic-diagnostics.zip
```

The private `.zip` bundle contains local JSONL segments (`logs/engine/`), a SHA-256
manifest with build/platform metadata, and—when an existing `unicd` is already
running—a best-effort safe runtime/telemetry/log-level summary without ever starting
a temporary service. Existing outputs are not replaced. Live export copies
already-written bytes and does not flush service queues. See the [observability contract](../../docs/contracts/observability-contract.md#12-offline-local-log-export).

## Release identity

Use `unic --version --json` or `unicd --version --json` to read the embedded product version, build number and source SHA without starting the service.
Versioned archives and npm publication follow the [release architecture](../../docs/architecture/releases.md).

## Directory selections

Directory automatic sync defaults off. Copying a directory records a source reference without scanning it. Explicit paired-device send prepares a snapshot of its current contents:

```sh
unic send --to all -f /absolute/path/to/directory
unic history send @1 --to laptop --json
unic config set sync.directories.automatic true
```

A selection can mix regular files and directories. Empty directories are preserved. Links and unsupported entries fail the selection. Directory transfer does not watch later filesystem changes and requires `--to`. See the [directory contract](../../docs/contracts/directory-contract.md) for resource limits, history semantics, and platform acceptance limits.

### Native desktop clipboard acceptance

On an isolated Windows, X11, or Wayland desktop, build `unicd` from the
checkout and run the production-daemon test below. The test writes synthetic
values to the session clipboard and outputs `manifest.json` and
`SHA256SUMS`.

```sh
go build -o /tmp/unicd-clipboard ./app/service/cmd/unicd
UNIC_NATIVE_CLIPBOARD_E2E=1 \
UNIC_NATIVE_CLIPBOARD_DAEMON=/tmp/unicd-clipboard \
UNIC_NATIVE_CLIPBOARD_ARTIFACTS=/tmp/unicd-clipboard-receipt \
go test ./e2e/headless -run '^TestDaemonNativeDesktopClipboard$' -v -count=1
```

On Windows set the same environment variables and use a path to the built
`unicd.exe`. In an X11 session, set `UNIC_NATIVE_CLIPBOARD_X11_INCR=1` and
make `xclip` available to verify a large image in both directions. In a
Wayland session without data control, set
`UNIC_NATIVE_CLIPBOARD_EXPECT_UNSUPPORTED=1` to verify that the service
stays headless and reports the unavailable capability.


For Linux or FreeBSD X11 CLI acceptance, set `UNIC_NATIVE_CLIPBOARD_CLI` to
the absolute path of the sibling `unic`. To verify automatic text sync
in both directions, also set `UNIC_NATIVE_CLIPBOARD_SECOND_DISPLAY` to
a second isolated local X11 display. Both displays must use the same
Xauthority file. Use two Xvfb servers with `-noreset -nolisten tcp` so an
idle server retains its state between requests. Install `xclip` and run
the command above. The test uses two fresh profiles, matches fingerprints
and approves both synthetic peers. It checks each history origin and the
receiving X11 selection. Never point it at a personal desktop.
