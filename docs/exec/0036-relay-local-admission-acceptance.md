# Hybrid Relay Local Admission and Async Quota Settlement — Acceptance Receipt and Measurement Plan

- Scope: Contract and repeatable acceptance receipt for [Hybrid Relay Contract §3.2a](../contracts/hybrid-relay-contract.md#32a-实例准入控制官方-cloud-api-key-与自部署防白嫖) and [0036 Hybrid Relay](../decisions/proposed/0036-hybrid-e2ee-relay-and-p2p-handoff.md) (Phase 3 hosted rollout and physical-device acceptance remain open; decision `0036` stays in `docs/decisions/proposed/`).
- Verdict: **`PASS` within isolated local dual-Worker and client/daemon acceptance (`Gate 3 r4`); production cutover, live COS/R2 runs, and physical-device E2E remain `NOT_RUN`.**
- Planning / Gate References (external Lody sessions, not stored in repo):
  - Planning session: `de2901b0-9766-4ffc-bbbd-cd197577437a`
  - Gate 3 r4 passing receipt & machine-readable evidence: session `4e12a8a7-8333-4be4-b53c-90dbc8959811`, `gate3-r4/RECEIPT.md` (`receipt.json`, `source-recheck.json`, `reproduce.sh`)
  - Prior Gate 3 initial failure receipt: session `4e12a8a7-8333-4be4-b53c-90dbc8959811`, `gate3/RECEIPT.md` (see Appendix A)
- Audited Source Identities (per `gate3-r4/source-recheck.json`):
  - `UniClipboard/relay` (`feat/relay-local-quota-projection`): `548c2f1025abc675c15efd526ed3173a513efc02` (45 paths; tracked diff SHA-256 `c7d2dd735e56023650d986a80de0d8864e183b3c296444b3083e3807d18247cc`; Relay entry bundle SHA-256 `2d528450c0095047bd3b5fb6f1ab06caa5062f6f5fe721012164a5f2fee9eb10`)
  - `UniClipboard/uc-cloud` (`feat/relay-projection-settle`): `f2011545f97edc18b16a374b8eaa256e6a6fdf3b` (190 paths; tracked diff SHA-256 `4bc4d3beaf76eea8d3afc31ad2216e36998a5346f4ddb7a1d4795ddefce7b3f3`; application handler SHA-256 `5adb46899ca47ebb3795c10094e61793a17f3ba6a28aaa6598652a7fc445cf69`; scheduled wrapper SHA-256 `48f501c7a666698bfa1c9fa7d632d3d8708f62a575f82196e6bae724a6610f27`)
  - `UniClipboard/UniClipboard` (`docs/relay-local-admission-contract`): `1b761dc2c493eaa593ab6c779a94dcc27a257ff7` (3,232 paths; documentation/contract changes only)
- Date: 2026-11-29

## 1. Pre-Cutover Baseline Measurements (`quota-trace.json`)

The pre-cutover baseline trace captured from Cloudflare Workers Observability and D1 spans (`uniclipboard-hyper-relay` and `uc-cloud`, `2026-11-29T15:31:09.000+08:00` to `2026-11-29T15:31:14.000+08:00`, archived in [pre-cutover-quota-trace.json](evidence/relay-local-admission/pre-cutover-quota-trace.json)) records the cost of synchronous Cloud verification and quota reservation during a single `POST /v1/relay/mailboxes/{mailbox_id}/transfers` request:

| Span / Metric | Duration (ms) | Notes |
|---|---:|---|
| Relay `create_wall_ms` | 537.0 | `create_response_at: 2026-11-29T15:31:11.768+08:00`, ray prefix `3f2baf23db` |
| Relay `cloud_quota_ms` | 518.0 | `96.5%` of total transfer creation wall time (`537 - 518 = 19 ms` local Relay work) |
| Cloud `service_binding` | 505.0 | `15:31:11.250` → `15:31:11.755`, ray prefix `3f2baf23db` |
| Cloud `wrapper_fetch` | 504.0 | `15:31:11.250` → `15:31:11.755`, ray prefix `724145ae6e` |
| Cloud `api_handler` | 481.0 | `15:31:11.258` → `15:31:11.739`, ray prefix `724145ae6e` |
| D1 step 1: `Relay key lookup` (`d1_all`) | 159.0 | `15:31:11.258` → `15:31:11.418` |
| D1 step 2: `Device session lookup` (`d1_all`) | 156.0 | `15:31:11.418` → `15:31:11.574` |
| D1 step 3: `Quota reservation transaction` (`d1_batch`) | 165.0 | `15:31:11.574` → `15:31:11.739` |
| `d1_total_ms` | 480.0 | Three sequential D1 round-trips |
| `relay_quota_minus_d1_ms` | 38.0 | Binding/Worker overhead outside D1 waits |

Trace scope limits preserved from the source capture: the measurements cover one request; D1 span durations include caller-side waits; the trace identifies the wrapper outbound fetch without establishing why the wrapper made it.

## 2. Verified Isolated Local Acceptance (`PASS`)

### 2.1 `UniClipboard/UniClipboard` Client, Engine, CLI, Desktop, and Mobile Go Suites (`PASS`)

All commands below ran against the isolated `UniClipboard` worktree without modifying business code or touching physical devices / active development processes (`TMPDIR=/private/tmp` keeps `os.OpenRoot` file-cache checks in `engine/file_cache.go` free of macOS `/var -> /private/var` symlinks):

| Check | Command | Outcome | Coverage |
|---|---|---|---|
| Core Relay & Cloud packages | `go test -race -count=1 ./internal/relaycrypto ./internal/relayclient ./internal/relayserver ./internal/cloudauth` | `PASS` (`relaycrypto` `1.476s`, `relayclient` `2.084s`, `relayserver [no test files]`, `cloudauth` `1.537s`) | Direct-to-S3 control/data split, header stripping & SSRF protection, inline `download_grant` fallback, HTTP `503` → `unavailable` mapping, OAuth/PKCE & `uc_dc_` rotation, `NormalizeAdvertisedRelayURL` |
| Full Engine + Hybrid Relay + Boundary | `TMPDIR=/private/tmp go test -race -count=1 ./engine` | `PASS` (`123.882s`) | `engine/boundary_test.go`, P2P-online zero-HTTP, 0-wait single/multi-chunk fallback, revocation, mid-receive `DiscardReceive`, Level 3 P2P handoff, P2P drop reverse fallback, 0040 chunk-ack probe qualification, receipt-before-cleanup |
| CLI Cloud command unit tests | `TMPDIR=/private/tmp go test -race -count=1 ./app/service/cmd/unic -run 'Cloud\|Relay\|relay' -v` | `PASS` (`TestRunCloudLoginStatusAndLogout`, `1.354s`) | `unic cloud login` / `status` / `logout` JSON output and config handling |
| Real-process CLI + Daemon Cloud/Relay E2E | `TMPDIR=/private/tmp UNIC_E2E=1 UNIC_E2E_ARTIFACTS=.cache/relay-e2e go test -race ./e2e/cli -run '^TestCloudRelayCredentialLifecycle$' -count=1 -v` | `PASS` (`19.39s` test / `35.684s` package) | Real `unic` + `unicd` binaries with TLS mock Official Relay, SelfHost-A/B, and mock Cloud: silent background rotation, non-blocking in-flight requests, `401` single-retry + 30s cooldown, cross-origin redirect block, official/self-hosted origin isolation, 503 outage hold across restart, logout fallback to `uc_ak_`, authoritative revocation → `reauth_required`, zero secret leaks |
| Desktop UI Cloud/Relay tests | `TMPDIR=/private/tmp go test -race -count=1 ./app/desktop/internal/desktopui -run 'Cloud\|Relay\|relay' -v` | `PASS` (`2.989s`, 3 tests) | `TestRelaySettingsGroupRenderAndInteractions`, `TestRelaySettingsOfficialStatesToggleAndStability`, `TestCloudAccountLoginPersistsSessionAndProvisionsRelay` |
| Isolated Desktop view-mode E2E | `TMPDIR=/private/tmp python3 app/desktop/e2e/run.py run --case settings-cloud-relay` | `PASS` | Frozen-source `unicd` + Desktop view-mode settings isolation, TLS origin binding, `env_access_key_set` projection, and zero secrets |
| Mobile Go binding Cloud/Relay tests | `(cd bindings && GOWORK=off TMPDIR=/private/tmp go test -race -count=1 ./mobile -run '^TestMobile(Relay\|Cloud)' -v)` | `PASS` (`2.868s`, 6 tests) | `mobile-relay-secret` target-bound persistence, non-default HTTPS origin, Cloud outage hold, non-blocking slow renewal, `401` revocation loop |
| Documentation & diff hygiene | `go run ./tools/docscheck` and `git diff --check` | `PASS` (verified after final edit) | Zero broken links, zero archive references, `headless.md` `verified` updated, clean diff |

### 2.2 Isolated Dual-Worker Cross-Repo Acceptance (`Gate 3 r4 PASS`)

The dual-Worker harness ran the compiled `UniClipboard/relay` Worker and actual `UniClipboard/uc-cloud` OpenNext Worker (with its checked-in scheduled handler) as separate loopback HTTP processes with persistent D1/Durable Object state, a local S3-shaped HTTP fixture, and a temporary Go reference helper (`SealEnvelope`, `VerifyEnvelope`, `OpenCEK`, `OpenChunk`):

| Gate Case | Result | Key Observed Evidence (`gate3-r4/RECEIPT.md` & `receipt.json`) |
|---|---|---|
| `V-R1` Forward lost reply across UTC boundary | `PASS` | Signed `35`-byte encrypted transfer completed upload, commit, download, and ACK (`first: 200`, `committedReplay: 409`, `fullQuotaNew: 429`); D1 settled one `35`-byte charge (`finalBilled: 140`, single `reservation_id` UUID across D1 and both Relay DOs, `monthAcrossD1AndBothRelayDos: 1793491200000`). |
| `V-R2` Reverse rollback & full quota | `PASS` | Prior-month Account DO debit (`oldBilled: 35`, `originalMonth: 1790812800000`) recovered at `200` after rollback with original UUID and original billed month even after new-month quota filled (`currentBilled: 140`, `newAtFullQuota: 429`). |
| `V-R3` Local cross-month replay & ignored caller timestamp | `PASS` | Account DO used its own authoritative UTC month (`1796083200000`, ignoring caller `1798761600000`); once exhausted at `140` bytes, prior-month replay returned `200` with original UUID & month (`oldMonth: 1793491200000`), while distinct new create returned `429`. |
| `V-R4` Revocation, conflict & quota upgrade | `PASS` | Real Cloud `401` retained intent for same-account replacement (`200`); modified envelope/bytes returned `409`; historical settlement & import mismatches returned `"conflict"` / `409` / `503` blocking activation; definite `429` cleared uncharged intent on both authorities and charged once (`70` bytes) after quota upgrade. |
| `V10` + `V10a` + `V11a` Forward cutover (`epoch=1`) | `PASS` | Cloud froze at `70` bytes (`legacyDeniedAfterFreeze: 503`); Relay imported frozen `used_bytes` and settled `140/140` (`quota: 140`); two restart recovery phases (`forwardPausedThroughRecoveryMs: 28232`) preserved single authority; stale snapshot/epoch returned `409`. |
| `V11` + `V10a` + `V11a` Same-month rollback (`epoch=2`) & reactivation (`epoch=3`) | `PASS` | Settled `175/175` (`quota: 175`); during draining pauses, new official creates & issuances returned `503` with `Retry-After: 5` while in-flight data-plane transfers and ACK completed; mid-handoff worker terminations converged cleanly without dual-write (`pendingDrainDenied: 409`, `routeResumeGuard: 503`); UTC rollover restaging (`oldEpoch: 7` → `newEpoch: 8`) passed. |
| `V4` + `V5` + `V7` Cold start, `70.249s` offline, concurrency & simulated 31-min clock | `PASS` | Relay cold-started during a **`70,249 ms` (`70.249s`)** Cloud disconnect and completed the foreground chain with **`0` foreground Cloud calls**; 7 concurrent requests returned `[200, 200, 200, 200, 429, 429, 429]` (`175` bytes); simulated 31-minute clock advance (`1,860,000 ms`, `actualElapsedThirtyMinutes: false`) allowed valid credential (`200`, `0` Cloud calls) and rejected expired credential (`401`). |
| `V12`–`V15` Gate 3 defect closures | `PASS` | `V12` aged-month settlement idempotency (`settled`, `settled`, `conflict`, `35` bytes, `1` row); `V13` strict `"relay"` scope (`NULL` → `403`, mixed batch `200`, `"relay:other"`/`"*"` admission `403`); `V14` post-`ACK`/post-`DELETE` replay returned `409` (`70` bytes, `2` rows); `V15` failed issuance left active slot count `1` (`[2, 1]`) and scheduled handler delivered `2` queued events (`200`). |
| `V2/V16` & Static/Cleanup Audits | `PASS` | Relay typegen/typecheck + `56` Vitest + `go vet` + `go test -race` passed; Cloud `21` Vitest + OpenNext/D1 `e2e:local` passed; non-official path completed (`35` bytes, `0` Cloud calls); `0` leftover workers/listeners and `0` leaked secrets across log scans. |

### 2.3 Simulation vs Real-Measurement Boundaries

- Gate 3 r4 verified compiled Workers over **loopback HTTP** against **local S3-shaped storage fixtures**, **synthetic D1/DO state**, **simulated 31-minute clock advancement (`1,860,000 ms`)**, and **staged cross-month fixtures** (`actual-UTC-rollover`, `actual-30-minute-outage`, `real-COS-R2`, `production`, `production-scheduler`, `production-latency`, `physical-devices`, and `native-ui` all remain `NOT_RUN`).
- No production Cloudflare deployment, production Service Binding, or production cutover toggle was executed.

## 3. Physical-Device & Production Measurement Plan (`NOT_RUN`)

### 3.1 Target Scenario: iOS `"Unic 测试"` → Development Desktop History Send (COS Direct / Official Fallback)

- **Status**: `NOT_RUN` (requires production/staging deployment of `UniClipboard/uc-cloud` + `UniClipboard/relay`, bidirectional Cloudflare Service Bindings, external scheduler wiring, real COS/R2, and physical iOS `"Unic 测试"` paired with an isolated development macOS Desktop profile).
- **Isolation Guard**: Run development macOS Desktop with a dedicated `UNIC_HOME=<isolated-test-profile>` (separate from the user's normal profile and active dev processes) and enable `logging.level = "debug"` on both peers for local `sync.relay_send` / `sync.relay_receive` timing logs. Force official Relay fallback by keeping Tailcat P2P offline/blocked or backgrounding/suspending P2P while `sync.relay.enabled = true` and `sync.relay.url = ""` (official `https://relay.uniclipboard.app`, routing to Tencent COS in mainland China).
- **Payloads**: (1) small text/image (`<= 2 MiB`, `total_chunks = 1`); (2) multi-chunk PNG/file (`> 2 MiB`, `total_chunks >= 3`).
- **Required Measurement Points & Assertions** (correlate via `ray_sha256_prefix`, `sync.relay_send` / `sync.relay_receive` local `DEBUG` logs, and Workers telemetry; never log raw keys, presigned URLs, or clipboard payloads):

| Point ID | Where Measured | Metric / Observation | Target / Pass Criterion |
|---|---|---|---|
| `M1_client_create` | iOS `"Unic 测试"` `sync.relay_send` (`relay_step="transfer_create"`) | Client wall time for `POST /v1/relay/mailboxes/{mailbox_id}/transfers` | Significantly below pre-cutover `537 ms` baseline (no `518 ms` Cloud RPC stall) |
| `M2_relay_create_wall` | `uniclipboard-hyper-relay` observability | `create_wall_ms` for `POST .../transfers` | Only local DO/storage validation + balance deduction + presign (vs `537 ms` baseline) |
| `M3_cloud_calls_transfer_chain` | `uc-cloud` observability (`worker_scripts: ["uc-cloud"]`) | Count of `uc-cloud` calls during `POST .../transfers`, `POST .../upload-url`, `POST .../commit`, `GET .../events`, `GET .../transfers`, `GET .../chunks/{index}`, COS `PUT`/`GET`, `POST .../ack`, `DELETE` | **Exactly `0`** (`0` D1 lookups in foreground transfer chain vs `3` D1 steps / `480 ms` pre-cutover) |
| `M4_cos_put` | iOS `"Unic 测试"` `sync.relay_send` (`relay_step="object_put"`) | Direct presigned `PUT` latency to COS without `X-Unic-*` or `Authorization` headers | HTTP `200`/`204`; zero relay headers forwarded |
| `M5_chunk_commit` | iOS `"Unic 测试"` `sync.relay_send` (`relay_step="chunk_commit"`) | `POST .../commit` latency (`HeadObject` + SSE `chunk_ready`) | HTTP `204`; target reaches `ReceiptStage="relay_stored"` (`TransportRoute="relay"`) |
| `M6_desktop_receive` | Development Desktop `sync.relay_receive` (`sse_connect` / `chunk_ready` → `download_inline` or `download_chunk` → commit) | Time from `chunk_ready` to Desktop history item commit (`OperationReceive` completion) | Single history item committed on Desktop with exact byte length and matching SHA-256 |
| `M7_relay_ack` | Development Desktop `sync.relay_receive` / Relay logs | `POST .../ack` cleanup (`DeleteObject`) | HTTP `200`/`204`; object removed from COS |
| `M8_async_settle` | Relay → `uc-cloud` background logs (`POST /api/relay/v2/quota/settle`) | Asynchronous settlement of persisted `reservation_id` outside transfer path | `results[].status == "settled"` matching `subject`, `month_start_ms`, and charged `bytes` |

## 4. Minimal Repeatable Replay Commands

### 4.1 `UniClipboard/UniClipboard` Local Client & Documentation Checks

```sh
go test -race -count=1 ./internal/relaycrypto ./internal/relayclient ./internal/relayserver ./internal/cloudauth
TMPDIR=/private/tmp go test -race -count=1 ./engine
TMPDIR=/private/tmp UNIC_E2E=1 go test -race ./e2e/cli -run '^TestCloudRelayCredentialLifecycle$' -count=1 -v
TMPDIR=/private/tmp go test -race -count=1 ./app/service/cmd/unic -run 'Cloud|Relay|relay' -v
TMPDIR=/private/tmp go test -race -count=1 ./app/desktop/internal/desktopui -run 'Cloud|Relay|relay' -v
TMPDIR=/private/tmp python3 app/desktop/e2e/run.py run --case settings-cloud-relay
(cd bindings && GOWORK=off TMPDIR=/private/tmp go test -race -count=1 ./mobile -run '^TestMobile(Relay|Cloud)' -v)
go run ./tools/docscheck && git diff --check
```

### 4.2 Gate 3 r4 Dual-Worker Suite (Run from Gate 3 r4 Evidence Directory)

Prerequisites: Node `22.23.4`, `pnpm 10.32.0`, Go toolchain, Wrangler `4.168.0`, and isolated source scratch recreated via `snapshot.sh` / verified against `cloud.bundle.sha256` and `relay.bundle.sha256`:

```sh
bash reproduce.sh "$scratch" signed-r1
bash reproduce.sh "$scratch" billing
bash reproduce.sh "$scratch" edge
bash reproduce.sh "$scratch" all
bash reproduce.sh "$scratch" additional
bash reproduce.sh "$scratch" clock
```

## Appendix A · Prior-Round Failure Evidence (Preserved)

1. **Gate 3 r1 initial verification (`gate3/RECEIPT.md`, `FAIL`)**:
   - `V10` overdraft **`175 / 140` bytes**: Two legacy Cloud charges consumed `70` bytes; a newer usage snapshot with unchanged account `revision` failed to advance Relay's ledger, letting 3 additional 35-byte creates succeed (`175` settled against `140` quota).
   - `V11` rollback/reactivation overdraft **`210 / 175` bytes**: After draining `35` bytes before rollback and Cloud adding `70` bytes to `105`, reactivation with bumped `revision` did not carry Cloud usage into the previously activated DO ledger and admitted 3 more creates (`210` against `175` quota).
   - `V12` cleanup erased settlement idempotency (replaying `36` bytes returned `"settled"` instead of `"conflict"`).
   - `V13` Relay admitted `"relay:other"`/`"*"` while rejecting batches containing legacy `NULL` scopes with `400` (`503` at caller).
   - `V14` replay after `ACK` charged twice (`35` → `70` bytes in D1).
   - `V15` failed manual issuance (`503`) left active slot count incremented (`1` → `2`) without returning a key.
   - `first/dual-1` harness observations: initial direct transfer returned `502` before adding S3 conditional `CopyObject` to the local storage fixture, and early revocation checks polled before the eligible outbox retry backoff deadline.
2. **Gate 3 r4 first-attempt fixture runs (`gate3-r4/first/results.json`)**:
   - The initial `V-R4` attempt held a request past Relay's 5-second timeout (though the actual Cloud route later returned `401`) and expected a per-record array on a batch-level HTTP `409`; `r4/results.json` corrected the fixture timing and assertion without changing product source or Worker builds.
