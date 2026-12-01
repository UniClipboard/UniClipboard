# PR #2535 Windows ARM64 VM evidence

Source: `b084a5187b0bbac1601ca3235a56c819d10a5a13`.
Environment: Windows 11 ARM64 guest in Parallels. The guest used isolated
`UNIC_HOME` directories and a local-only rendezvous URL. The release commands
were built from the PR checkout with Go 1.27.4, GOOS=windows, GOARCH=arm64,
and CGO_ENABLED=0.

| File | Observed behavior |
| --- | --- |
| PR2535-CLI-first.mp4 | `unic init --fresh --json` completes. Desktop opens History using the same profile. |
| PR2535-Desktop-first.mp4 | Desktop shows first-run setup. Skip v1 migration and open History. `unic status --json` returns a running Desktop-owned service for the same profile. |
| PR2535-Windows-ARM64-migration.mp4 | CLI imports four of five fixture items and exits 3. Ordinary fresh initialization exits 1 with `migration_pending`. Desktop opens the remembered source. After repair it imports one, preserves four, and verifies five. Desktop and CLI both list five entries. |
| PR2535-Windows-ARM64-migration-initial.mp4 | Initial run preserved for comparison. Desktop verified five, then CLI returned an empty History list. |

The migration source uses the repository's `internal/v1migration/v1fixture`.
The retry uses a new profile with `history.auto_cleanup = false`, following
`app/desktop/e2e/acceptance_setup_test.go`. The fixture entries date to 1970.
The repair adds the missing `rep-bad` representation using the fixture's
`Repaired` bytes. The VM uses the fixture passphrase.

The videos sample the guest display through `prlctl capture` and encode it at
4 frames per second. The Desktop-first clip is trimmed to the relevant steps.

## Executable SHA-256

- `unic-desktop.exe` 54e7f05dc2c9c75cf1cb9203e0ed2151b5b973ab8ac3d4896a9f270abbd9ea7e
- `unic.exe` 508a185b4a4d660c75a5336fe74b3e4b7617fac251d13c624de276ebc56cd1f3
- `unicd.exe` 8f59f5a8c8c512b6c6e9cab27c43bf2734134184f21d1d8cda280c716755daa8

The Windows VM run covers the recorded paths. The full platform matrix,
system credential acceptance, and CLI resumption of a Desktop-started import
were outside this recording.
