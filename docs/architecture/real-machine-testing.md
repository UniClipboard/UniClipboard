---
paths:
  - .github/devloop.yml
  - e2e/realconfig
  - e2e/sourcecapture
  - e2e/real
  - e2e/testderp
  - e2e/ios-sync-latency
  - e2e/mobile-to-desktop/derp
  - e2e/twohost/README.md
  - e2e/twohost/compare.py
  - e2e/twohost/summarize.py
  - Makefile
  - tools/docscheck
---
# Real end-to-end testing

The repository provides one harness entry point for CLI and service tests across configured hosts and native image-send tests across two iOS simulators.

## Current implementation

`e2e/real` builds one Go program with controller and native worker roles. In the `sync` suite, a TOML inventory declares node labels and `local`, `ssh`, or `parallels` (`prlctl`) transport. Operating-system roles are discovered, not encoded in scenarios. OpenSSH supplies host authentication, credentials and jump-host behavior; Parallels nodes use an ephemeral token-authenticated host-bridge socket and local artifact transfer without requiring SSH or shared folders. Remote hosts do not need Go or Python.

The benchmark mode accepts only pairwise or mesh transfer workloads. It replaces lab aliases with ordinal labels. For distinct devices only, a private per-invocation challenge checks machine continuity across rounds and revisions. Only public controller evidence enters the benchmark directory. The controller can retain private state when requested or when node cleanup fails. The unified runner separately cleans up its local temporary directory. The unified command removes the private inventory and challenge after both sides finish.

The controller and unified benchmark command share Git input selection, safe link materialization and file verification in `e2e/sourcecapture`. The benchmark command supplies a frozen tree for each side of a revision comparison.

The controller snapshots tracked repository files and untracked production/harness inputs before building anything. Repository-internal file symlinks are materialized; external links are rejected. Workers and production programs are compiled from the private snapshot with CGO and VCS stamping explicitly disabled. The public manifest binds source hashes and actual artifact hashes. Later edits to the original checkout do not enter an active run.

The worker owns a temporary profile, private local socket and child service. It exposes a closed JSON-over-stdio control interface over the local process pipes or persistent SSH. The measured content path stays inside production unic/tailcat. Fixtures are prepared before submission timing begins. The production CLI submits text/PNG/files with `unic send --to all`, lists receives with `unic recv list`, and exports received history with `unic history export`. HTML plus its plain-text representation uses a test-only production-local-API injector. Every expected receiver must export matching part counts, MIME types, sizes and SHA256 values; dispatch admission alone is insufficient.

`doctor` checks connectivity, platform, run-salted machine identity, temporary storage and worker hashes. Aliases pointing at the same machine fail unless the operator explicitly selects the shared-host control mode, which is marked in the manifest. OS machine identities do not attest physical hardware or exclude virtualization.

Only a shared-host benchmark run (`sync.local`) starts a [loopback DERP](../../e2e/testderp/server.go) and passes its map to both local profiles. The manifest records this constraint. Device benchmarks and ordinary lab runs keep their existing network configuration. Pairing failures identify export, submission or the approving role without exposing CLI arguments.

`pairwise` runs each selected pair with other services stopped. `mesh` pairs all nodes and measures each sender against every other receiver. A two-node mesh also supplies its isolated pair baseline. `contract` covers commit/idempotency, explicit mutual approval, processor annotations and sync policy. `isolation` seeds history, restarts services, checks existing identity/trust/history without reapproving missing trust, checks offline recovery without backlog replay and checks revocation while surviving nodes continue syncing.

The two-node `binding-policy` scenario exercises directional content policy, revision checks, channel limits, and path pause and resume over Tailcat. It sends both clipboard observations through the production adapter API and explicit sends through the CLI. The `transfer-progress` scenario checks monotonic byte progress, receiver acknowledgments, concurrent transfers in both directions, and receiver discard with the session preserved.

Pairing uses `unic device addr`, `device add` and `device approve`. Revocation uses `unic device remove`.
Commit lookup uses `unic dev submission`. Explicit `--to all` selects paired-device synchronization; omitting `--to` starts a temporary transfer outside this harness catalog.
The worker starts a standalone `unicd`, so CLI commands borrow its service rather than own a CLI-temporary generation.

Native clock exchanges bracket each payload cell. A remote-to-remote sample combines both node clock bounds, timestamp quantization and observed drift. Raw point estimates and bounds remain distinct from controller-monotonic export-verification time. Network route remains unknown unless independently observed.

## DevLoop execution resources

[Repository policy](../../.github/devloop.yml) declares verification profiles.
[DevLoop](../guidelines/devloop.md#execution-resources) owns private machine
inventory, discovery, load selection, exclusive locks per execution account on each host, source transfer and
output collection. The CLI can run foreground commands independently of issues.
A manual run snapshots current tracked files. Candidate verification uses the
trusted base policy and one immutable candidate tree for all matching profiles.
Profiles can run on different machines. Each profile needs one host with all
its capabilities. A successful probe grants no device or desktop permission.

Windows visual checks require an authorized reservation and a matching interactive
desktop session. SSH access alone is insufficient. The multi-host real harness
retains its own inventory, acceptance rules and evidence.

The [scenario index](../../e2e/CASES.md#real-sync-scenarios) identifies the lab
selectors and coverage limits. The [development standard](../guidelines/e2e-development.md)
requires evidence of the observed endpoints. Separate profile successes cannot establish
a transfer. The controller records the actual participants and observations.

## iOS simulator acceptance

The `ios-sync-latency` suite uses a strict lab inventory with two distinct,
booted iOS simulator UUIDs and a prepared `app.uniclipboard.UniClipboard.dev`
Simulator build. It uses the common
`plan`, `doctor`, and `run` commands. Device preflight is read-only.
The controller freezes the runner and Go fixture inputs. The simulator
runner checks the installed App hashes against the prebuilt input.

The mobile E2E driver long-presses the image in the sender's history and taps Send To.
The two embedded Engines use fresh profiles, local DERP, and a controlled
Relay fixture. The receiver's stored PNG and the sender's authenticated
receipt determine delivery. The simulator-only Go overlay paces P2P part
reads after the session selects the framed or legacy reader and before
payload decoding. Paced cases verify read samples covering the complete PNG
and an elapsed time consistent with the configured bandwidth. The report
records both elapsed times and labels the endpoints as iOS simulators. Native
operation captures and public checksums remain available after the controller
removes its private directory.
[iOS lab configuration and replay](../../e2e/real/README.md#ios-simulator-image-send)

## Directory CLI acceptance

The optional directory payload catalog uses deterministic semantic, 1,024-small-file and 16 MiB fixtures. Production CLI export reconstructs roots in separate indexed containers. The worker independently walks each root and compares root names, relative paths, directories, file sizes and SHA-256. It never treats the received manifest as the expected filesystem oracle.

The two-node directory failure catalog observes production submission stages and receiver staging bytes before injecting cancellation, source mutation, receiver stop or revocation. It verifies bounds, offline no-replay, fresh recovery, concurrent text progress and user-owned exports across history deletion/restart. Worker-owned CLI children are tracked and reaped during cleanup. Sampled RSS, Linux descriptor observations and owned staging counts supplement process/socket/profile cleanup. Unavailable measurements stay explicit. Management binary deployment uses compressed SCP; content still uses unic/tailcat.

Exact fixtures, predeclared budgets and remaining native boundaries are in the [directory CLI inventory](../exec/0024-cli-failure-inventory.md). The [operator guide](../../e2e/real/README.md#directory-cli-catalog) defines replay configuration. This catalog does not establish system clipboard copy/paste.

## CLI and service invariants

- Test code never installs a service or uses a user's normal profile or system clipboard.
- Every run builds from one frozen source snapshot and verifies deployed program hashes.
- Host credentials and raw node paths remain in private artifacts, never public receipts.
- Pairing compares both fingerprints before approving either side; introductions do not bypass approval or forward content.
- A measured transfer passes only after every expected receiver exports matching content exactly once within the observation window.
- Expected measurement counts must match completed measurements before a run passes.
- Source, worker, deployment, synchronization and cleanup failures remain distinguishable failures; required hosts are not silently skipped.
- Service stop first checks its observed generation and owned PID, then uses the existing local stop API. Signal/termination fallbacks are recorded.
- The worker checks process exit and private socket unavailability before reporting a stop complete.
- Successful and failed runs remove their owned node profiles, remote bootstrap programs and controller private directory by default. Public evidence remains. `--keep-private` explicitly retains private artifacts after stopping services. Cleanup errors fail the run and preserve controller recovery inventory. Historical runs are not swept.
- Control EOF or an expired idle lease stops the owned service. Heartbeats keep idle workers alive during other nodes' work.
- A public report must include per-target outcomes, receiver timeouts, cleanup failures and timing uncertainty. No raw logs, pairing tickets, addresses or test content are copied into it. The sentinel scan covers captured daemon stdout/stderr, not persistent structured logs in the private profile.

## Code map

| Path | Responsibility |
|---|---|
| `.github/devloop.yml` | DevLoop verification profiles and platform requirements |
| `e2e/real/main.go`, `config.go` | Commands, strict inventory, preflight, scenario selection and lifecycle |
| `e2e/real/ios_latency.go`, `e2e/ios-sync-latency` | Native simulator suite dispatch, fixture setup, `@e2e-dev/mobile` flow and receipt |
| `e2e/real/source.go` | Snapshot isolation, target builds and source/artifact identity |
| `e2e/real/transport.go`, `protocol.go` | Local/SSH worker control, deployment and ordered responses |
| `e2e/real/worker.go` | Owned service, local API/CLI operations, exports and cleanup |
| `e2e/real/machine_*.go` | Platform-specific machine and disk probes |
| `e2e/real/fixtures.go` | Reproducible fixture bytes, valid PNG and multiple representations |
| `e2e/real/scenarios.go` | Pairing, isolated links, fanout, contracts and failure isolation |
| `e2e/real/report.go` | Public manifests, raw measurements, reports and checksums |

## Specifications and operation

See the [inventory and commands](../../e2e/real/README.md), [local service contract](../contracts/local-service-contract.md), [headless architecture](headless.md), and [pipeline architecture](pipeline.md).

The [documentation review](README.md#verification) records the implementation baseline in Git. Physical-host receipts bind the exact source hashes and programs tested by each historical run.

The documentation checker excludes generated `.cache` trees, as it excludes other build-output directories. Frozen source copies and test artifacts there are not living repository documentation.

## Gaps

Native system clipboard access, additional mobile scenarios and physical iOS devices remain outside the iOS simulator catalog. Concurrent senders, additional pairing graphs, physical macOS AppKit `NSWorkspaceDidWakeNotification` delivery and physical Wi-Fi switching remain outside the CLI catalog (the optional `wake-refresh` scenario with `transport = "parallels"` exercises real-Tailcat connection refresh, `POST /v1/network/changed` half-open detection, and VM freeze/resume recovery). Abrupt power loss and bounded idle crash detection are not part of cooperative service-stop acceptance. Controller operating systems require separate native acceptance even when their target workers have been verified. Actual CLI platform coverage and retained failures are recorded in the [acceptance receipt](../exec/real-machine-harness.md).


## Two-host transfer comparison

The [comparison workload](../../e2e/real/lab.twohost.example.toml) uses
the existing contract, pairwise and isolation stages. Each host sends
twelve CLI payloads and three two-part HTML payloads in each of three
rounds. Restart checks retain the ordered history parts and tags. Each
host exports a fresh delivery after restart. Revocation has a four-second
negative observation window. The [offline comparison](../../e2e/twohost/compare.py)
pairs 72 CLI timings from matching builds and verifies the 18 Real HTML
deliveries separately. The comparison requires distinct hosts, successful
private cleanup and a graceful worker stop. Reports without export
digests or history IDs support rendering only. [Historical rendering](../../e2e/twohost/summarize.py)
does not contact a host. Shared-host runs provide process evidence only.
