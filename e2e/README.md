# End-to-end testing

Start with [available devices](CASES.md#choose-by-device), the [case index](CASES.md#find-the-owning-suite)
and the [development standard](../docs/guidelines/e2e-development.md).
Search by action, direction and final observation. Read the suite guide before execution.
The [research report](../docs/exec/reusable-e2e-research.md) explains coverage gaps and deferred work.

Before editing tests or their infrastructure, follow
[unic-e2e](../.agents/skills/unic-e2e/SKILL.md) and read the
[mandatory design rules](../docs/guidelines/e2e-development.md#before-editing-e2e-tests).

Read the [architecture](../docs/architecture/e2e.md) and follow the
[closest runnable sample](samples/README.md) before designing a case.

## Shared entry

Use Python 3.11 or later from the repository root. Select exact IDs.
List, plan and doctor read catalogs, tool paths and input availability.
They do not start tests or probe devices. Doctor reports missing names
without printing values. It cannot establish device readiness.

```sh
python3 -B e2e/run.py list
python3 -B e2e/run.py list syncpath
python3 -B e2e/run.py plan desktop audit-management sidebar-collapse
python3 -B e2e/run.py doctor cli content-formats
python3 -B e2e/run.py run cli content-formats pair-and-sync-text
python3 -B e2e/run.py run release changelog
```

The shared entry dispatches once to the owner. CLI, Desktop, Conflict,
Transfer UX, image intake, delivery, Paint and Safari take multiple
distinct IDs. Select one Real sync workload or Expo group per command.
The [twenty examples](samples/README.md) use these same selectors.
The Expo `native` group runs live, v1 and migration in order.

| Suite | Example selection after the suite name | Private inputs and conditions |
|---|---|---|
| engine, pasteboard, headless, actioncontent, bindings, tracecloud, release, packaging, syncpath | `list packaging` lists scope and archive | See the [isolated examples](samples/README.md#isolated-samples) |
| webinterop | `browser` | UC_WEBSITE and permission for public network tests |
| invite-protocol | `hello frames store restore-store proof boundary loss retry before-seal sealed grant both promoted drop-proof drop-proofs` | Go race toolchain, loopback only, no physical lab |
| engine | [delivery-matrix](#built-in-content-delivery) | Approved private LAN and loopback. Requires UNIC_LAN_E2E=1 and --lab-ready |
| engine | [dual-lan](#dual-lan) | All four LAN test families on one authorized host |
| invite-engines | `duplicate reapprove cut-again cancel-retry late-vote drop-proof drop-proofs restore-low restore-high restore-restart restore-wake restore-peer` | Go race toolchain, LAN interface, UNIC_LAN_E2E=1 and --lab-ready. Two local Engines |
| lan-invite | `automatic` | One [Windows](mobile-to-desktop/README.md#windows-and-android-invitations) or [Mac](mobile-to-desktop/README.md#automatic-lan-invitations) and Android selection per fresh pair |
| cli | `content-formats pair-and-sync-text` | Directory clipboards. Explicit LAN scripts require UNIC_LAN_E2E=1 and permission |
| desktop | `audit-management sidebar-collapse` | Native cases require recording permission. Guest cases also require GUEST and disposable clipboard cases need CONTROL_DIR |
| mobile | `shell/search --platform ios` | IOS_DEVICE and IOS_APP or ANDROID_DEVICE and ANDROID_APP. Use the matching platform |
| conflict | `E2E-01 E2E-03 --platform android` | Mobile inputs, matching ANDROID_FIXTURE or IOS_FIXTURE, UNIC_E2E_BIN and DERP_BIN |
| transfer-ux | `TX-01 TX-02` | Same as Conflict on iOS |
| intake | `png jpeg wrong-mime` | ANDROID_DEVICE with the [original-image prerequisites](../app/mobile/e2e/android-original-image.py) |
| ios-intake | `png gif` | IOS_DEVICE with a preinstalled Shell and fixture on a disposable simulator |
| shizuku | `minimal` | ANDROID_DEVICE, ANDROID_APP and ANDROID_FIXTURE on the isolated Shizuku image AVD |
| delivery | `text png --platform ios` | Mobile inputs, WINDOWS_VM, HOST_IP and GUEST_IP. Use the matching iOS or Android platform |
| paint | `png tiff` | iOS delivery inputs plus IOS_FIXTURE |
| safari | `png jpeg` | iOS delivery inputs. Start from Windows |
| real | `sync` or `pairwise` | REAL_LAB for the [multi-host workload](real/README.md). The narrow pairwise selection requires two hosts and one send per direction |
| ios-sync-latency | `hybrid_commit_tail` | IOS_LAB with the requested cases in the same order |

Use absolute paths. The Windows guest reads fixtures via the Mac home
share. Place cross-app output under the macOS home directory. Both doctor
and run check the selected tools and output location before dispatch.
For a restricted run, supply `--lab-ready` only after
obtaining the required authorization and exclusive resources. Consult
the owning suite before any device interaction. A missing prerequisite
returns 2. A failed run returns 1. Retain the printed private result and
its companion artifacts. Use the owning runner directly for additional
options such as Desktop shards. Android intake accepts `wrong-mime`
only after one or more positive formats. Select one Shizuku mode at a time.

## Find a replay

Run from the repository root unless the suite specifies another working directory.
These discovery commands do not deploy a worker or interact with devices.

```sh
rg -i 'clipboard|sync|paste' e2e/CASES.md e2e/cli/CASES.md app/desktop/e2e/CASES.md
make desktop-e2e-list SUITE=smoke
go run ./e2e/real plan --lab e2e/real/lab.example.toml
python3 -B e2e/ios-sync-latency/run.py --list-cases
```

Use the existing selector for the suite. For example, verify representation bytes in
isolated directories with the first command. Use the second for Desktop history interaction.
Read the [Desktop prerequisites](../app/desktop/e2e/README.md) before native execution.

```sh
UNIC_E2E=1 go test ./e2e/cli -run '^TestCLI$/^content-formats$' -count=1 -v
make desktop-e2e CASE=history-search-copy
```

For multi-device runs select a private lab and follow the [lab access rules](../docs/architecture/real-machine-testing.md#lab-access).
Do not deploy example addresses or use personal devices. Some flows reinstall apps or
replace clipboards. Confirm isolation, permission and ownership before any such step.
Use a fresh output directory for each run. Verify the selected case count, final assertions,
first failure and cleanup. Retain the suite report and checksums when supplied.
A listing, preflight, skipped test or successful build is insufficient evidence.

## Maintain the index

Use suite-qualified native selectors. Keep exact steps in the owning suite.

- For CLI or Desktop update the txtar header and regenerate its local index using
  the owning guide. Keep the root links to both catalogs.
- For a new top-level E2E directory add a local link in [CASES.md](CASES.md).
  Identify helpers and historical entries explicitly. For new mobile flows link each
  module under its owning scenario. A flow may be only one step.
- When adding a selectable scenario update its behavior, environment, entry and limits.
  Verify selector names against the runner and review any claims of physical coverage.
- Run `go run ./tools/docscheck`. It checks relative links, root directory coverage,
  mobile flow references and CLI/Desktop script membership. It does not execute cases,
  check prose against behavior or replace suite-specific catalog validation.
  Run these checks for the generated catalogs.

```sh
go test ./e2e/cli -run '^TestCatalog$' -count=1
python3 -B app/desktop/e2e/run.py catalog
```

To test the checker itself, stage the intended inputs or use a clean checkout.
Run `bash tools/docscheck/e2e-catalog.sh` from the root with Git, Go and shasum.
It builds the staged tree in a disposable local clone, introduces six catalog faults
and restores the catalogs. Inspect the printed directory under `.cache/` for the
source tree ID, accepted and rejected reports and SHA256SUMS.

## Built-in content delivery

Run the [content and route matrix](CASES.md#delivery-route-matrix) with
`UNIC_LAN_E2E=1 python3 -B e2e/run.py run engine delivery-matrix --lab-ready`.
It requires a private LAN with multicast and two disposable Engine profiles.
Every row must pass on all five paths. Use the individual Go selectors for
diagnosis and retain the full group receipt for acceptance.

## Dual LAN

Use the shared Engine group for same-host LAN acceptance. It runs the twelve
invitation fault and recovery cases once, then all bilateral approval subtests,
explicit LAN file transfers and both nearby initiators. Each uses Go race
checks. The host needs a private LAN interface with multicast. Only run after
permission and isolation are confirmed.

```sh
python3 -B e2e/run.py plan engine dual-lan
UNIC_LAN_E2E=1 python3 -B e2e/run.py run engine dual-lan --lab-ready
```

The printed `engine-*/result.json` records the group. Its sibling directory
`invite-engines-*/` contains the original invitation receipt for offline
[matrix checks](../formal/README.md#检查验证追踪矩阵). Use the individual
selectors in [CASES.md](CASES.md) for diagnosis. Physical devices, multi-host
fixtures and special network configurations require separate acceptance.
