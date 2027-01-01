# Explicit photo delivery and image copy

These F2 models check two independent decisions. They do not change the
wire protocol. Run the [formal checker](../README.md) with its pinned TLA+
Tools JAR and Java.

```sh
go run ./tools/formalcheck all photo-delivery
```

## Android picker

[Picker](Picker.tla) follows one invocation through one original commit and
at most one targeted recovery. The four possible commit results stand for a
definite local-only result, an operation already accepted, an ambiguous result,
and a saved file with no targets. Only the last result permits recovery.
The original set contains at most two connected peers. Each peer may reconnect
once and lose eligibility once. A single cancellation, expiry, replacement,
manual resend or Engine change ends the invocation. A later invocation starts
a separate copy of the model. No pending work survives a process exit.

- `CurrentAttempt` excludes late callbacks after cancellation.
- `OriginalScope` limits recovery to grants retained from the original set.
- `AtMostOnce` counts accepted dispatches for this action, including the
  original operation. `KnownOutcome` forbids guessing after uncertainty.
- `ReadyProgress` assumes weak fairness for recovery while at least one
  original route remains eligible and ready. It does not imply arrival or
  impose a bound on network latency.

The model requires the [native host](../../app/android/src/main/java/AddActions.kt) to wait for
device events and re-read Engine state and the saved record. Recovery denotes
the final handoff to `SendHistory`. Engine retains authority over routing,
trust and actual transfer. See the [system picker replay](../../e2e/mobile-to-desktop/README.md#android-photo-library).
The `late`, `widen`, `replay` and `guess` mutations must each expose the
corresponding safety violation.

## Windows history

[ImageCopy](ImageCopy.tla) models one explicit action with one staged source,
one optional competing clipboard change and one attempted write. Source
validity includes lease access, available identity checks, byte and pixel
limits and decoding. The write includes the native generation check.
Receipt of a matching image and acceptance of its read-back are independent
conditions. A failure after writing does not authorize another write.

- `ValidSource` rejects an invalid or replaced source before writing.
- `KeepNewCopy` forbids overwriting an intervening generation.
- `VerifiedImage` requires a matching, accepted image on success.
- `CopyProgress` assumes that the local worker eventually finishes a step.
  It allows failure. A user can change the clipboard after verification.

The `replace`, `overwrite` and `assume` mutations challenge these checks.
[Engine](../../engine/internal/clipboard/apply_service.go) owns the ticket
and final baseline. The [adapter](../../internal/clipboardintegration/clipboard.go)
owns generation checks and native read-back. Exercise the service pair and
renderer separately.

```sh
UNIC_E2E=1 go test -count=1 ./e2e/cli -run '^TestCLI$/^copy-file-image$' -v
make desktop-e2e CASE=image-previews
```

TLC abstracts image bytes, transport details, timers, rendering and host
callbacks. The directory clipboard and software renderer cannot establish
native Windows clipboard formats or a successful paste into another program.
