# Desktop Independent Tray Memory Baseline

The Slice 1 `unic-tray` baseline is **18,580,632 bytes (17.72 MiB)** of idle macOS physical footprint. The measurement on 2026-12-03 passed the Slice 1 target of 18 MiB.

## Environment and build identity

| Field | Value |
| --- | --- |
| Host | macOS 27.0 (build `26A5416b`), Apple Silicon (`darwin/arm64`) |
| Toolchain | `go1.27.4`, `CGO_ENABLED=1` |
| Tray toolkit | `github.com/egoist/mygo v0.9.2` |
| Desktop and tray build flags | `-trimpath -ldflags='-s -w' -tags desktop_e2e,desktop_split_tray,unic_e2e` |
| Measured source | `e155864dce51315d69cb093b63ef94348b2bfbe2` with the uncommitted Slice 1 changes. The changes were committed as `27c148251ec277b74a244e3d554110ea27d8a1d0` and rebased as `2abb9ebe0497ce92d480de526c39a99904ed47a3`. |
| Service source | The archived `unicd` executable built from clean `e155864dce51315d69cb093b63ef94348b2bfbe2`. |

| Measured payload file | Bytes | SHA-256 |
| --- | ---: | --- |
| `unic-tray` | 7,680,002 | `02f05876ce794005c64c0f55c8b58ef046eae3a9f029a1c07db246de794b0e9a` |
| `unic-desktop` | 57,963,778 | `20d60e6f67d623ff2548a764995a62aa62b77b3867f86c5b467bc45adc52b480` |
| `unicd` | 46,157,858 | `25b2213c10265359cfb2cd2c29b284d5ccd7e10efa8796cc8232c8987b3e9aee` |
| `sample` | 33,704 | `f8b8fd01b97960afbf73b35263a57c9da9e89856681b14c6e9945f964b824cd5` |

The flat installation used a version 1 `desktop-roles.json` with the `unic-desktop` and `unic-tray` digests above.

## Measurement method

1. Start a new `unic-tray --background --mode normal` in a disposable, initialized profile with empty history. The fixture disables native adapters. The configuration disables sync, telemetry, notifications, the global shortcut and login startup. The tray uses the default cat icon and creates a native status item.
2. Verify the tray PID, path, digest and profile through role IPC. Send the `background` command and confirm a ready tray with an owned `unicd`. Probe for the GUI, Quick Panel and Update roles to confirm they are absent during sampling.
3. Sample the tray and daemon PIDs 5, 7 and 9 seconds after readiness. Read `ri_phys_footprint` and `ri_resident_size` with `proc_pid_rusage` and `RUSAGE_INFO_V4`. Use physical footprint for comparison. Take the median within each round, then take the median of three fresh rounds. One MiB equals 1,048,576 bytes.
4. Send the tray `quit` command after each round. Verify exit code 0 and removal of the owned service socket.

## Results

All samples in this table are physical footprint in bytes.

| Role | Round | 5 s | 7 s | 9 s | Round median (MiB) |
| --- | ---: | ---: | ---: | ---: | ---: |
| `unic-tray` | 1 | 18,384,000 | 18,384,000 | 18,384,000 | 17.53 |
| `unic-tray` | 2 | 18,678,912 | 18,629,760 | 18,629,760 | 17.77 |
| `unic-tray` | 3 | 18,629,784 | 18,580,632 | 18,580,632 | 17.72 |
| `unicd` | 1 | 17,023,840 | 17,023,840 | 17,204,064 | 16.24 |
| `unicd` | 2 | 17,253,216 | 17,253,216 | 17,515,360 | 16.45 |
| `unicd` | 3 | 17,089,376 | 17,089,376 | 17,548,128 | 16.30 |

The daemon median was 16.30 MiB. The historical `unic-desktop --role tray` observation at `e155864dc` was 27.14 MiB. Slice 1 used 34.7% less tray memory than that observation. The historical run included a resident, hidden Quick Panel and the default tray integration. Full-featured tray memory, the complete resident process group and native interactions remain `NOT_RUN` in this baseline.

## Local evidence and replay

The original report and samples are under `.build/bench/tray-memory/slice1/memory-3/` in the measurement workspace. The raw physical footprint values are recorded above so they remain available with this document.

| Local evidence file | SHA-256 |
| --- | --- |
| `report.json` | `8083aa41bca68f99da8a5d335ea20ab815ad648f8465828185d4b36016cbcb46` |
| `samples.json` | `a7d081dbf1dd1774ab6f8e1dc4401566602724d2f253ac787a300ae4787b3e39` |

With the original local fixture available, build the paired executables and replay the three rounds. The harness uses `.build/bench/tray-memory/bin/unicd` and compiles `.build/bench/tray-memory/src/sample.c`. Choose a new output directory for each run.

```sh
go build -trimpath -ldflags='-s -w' -tags desktop_e2e,desktop_split_tray,unic_e2e \
  -o .build/bench/tray-memory/slice1/replay-bin/ \
  ./app/desktop/cmd/unic-desktop ./app/desktop/cmd/unic-tray
python3 .build/bench/tray-memory/slice1/measure.py \
  --bin-dir .build/bench/tray-memory/slice1/replay-bin \
  --out .build/bench/tray-memory/slice1/replay
```

See the [Desktop benchmark architecture](../architecture/desktop-benchmark.md) for the standard macOS sampler and broader Desktop scenarios.
