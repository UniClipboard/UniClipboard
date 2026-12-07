# 0053 step 6: bounded Wayland image offers

- Baseline: `8915a8d5d` on `inspect-issue-2738`.
- Contract: [original clipboard images](../../../contracts/original-image-contract.md).
- Scope: a single data-control connection for image offer enumeration, one
  selected MIME, and a bounded pipe receive. Text, files, and writes retain
  the existing clipboard dependency.

## Failure inventory before implementation

1. The dependency reads an offered pipe with `io.ReadAll` before a host limit.
2. An image offer changes between a format query and a second connection.
3. An offer with several MIME values selects by compositor order rather than
   canonical MIME order, or reads another MIME after a selected failure.
4. A selected image has wrong container bytes, an empty body, or extra bytes.
5. An unknown-length pipe crosses the selected 64/128 MiB or lower host bound.
6. A selected offer disappears, the socket disconnects, or the pipe stalls.
7. A receive request leaks a pipe descriptor after an error or timeout.
8. `ext_data_control_manager_v1` and `zwlr_data_control_manager_v1` differ in
   manager version, or a compositor sends an empty regular selection.
9. The host reports success or advances the observation baseline after a
   selected image fails.
10. A fake compositor or cross-build is reported as a native Linux desktop
    acceptance result.

## Implementation

`waylandwire.ReadImage` uses one data-control connection to discover the seat
and manager, collect the regular-selection offer, and choose one MIME with the
shared `imagecapture` decision. It accepts ext data-control v1 and zwlr data-
control v2. The selected offer receives a pipe file descriptor. The reader
consumes at most the selected cap plus one byte, closes the pipe on overflow,
and validates the selected container. It never requests another MIME after a
failed selection. The Linux Board calls this reader before the dependency's
`Formats` path. Its former unbounded image-read fallback now returns
`unsupported`. Text, file, and write paths still use the dependency.

The Linux Board read timeout is 10 seconds; Windows remains at 2 seconds.
The reader also applies the earlier of its caller deadline and a 10-second
local bound to its socket and pipe. `Board` still returns a `[]byte` part, so
this slice bounds the bytes read but does not prove a low 128 MiB peak-memory
profile or a disk-backed native capture path. Native `ReadFormats` and
`WriteFormats` declarations remain conservative.

## Reproducible protocol receipt

The fake compositor E2E was written before production code. The first run
failed because the existing `waylandwire` file was Linux-only on this macOS
host. After moving the pure protocol file to a Darwin/Linux build, the fixture
failed at `undefined: waylandwire.ReadImage` until the reader existed. The
first GREEN exercised ext and zwlr managers, seven canonical MIME values,
multi-MIME selection, byte equality, wrong container, unknown-length excess,
unsupported image, and empty selection. The final fixture also checks an
empty image body, a body exactly at the host limit, a stalled pipe, the exact
requested MIME, and exactly one receive request per selected offer.

Run from the repository root:

```sh
TMPDIR=/private/tmp go run ./e2e/waylandimage > docs/exec/archive/issue-2738/0053-step6-wayland.json
TMPDIR=/private/tmp go run -race ./e2e/waylandimage | cmp - docs/exec/archive/issue-2738/0053-step6-wayland.json
GOOS=linux GOARCH=amd64 go build ./...
GOOS=windows GOARCH=amd64 go build ./...
GOOS=linux GOARCH=amd64 golangci-lint run -c .golangci-strict.yml --new-from-rev=HEAD ./internal/waylandwire/... ./internal/nativeboard/... ./e2e/waylandimage/...
go run ./tools/docscheck
```

All commands passed. The strict changed-code lint reported zero issues.
`docscheck` exited zero with nine stale-page warnings, including this page's
uncommitted architecture update. The [JSON receipt](0053-step6-wayland.json)
has SHA-256 `f8fd5e5b6ae9d2eee76175011234af132761c7b664d68d654e2284376d61d4b9`.
The E2E's source and read-back hashes match for every accepted case. Its
output is byte-identical under `-race`.

This fake compositor does not cover an offer removed after enumeration or a
socket disconnect during transfer. It does not exercise a Linux compositor,
Desktop process integration, OS focus, or 64/128 MiB native memory pressure.
Those native acceptance items remain `NOT_RUN` on this macOS host. No new
Wayland host capability is claimed from this protocol fixture or cross-build.
