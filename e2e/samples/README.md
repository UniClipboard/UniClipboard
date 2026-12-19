# Replay one architecture sample

Start with the [four responsibilities](../../docs/architecture/e2e.md).
Use Python 3.11+ and a Git checkout at the candidate revision. Export only
the selected lab inputs. Read the linked suite requirements before running.
Run from the repository root. Append the first column to `python3 -B e2e/run.py run`.

```sh
python3 -B e2e/run.py list cli
python3 -B e2e/run.py run cli content-formats
```

The [shared entry](../run.py) invokes the linked Scenario through its native suite.
The Driver column identifies the operation boundary. The Lab column identifies
the role binding. Read only the relevant row and its sources. Reuse the native
selector for new cases.

## Isolated samples

Run serially. Use a clean disposable checkout for packaging and release.
Follow [resource policy](../../docs/guidelines/devloop.md#execution-resources)
for heavy builds. Set up the candidate Git metadata in an isolated resource
copy before starting suites that depend on Git. Preserve the transferred files.
Use the platform and toolchain prerequisites of each owner.

| Argument | Scenario and required observation | Driver | Lab |
|---|---|---|---|
| `engine verified-image-write` | [Verified image write](../../engine/clipboard_echo_e2e_test.go) blocks marked echoes without a new send or history item | Engine apply and capture | Two synthetic peers |
| `pasteboard image-echo` | [Native image echo](../../internal/nativeboard/image_echo_e2e_test.go) blocks marked writes but accepts independent copies | Native writer and observer | Private named macOS pasteboard only |
| `cli content-formats` | [Content formats](../cli/testdata/content-formats.txtar) preserve HTML, text, PNG and file bytes | [testscript commands](../cli/e2e_test.go) | Two directory clipboards |
| `headless migration-tags` | [Migration tags](../headless/migration_tags_test.go) survive a daemon restart without cross-tag contamination | Production CLI and daemon | Temporary legacy profile |
| `actioncontent content-process` | [Action cancellation](../actioncontent/action_test.go) preserves the process and audit lineage | Plugin subprocess | Synthetic content and admission marker. Run the whole parent because cancellation consumes earlier state |
| `bindings local-commit` | [Local save](../../bindings/e2e/local-commit/main.go) reopens four items without a send | Mobile binding | Separate writer and reader processes |
| `syncpath reconnect` | [Listener restart](../syncpath/reconnect_test.go) preserves client identity and refuses a dial during outage | Tailcat listener and dialer | Private DERP with direct UDP disabled |
| `syncpath peer-isolation` | [Peer isolation](../syncpath/reconnect_test.go) delivers on the first tunnel while the second stays active | Tailcat peer push | Two listeners on a shared relay |
| `tracecloud local` | [Trace export](../tracecloud/README.md) correlates spans and rejects private canaries | Production CLI and daemon | Local TLS collector only |
| `desktop sidebar-collapse` | [Sidebar collapse](../../app/desktop/e2e/cases/sidebar-collapse.txtar) preserves geometry through reversal | BoardUI view | Software rendering only |
| `desktop audit-management` | [Audit management](../../app/desktop/e2e/cases/audit-management.txtar) distinguishes cancel from confirmed clear across restart | Desktop process commands | Private service profile |
| `packaging scope` | [Package selection](../packaging/package_scope.py) rejects irrelevant changes and includes mixed targets | Workflow classifier | Temporary Git merge previews |
| `packaging archive` | [Native archive](../packaging/test_package.py) verifies real package contents and rejects tampering | Desktop package tool | macOS or Linux with native build prerequisites. No installation |
| `release changelog` | [Changelog lifecycle](../release/prepare_release_test.py) initializes, renders, validates and parses the release branch | Release CLI | Temporary Git fixture. No publication |

## Restricted samples

**Do not run against personal devices.** Confirm grants, leases, build identity,
clipboard isolation and disposable profiles first. Some suites install or
uninstall apps, control windows or use a public network. Keep private variables
and driver reports out of Git. Use absolute paths. The flag confirms preconditions
already established by the operator. It grants no permissions or locks.

| Argument | Scenario and required observation | Driver | Lab inputs |
|---|---|---|---|
| `desktop desktop-native-processes` | [Independent windows](../../app/desktop/e2e/cases/desktop-native-processes.txtar) reopen with distinct process roles and retained history | [Desktop native](../../app/desktop/e2e/README.md) | Authorized interactive desktop, isolated directory board, recording tools |
| `mobile shell/search --platform ios` | [Search](../../app/expo/e2e/flows/search.mjs) shows results and an empty state | [Expo shell](../../app/expo/e2e/README.md) | IOS_DEVICE and IOS_APP on a disposable booted simulator. Demo data only |
| `webinterop browser` | [Browser interoperability](../webinterop/webinterop_test.go) transfers in both directions | Bun and website protocol modules | UC_WEBSITE checkout and permission for public network transfers |
| `real pairwise` | [Pairwise](../real/scenarios.go) verifies one matching delivery per direction | [Real workers](../real/README.md) | REAL_LAB with two authorized distinct hosts |
| `ios-sync-latency hybrid_commit_tail` | [Image receipt](../ios-sync-latency/README.md) verifies the paced receiver and authenticated receipt | Real iOS controller | IOS_LAB from the [iOS template](../real/lab.ios.example.toml), two dedicated simulators and a paced build. Select only `cases = ["hybrid_commit_tail"]` |
| `paint png` | [PNG paste](../mobile-to-desktop/README.md) compares Paint pixels and checks receiver history for duplicates | Mobile flow and Windows UI Automation | IOS_DEVICE, IOS_APP, IOS_FIXTURE, WINDOWS_VM, HOST_IP, GUEST_IP. Disable clipboard sharing on both sides |

For real, keep two node sections from the [inventory template](../real/lab.example.toml).
Replace all example targets with authorized private bindings. Replace the suite
section with the following minimal workload. Set all unused lists explicitly
because omitted lists select defaults.

```toml
[suite]
topology = "mesh"
repetitions = 1
receive_timeout_seconds = 60
scenarios = ["pairwise"]
text_bytes = [96]
png_pixels = []
file_bytes = []
html_bytes = []
```

```sh
go run ./e2e/real plan --lab "$REAL_LAB"
make real-e2e-doctor LAB="$REAL_LAB"
python3 -B e2e/run.py run real pairwise --lab-ready
```

For another restricted row use its full selection and follow the
linked suite preflight. Without the flag, the runner returns NOT_RUN before
starting the selected suite. No sample establishes a physical network handoff.

## Physical incident sample

Use [case 03](../image-echo/README.md) for E5. This is a supervised replay.
Bind the original physical iPhone and Windows PC to sender and receiver.
Follow the matrix controls, browse Quick Panel without copying and reopen
iOS history. Record the 60-second observations. Require one visible item
per device and zero return sends. Preserve failures and restore the private
lab per the matrix. Never substitute a simulated writer or VM for this claim.
Keep this row NOT_RUN if the original pair or approval is unavailable.

## Evidence and stop conditions

Each invocation creates a fresh directory under `DEVLOOP_RESOURCE_OUT` or
`.cache/e2e-samples`. Inspect the printed `result.json`, the exact case,
candidate SHA, dirty flag, runner digest, observations, scratch cleanup and
the native report where available. Mobile writes native receipts directly to the private attempt directory, including failed attempts.
Preserve native screenshots, checksums and private resource receipts separately.
A dirty result needs the exact patch. Replay from a clean commit for sign-off.

Exit 0 means the selected checks passed. Exit 1 means failure, including
a missing required case. Exit 2 with a NOT_RUN receipt means blocked or skipped.
Argument errors produce no receipt. Keep each failed attempt. A PASS covers only
the observation in its row. Review [the acceptance gate](../../docs/exec/e2e-consolidation.md)
before any migration.
