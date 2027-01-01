# Diagnostic report sharing (F3)

[Reports.tla](Reports.tla) models one private key and one validated, immutable
snapshot. The client can lose an upload response before or after commit.
The owner checks for a receipt before retrying. A lost lookup response
permits another check. A 404 permits one retry. A delayed POST can commit
between that check and the retry. The receipt pair represents the first
ID and expiry. Distinct values represent replacements.

The client saves its deletion intent before dispatch. The server commits
deletion separately from acknowledgement. Restarting after a lost 204
must reload the deletion intent. The marker guards against creation until
the upload window closes. The server then discards it. The model retains
the history of deletion to detect a late commit.

Preparation and release of one arbitrary page are separate actions. A
partial ID challenges exact matching. The support key can read any known
live ID. Desktop and iOS clients never obtain this key. Release represents the final decision
that serializes with deletion and grant invalidation. An authorized release
can precede revocation even when the bytes arrive later.

| ID | Property | Faults or witness in [the suite](suite.yaml) |
| --- | --- | --- |
| DR01 | `Confirmed` | `silent` dispatches from preview. |
| DR02 | `OneReceipt` | `early` shows success before commit. `duplicate`, `replace` and `renew` insert again, change the ID or extend expiry. `recoverWitness` reads the report after losing and recovering a committed receipt. |
| DR03 | `Removed` | `revive` ignores the marker. `late` admits a deleted key after closure. `stale` displays an old response. `volatile` loses the deletion intent on restart. |
| DR04 | `Authorized` | `prefixRead` admits an incomplete ID. `cached` releases after deletion or expiry. `oldGrant` ignores reader revocation. |
| DR05 | `Completes`, `Cleaned` | `silentCommit` leaves a healthy upload waiting. `hang` skips the timeout at window closure. `leak` keeps payloads through cleanup. |

Commit, display, timeout and cleanup have weak fairness. A waiting client
must leave that state even if the creation window closes. An uninterrupted
upload with a valid open window and fair processing reaches the receipt.
The model allows stuttering at terminal states such as an abandoned request.
Time and further user input need not advance. A cleanup pass by the deadline
is an assumption. Its effect on stored data is checked after deletion and
expiry. Physical deadlines require a controlled clock and storage evidence.

The model assumes unique keys, a good clock, atomic durable transitions
and an authoritative support key check. It excludes actual token issuance,
field filtering, conflicting request bytes, UI binding across profiles,
network transport and other crash cuts. Verify these at implementation.

## Replay

Use the [pinned tools](../README.md). Set `TLA2TOOLS_JAR` and run from the
repository root.

```sh
go run ./tools/formalcheck verify diagnostic-reports
```

Expect one completed check, fifteen targeted faults and one recovery witness.
The sixteen counterexamples must replay. A passing run covers only the model.
