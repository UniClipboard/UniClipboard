# 0053 step 7: Windows native encoded-image clipboard acceptance

- Source: `b1c333aeef4294e85ed3308ac3fca6f8cf6630ba` on `inspect-issue-2738`, plus the uncommitted fixture change with source SHA-256 `361225dc7ded0a8f0d4978a244c1433a39420b7b5df10fb528ac6b752003039b`.
- Target: Parallels Windows 11 ARM64 VM `{32affa85-5174-4d5b-ab6b-903a06d7fa9b}`; native interactive user session 1.
- Contract: [original clipboard images](../../../contracts/original-image-contract.md).
- Scope: real Windows clipboard offers from synthetic inputs; this run does not establish third-party application format names.

## Failure inventory before the fixture

1. The VM process runs in service session 0 and receives a different clipboard.
2. A registered `image/*` offer is lost, renamed, or decoded before `Board.Read`.
3. Windows enumeration order is mistaken for the approved canonical MIME sort.
4. A selected bad container falls back to PNG or another MIME.
5. `FmtImage` bitmap content is called an original encoded PNG representation.
6. The selected HGLOBAL exceeds the representation cap before the host checks `GlobalSize`.
7. An unsupported received format is silently skipped on `Board.Write` while reporting success.
8. Engine history or export changes the selected bytes, MIME, kind, or Images policy.
9. The test changes a pre-existing user clipboard or VM state without restoration.
10. An isolated Desktop directory-board test or an ARM64 cross-build is reported as native Windows clipboard acceptance.

The fixture will use synthetic small images. It will record source, native
read-back, and Engine export SHA-256 values. The VM's pre-run state will be
snapshotted and restored after guest observations. The first failing run must
remain in the receipt if a retry is necessary.

## Target and isolation

The VM was suspended before the original run. Its guest is Windows 11 ARM64 build
`10.0.26300.9974` with 6 GiB RAM. Parallels shared clipboard is disabled.
`prlctl exec --current-user` ran the fixture as `markea46\\mark` in interactive
session 1; a default `prlctl exec` would have used service session 0. No `unic`
process was running before the test. The Windows clipboard was changed only
after snapshot `{8941802a-3f56-471a-b252-2ea83f075f9a}` was created. Both
the original run and the current capability rerun used this snapshot. After
the rerun, the guest was switched back to it with `--skip-resume`, started,
and suspended. The VM is now suspended, as it was before this work. The
snapshot remains available. No guest process was left running by the test.

## Native E2E result

Build the fixture and production daemon from the repository root:

```sh
GOOS=windows GOARCH=arm64 go build -o /private/tmp/unic2738-windowsimage-caps.exe ./e2e/windowsimage
GOOS=windows GOARCH=arm64 go build -o /private/tmp/unic2738-unicd-win.exe ./app/service/cmd/unicd
GOOS=windows GOARCH=arm64 golangci-lint run -c .golangci-strict.yml --new-from-rev=HEAD ./e2e/windowsimage/...
```

On this host, the shared home is guest drive `Z:`. Copy the two executables
and the five image fixtures into a dedicated shared-home directory, then run
the fixture as the interactive user:

```sh
mkdir -p "$HOME/unic2738-win-caps/fixtures"
cp /private/tmp/unic2738-windowsimage-caps.exe /private/tmp/unic2738-unicd-win.exe "$HOME/unic2738-win-caps/"
cp engine/testdata/original-image-v2/{source.png,animation.webp,animation.gif,still.heic,still.heif} "$HOME/unic2738-win-caps/fixtures/"
prlctl exec 'Windows 11' --current-user cmd.exe /c 'Z:\unic2738-win-caps\unic2738-windowsimage-caps.exe -fixtures Z:\unic2738-win-caps\fixtures -daemon Z:\unic2738-win-caps\unic2738-unicd-win.exe > Z:\unic2738-win-caps\result.json'
```

The fixture starts an isolated `unicd` with sync and telemetry disabled,
enables the native desktop adapter, reads its registered host capabilities,
then stops the daemon before exercising the clipboard cases. The final
fixture executable SHA-256 is
`70f35923c8fea273fb18772cf39ea0dfd4434f4c11b24b736d25385ce9ea958f`.
The production `unicd` SHA-256 is
`ca045d25ae3ac37b6f8bfa0aea053eed8a4fd79761ae24b90245f700073a4a8d`.
The [JSON receipt](0053-step7-windows-native.json) SHA-256 is
`d6c3f2ff20df5df814c7373d8fa76ff7d61fd13b9015b3023fe69ef2cfdafa1d`.
The changed-code strict lint reported zero issues. The runtime
`ReadFormats` contains PNG, JPEG, TIFF, WebP, GIF, HEIC, and HEIF;
`WriteFormats` contains PNG but none of the six other image formats.

All 12 final cases passed in the real interactive Windows clipboard:

- Single registered MIME offers for PNG, JPEG, TIFF, WebP, GIF, HEIC, and HEIF
  retained exact SHA-256 values from source through `Board.Read`, Engine
  representation import, and Engine lease export.
- A PNG offer followed by a GIF offer selected GIF by canonical MIME order.
  Wrong GIF bytes with a valid PNG alternative returned `invalid_argument`
  without trying PNG. A PNG HGLOBAL larger than 64 MiB returned
  `limit_exceeded` before byte copying. `Board.Write` rejected WebP with
  `unsupported`.
- A pure `FmtImage` bitmap produced a PNG with the original pixel dimensions.
  Its encoded SHA-256 differed from the source PNG and was recorded as a
  **derived** PNG. Engine preserved those derived PNG bytes. The `derived`
  field is the fixture's observation; the current Board part does not carry a
  derived marker.

The first direct `prlctl exec` invocation exited 2 without fixture output.
The corrected invocation used `cmd.exe /c` for the shared executable. The first
native fixture run then passed the seven single-MIME cases and multi-MIME
selection but failed its own wrong-container assertion. It offered bad WebP
with good PNG, so the approved canonical order correctly chose PNG. The
retained first native result at
`_artifacts/issue2738-win/first-native-result.json`
has SHA-256
`aef7552da5b253d488472be983f182d8e2927cb9a2ff4ad0b7481710bc72e43d`.
The fixture was corrected to offer bad GIF with good PNG. No product code was
changed for that failure.

## Limits of this evidence

This run used registered canonical `image/*` names written by the fixture.
It did not test no-slash format names from third-party Windows applications,
actual Desktop observation or history persistence, paired transfer, OS paste
into another application, or a 128 MiB image memory profile. Engine policy
selection follows the representation path but was not independently observed
in a committed history item here. The original VM run preceded the
read/write capability split, so it underreported six non-PNG read formats.
This current native rerun confirms the registered runtime capability after
that split. Non-PNG `WriteFormats` remain unsupported. Third-party producer
names, Desktop history persistence, paired transfer, and a 128 MiB memory
profile remain `NOT_RUN` or unresolved.
