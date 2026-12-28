# Cloud session recovery (F3)

The [Relay contract](../../docs/contracts/hybrid-relay-contract.md#cloud-session-recovery)
requires the client to save refreshed credentials under the profile lock before
it uses them. If the app closes after Cloud rotates the token, the next owner
must be able to resume that operation. Recovery must never grant access to
a revoked session.

## Scope

[Refresh.tla](Refresh.tla) covers one sign-in, two rotations, one cancellation
and one independent failure. The client persists `disk` and `pending`. Cloud
tracks the current token generation (`current`), the request ID bound to it
(`bound`) and whether the session has expired or been revoked (`ended`).
IDs model equality only. Zero denotes a missing ID. The model assumes distinct
random IDs, private transport and separation between sign-ins.

Each `Load` represents an owner that acquired the profile lock and read the
session from disk. Other owners wait for the lock. `Prepare` persists or reuses
the request ID before dispatch. `Cloud` either rotates the token or checks
whether the same operation can recover its current successor. Reading the
response and atomically replacing the session file in `Store` are separate steps.

`Lose` can interrupt any of these steps, including a timeout, a truncated
response or a failed write. `DelayedFirstCommit` lets the original request
reach Cloud after the client starts retrying. A committed operation can
return its successor again while that successor remains current and valid.

`Challenge` submits a missing or mismatched ID, a superseded request or an
invalidated session. Such interference ends the progress guarantee. `End`
models revocation or expiry. A response authorized before revocation can
still arrive locally. It cannot restore the server session. Network latency,
filesystem atomicity, random generation, database isolation and OS background
permissions are outside the model.

## Properties and expected counterexamples

| ID | [Suite](suite.yaml) property and injected fault | Implementation and test |
|---|---|---|
| CR01 | `Protected` catches dispatch after cancellation (`ignorePre`) and loss of a committed response on cancellation (`detachLate`). | [finishRefresh](../../internal/cloudauth/manager.go), `TestRefreshSurvivesCallerCancellation` |
| CR02 | `Reloaded` catches reuse of a stale snapshot (`cached`). | [Manager](../../internal/cloudauth/manager.go), `TestClearDeviceCredentialKeepsRotatedSession` |
| CR03 | `OnlyLive` catches recovery with the wrong ID (`unbound`), after a second rotation (`stale`) or after revocation (`revived`). | Cloud checks the live successor in `rotateRefreshToken`. `TestRefreshRejectsInvalidGrant` and `TestLogoutWithUnacknowledgedRefresh` check local cleanup. `TestLogoutReservesTimeForDeviceCleanup` checks the independent device request after a timeout. |
| CR04 | `Durable`, `RetryIdentity` and `Converges` catch sending before persistence (`volatile`), replacing the ID after restart (`replace`) and rejecting a valid retry (`rejectRetry`). | [ensureAccessTokenLocked](../../internal/cloudauth/manager.go), `TestRefreshResumesAfterRestart`, `TestMobileCloudLostRefreshResponseAcrossRestart` |

Terminal states are allowed. Weak fairness requires a continuously enabled
`Advance` to run eventually. Progress assumes a caller retries and the network
and storage recover. Without expiry, revocation or misuse the client eventually
stores the second generation. `recoverWitness` demonstrates a committed operation,
lost response, restart and successful save.

## Replay

Configure Java 17 and TLA+ Tools 1.7.4 as described in the
[runner guide](../README.md). Run from the repository root.

```sh
go run ./tools/formalcheck verify cloud-refresh
go test -race -count=1 -run '^Test(RefreshSurvivesCallerCancellation|RefreshResumesAfterRestart|RefreshRejectsInvalidGrant|LogoutWithUnacknowledgedRefresh|ClearDeviceCredentialKeepsRotatedSession)$' ./internal/cloudauth
go -C bindings test -count=1 -timeout=1m -run '^TestMobileCloudLostRefreshResponseAcrossRestart$' ./mobile
```

The last command runs at E1 with an isolated mobile profile and a local TLS
server. A truncated reply must leave the account signed in. Reopening the
engine must restore quota access, preserve the original sign-in time and keep
secrets out of status. Record independent review and physical suspension or
termination separately. This case does not exercise production Cloud.
