# Developer resource pool

Keep the session in the current worktree. Run a foreground command in a private
source copy on one idle machine. The controller requires macOS or Linux,
Git and Python 3.12+ (or 3.11 with the tar extraction filter backport).
SSH workers support macOS, Linux and Windows with Python 3.9 or newer.
The controller tries `python3` and then `python` during discovery. It uses
the successful command for dispatch. The short bootstrap supports POSIX
shells and Windows OpenSSH with `cmd.exe`. Worker code and job arguments
travel on standard input before the archive. No worker installation is needed.

## Declare machines

Run from a worktree containing this tool.

```sh
./pool init
./pool list
./pool list --json
```

Edit the path printed by `init`. The file is `pool.toml` under the Git common
directory. Linked worktrees share it. Separate clones have separate files.
Initialization preserves an existing file. The [template](example.toml) enables
only the local machine. Remove that entry to keep all tasks remote.
Use a short unique name for each node. Configure accounts, jump
hosts and keys in OpenSSH. Verify each SSH alias and host key before use.
The pool requires noninteractive authentication and strict host key checks.
Declare only trusted execution accounts approved to receive the source.

Only declare the machine and transport. An SSH entry needs a host alias.

```toml
[nodes.here]
transport = "local"

[nodes.studio]
transport = "ssh"
host = "mac-studio"
```

## Discovery and admission

Each list request queries the execution account. No device registry or daemon
is required. The OS and architecture come from Python. The GUI flag checks
console ownership on macOS, display variables on Linux and membership
in the active non-service console session on Windows. A Windows SSH session
can manage VirtualBox even when it cannot display interactive windows. A desktop logged in elsewhere may be inaccessible from SSH.
Tool tags reflect executable lookup for Go, Docker, Bun, Node, Java, ADB,
Xcode (xcodebuild), Cargo and Flutter. Use the exact tag printed by the list.

| Kind | Inventory | Ready condition |
|---|---|---|
| `utm` | `utmctl list` | Started or running |
| `parallels` | `prlctl list -a` | Running |
| `virtualbox` | `VBoxManage list vms` and `showvminfo` | Running |
| `android-device` | `adb devices -l` and system properties | Authorized, connected and boot complete |
| `android-emulator` | ADB plus `emulator -list-avds` | Connected and boot complete |
| `ios-device` | `xcrun xcdevice list` | Available physical iOS device without an error |
| `ios-simulator` | `xcrun simctl list devices -j` | Available iOS runtime and booted device |

Install native tools on each execution host. The worker also searches common
SDK, Go and macOS application directories. Windows workers look for
VirtualBox under `VBOX_MSI_INSTALL_PATH` or `ProgramFiles/Oracle/VirtualBox`
and for the Android SDK under `LOCALAPPDATA/Android/Sdk` by default. ADB can start its local server.
The pool never starts a guest, emulator or simulator. UTM must already be
open on macOS. A closed UTM application, missing tools, timeouts and failed
queries appear in the checks. A disconnected physical device may disappear
from the native list. An unreachable host has no current inventory.

Each row gives a generated alias, display label, native state and scheduling
availability. Aliases hide the native ID and can change when a device
reconnects. The worker resolves the ID locally. An online device is unavailable
while its host is busy or loaded. A running VM may still require guest access.
A device may require unlocking or additional permissions for a specific task.

Use the same account and home for all callers on a machine. Use one controlling
host per device. The pool cannot coordinate separate views of a shared device.

The controller probes up to eight machines concurrently. A failed probe,
including missing worker prerequisites, shows as `unavailable`. A lock holder
makes the host `busy`. A ratio at or above the optional `max_load` makes
the host `loaded`. Unix workers divide one-minute load by logical CPU count
(default threshold 1). Windows workers sample system CPU utilization over
300 ms (default threshold 0.9). The lowest eligible ratio wins. These metrics
approximate relative pressure across operating systems. Neither measures
available memory.
Host ties follow declaration order. The first ready matching target wins.
Plain commands skip device discovery. Targeted commands query only the
relevant provider. The worker rechecks the selected alias under the host lock
after the source upload and declines a stale selection before execution.

## Windows visual validation

To authorize Codex Computer Use for visual checks and clicks on a specific
Windows node, add `computer_use = true` inside its private node table.
The default is off. This permission covers only the requested validation.
It grants no OS permissions. The `computer_use_authorized` field records
local consent independently of the SSH GUI flag and live tool availability.

1. Verify that Codex Computer Use is available in the matching Windows desktop
   session. Identify the intended application and task.
2. Run `./pool reserve --node NAME` in a terminal with open standard input.
   Wait for the reservation message. The command holds the same host lock as
   a build and sends no checkout. It does not launch a desktop session.
3. Keep the terminal open while performing the authorized interactions in
   the Windows session. Stop immediately if the reservation ends.
4. Press Enter to release the host. Closing standard input also releases it.

## Run tasks

```sh
./pool run --os linux --headless --tag go --out .build/linux-result -- \
  sh -ec 'go build -o "$UNIC_POOL_OUT/unic" ./app/service/cmd/unic'

./pool run --os windows --tag go -- go version
./pool run --gui --kind android-device -- adb get-state
./pool run --node studio --kind ios-simulator -- \
  sh -ec 'xcrun simctl getenv "$UNIC_POOL_ID" HOME'
./pool run --kind parallels -- sh -ec 'prlctl status "$UNIC_POOL_ID"'
```

Use `--resource ALIAS` to pin a listed target. Combine filters as needed. Repeat `--tag` to require multiple capabilities.
Use `--arch` with the exact value from the list. A command receives
`UNIC_POOL_NODE`, and a target selection adds `UNIC_POOL_RESOURCE`,
`UNIC_POOL_KIND` and `UNIC_POOL_ID`. Android targets also set `ANDROID_SERIAL`.
Commands execute on the host. Use the selected native tool to address a guest
or device. Check task-specific prerequisites
in the command and keep all work in the foreground. Follow device permission
rules. The lock coordinates pool callers sharing `~/.unic-pool/host.lock`.
It cannot block unrelated processes, other accounts or manual device use.
No task is evicted. Exit 75 with the no-host message means no work started.
Check the list before retrying. A launched command retains its own exit code.

The source archive includes current tracked file contents, including unstaged
edits. Deleted files are absent. Add specific non-ignored untracked files with
`--include PATH` relative to the repository root. Links and submodules are
unsupported. Finish edits before dispatch. The worker checks the archive
SHA-256 before extraction. It creates regular files exclusively inside a
fresh directory. Older workers use the same restricted extraction path. The copy has no Git metadata, ignored files or
installed project dependencies. Prepare dependencies inside the command as
needed. Never put secrets in command arguments or output.

Standard input is closed. Output normally streams back to the session.
With `--out NEW_DIRECTORY`, both command streams go to standard error and
the worker returns the contents of `$UNIC_POOL_OUT` even for a failed command.
Check the exit status before using results. An interrupted transfer may leave
partial output. Other temporary files are removed on normal worker exit.
A disconnect can leave the task running. Check host state before resubmission.

## Replay

Run `sh tools/dev/pool/e2e.sh`. It creates two disposable Git worktrees, uses
stand-ins for SSH and native tools, checks all seven kinds, disconnects,
placement, contention and source isolation,
and prints a directory containing a log, inventory, result and checksums.
Run `shasum -a 256 -c SHA256SUMS` there. Real SSH and device acceptance require
a separately authorized inventory.


For real SSH acceptance, run
`sh tools/dev/pool/ssh-e2e.sh MAC_NODE WINDOWS_NODE` with two authorized idle
machines that have Go on PATH. This sends a tiny isolated Go fixture to both
nodes. It verifies native compilation and execution, source hashes, output
recovery, competing task refusal and lock release. It does not start guests.
The evidence directory includes the private discovery inventory and checksums.
Keep the directory local.
